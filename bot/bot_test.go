package main

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	denis  int64 = 111
	mentor int64 = 222
	repo         = "denis13209/learning_python"
)

// ---------------------------------------------------------------- поддельный Telegram

type sent struct {
	Chat int64
	Text string
	KB   [][]Button
}

type fakeTG struct {
	mu     sync.Mutex
	msgs   []sent
	next   int64
	errors []string
	docs   []string
	html   []string // сообщения, отправленные с разметкой HTML
	// Сбои: down — Telegram отвечает 502 на всё; blocked — эти чаты заблокировали бота (403).
	down    bool
	blocked map[int64]bool
	calls   int
	byChat  map[int64][]sent
	// timeline — всё, что видно в чатах, по порядку: сообщения бота, правки сообщений, файлы, действия людей.
	timeline []event
}

type event struct {
	Chat    int64      `json:"chat"`
	Kind    string     `json:"kind"` // bot, edit, doc, user_text, user_button
	Text    string     `json:"text"`
	HTML    bool       `json:"html,omitempty"`
	Buttons [][]Button `json:"buttons,omitempty"`
	Reply   []string   `json:"reply,omitempty"` // кнопки под полем ввода
}

func (f *fakeTG) record(e event) {
	f.mu.Lock()
	f.timeline = append(f.timeline, e)
	f.mu.Unlock()
}

func (f *fakeTG) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.down {
		w.WriteHeader(502)
		fmt.Fprint(w, `<html>Bad Gateway</html>`)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/sendDocument") {
		_ = r.ParseMultipartForm(1 << 20)
		f.docs = append(f.docs, r.FormValue("caption"))
		chat, _ := strconv.ParseInt(r.FormValue("chat_id"), 10, 64)
		f.timeline = append(f.timeline, event{Chat: chat, Kind: "doc", Text: r.FormValue("caption")})
		fmt.Fprint(w, `{"ok":true,"result":{"message_id":1}}`)
		return
	}
	var p struct {
		Chat   int64  `json:"chat_id"`
		Text   string `json:"text"`
		Parse  string `json:"parse_mode"`
		Markup struct {
			KB    [][]Button `json:"inline_keyboard"`
			Reply [][]struct {
				Text string `json:"text"`
			} `json:"keyboard"`
			Remove bool `json:"remove_keyboard"`
		} `json:"reply_markup"`
	}
	_ = json.NewDecoder(r.Body).Decode(&p)
	if f.blocked[p.Chat] {
		w.WriteHeader(403)
		fmt.Fprint(w, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`)
		return
	}
	// Как настоящий Bot API: разметка HTML должна быть корректной, иначе сообщение отклоняется целиком.
	if p.Parse == "HTML" {
		if err := checkTelegramHTML(p.Text); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "description": "Bad Request: can't parse entities: " + err.Error()})
			return
		}
		f.html = append(f.html, p.Text)
	}
	// Ограничения настоящего Bot API: callback_data до 64 байт, текст до 4096 символов.
	for _, row := range p.Markup.KB {
		for _, b := range row {
			if len(b.Data) > 64 || len(b.Data) == 0 {
				fmt.Fprintf(w, `{"ok":false,"description":"Bad Request: BUTTON_DATA_INVALID %q"}`, b.Data)
				f.errors = append(f.errors, b.Data)
				return
			}
		}
	}
	if len([]rune(p.Text)) > 4096 {
		fmt.Fprint(w, `{"ok":false,"description":"Bad Request: message is too long"}`)
		f.errors = append(f.errors, "too long")
		return
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/getMe"):
		fmt.Fprint(w, `{"ok":true,"result":{"id":1,"first_name":"Занятия","username":"lessons_denis_bot"}}`)
	case strings.HasSuffix(r.URL.Path, "/editMessageReplyMarkup"):
		f.timeline = append(f.timeline, event{Chat: p.Chat, Kind: "markup_removed"})
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	case strings.HasSuffix(r.URL.Path, "/editMessageText"):
		f.timeline = append(f.timeline, event{Chat: p.Chat, Kind: "edit", Text: p.Text, Buttons: p.Markup.KB})
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	case strings.HasSuffix(r.URL.Path, "/sendMessage"):
		var reply []string
		for _, row := range p.Markup.Reply {
			for _, k := range row {
				reply = append(reply, k.Text)
			}
		}
		f.timeline = append(f.timeline, event{Chat: p.Chat, Kind: "bot", Text: p.Text, HTML: p.Parse == "HTML", Buttons: p.Markup.KB, Reply: reply})
		f.next++
		f.msgs = append(f.msgs, sent{p.Chat, p.Text, p.Markup.KB})
		if f.byChat == nil {
			f.byChat = map[int64][]sent{}
		}
		f.byChat[p.Chat] = append(f.byChat[p.Chat], sent{p.Chat, p.Text, p.Markup.KB})
		fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d,"chat":{"id":%d}}}`, f.next, p.Chat)
	default:
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	}
}

func (f *fakeTG) to(chat int64) []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sent(nil), f.byChat[chat]...)
}

// tail — последние n сообщений чату (без копирования всей истории).
func (f *fakeTG) tail(chat int64, n int) []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.byChat[chat]
	if len(m) > n {
		m = m[len(m)-n:]
	}
	return append([]sent(nil), m...)
}

// checkTelegramHTML — упрощённая проверка разметки, как в Bot API: только разрешённые теги, все закрыты по порядку.
func checkTelegramHTML(s string) error {
	allowed := map[string]bool{"b": true, "i": true, "code": true, "pre": true, "u": true, "s": true, "a": true}
	var stack []string
	for i := 0; i < len(s); i++ {
		if s[i] == '&' {
			j := strings.IndexByte(s[i:], ';')
			if j < 0 || !map[string]bool{"&lt;": true, "&gt;": true, "&amp;": true, "&quot;": true, "&#34;": true, "&#39;": true}[s[i:i+j+1]] {
				return fmt.Errorf("unsupported entity at %d", i)
			}
			continue
		}
		if s[i] != '<' {
			continue
		}
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			return fmt.Errorf("unclosed tag at %d", i)
		}
		tag := s[i+1 : i+j]
		closing := strings.HasPrefix(tag, "/")
		name := strings.Fields(strings.TrimPrefix(tag, "/"))[0]
		if !allowed[name] {
			return fmt.Errorf("unsupported start tag %q", name)
		}
		if closing {
			if len(stack) == 0 || stack[len(stack)-1] != name {
				return fmt.Errorf("unexpected end tag %q", name)
			}
			stack = stack[:len(stack)-1]
		} else {
			stack = append(stack, name)
		}
		i += j
	}
	if len(stack) > 0 {
		return fmt.Errorf("unclosed %q", stack[len(stack)-1])
	}
	return nil
}

func (f *fakeTG) reset() {
	f.mu.Lock()
	f.msgs, f.byChat = nil, nil
	f.mu.Unlock()
}

// ---------------------------------------------------------------- поддельный GitHub

type fakeGH struct {
	mu      sync.Mutex
	files   map[string]string
	commits []string
	fail    bool
	unauth  bool     // токен истёк или отозван: 401
	expires string   // заголовок GitHub-Authentication-Token-Expiration
	paths   []string // все запрошенные пути — для проверки, что бот не выходит за свои папки
}

func (g *fakeGH) handler(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.expires != "" {
		w.Header().Set("GitHub-Authentication-Token-Expiration", g.expires)
	}
	if g.fail {
		http.Error(w, `{"message":"server error"}`, 500)
		return
	}
	if g.unauth {
		http.Error(w, `{"message":"Bad credentials"}`, 401)
		return
	}
	g.paths = append(g.paths, r.Method+" "+r.URL.Path)
	path := strings.TrimPrefix(r.URL.Path, "/repos/"+repo+"/contents/")
	sha := func(s string) string { return fmt.Sprintf("%x", sha1.Sum([]byte(s))) }
	switch r.Method {
	case http.MethodGet:
		c, ok := g.files[path]
		if !ok {
			// каталог: перечислить содержимое, как GitHub Contents API
			seen := map[string]string{}
			for k := range g.files {
				if rest, found := strings.CutPrefix(k, path+"/"); found {
					name, _, deeper := strings.Cut(rest, "/")
					if deeper {
						seen[name] = "dir"
					} else if seen[name] == "" {
						seen[name] = "file"
					}
				}
			}
			if len(seen) == 0 {
				http.Error(w, `{"message":"Not Found"}`, 404)
				return
			}
			var list []map[string]string
			for n, typ := range seen {
				list = append(list, map[string]string{"name": n, "type": typ})
			}
			json.NewEncoder(w).Encode(list)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"sha": sha(c), "content": base64.StdEncoding.EncodeToString([]byte(c))})
	case http.MethodPut:
		var p struct{ Message, Content, Sha string }
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &p)
		if old, ok := g.files[path]; ok && p.Sha != sha(old) {
			http.Error(w, `{"message":"sha mismatch"}`, 409)
			return
		}
		data, _ := base64.StdEncoding.DecodeString(p.Content)
		g.files[path] = string(data)
		g.commits = append(g.commits, "PUT "+path+" — "+p.Message)
		fmt.Fprint(w, `{}`)
	case http.MethodDelete:
		delete(g.files, path)
		g.commits = append(g.commits, "DELETE "+path)
		fmt.Fprint(w, `{}`)
	}
}

func (g *fakeGH) file(p string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.files[p]
	return c, ok
}

// ---------------------------------------------------------------- стенд

type rig struct {
	t   *testing.T
	b   *Bot
	tg  *fakeTG
	gh  *fakeGH
	now time.Time
	upd int64
}

func newRig(t *testing.T) *rig {
	tg := &fakeTG{}
	gh := &fakeGH{files: map[string]string{
		"ai/STATE.md": "| Текущий пункт | T03 — Переменные, типы, ввод и вывод |\n",
		"PROGRESS.md": "| T02 | [Git для учебного репозитория](x) |\n| T03 | [Переменные, типы, ввод и вывод](x) |\n" +
			"| T04 | [Числа и логические выражения](x) |\n",
		"mentor/briefs/2027-02-01.md": "сводка",
	}}
	ts1 := httptest.NewServer(http.HandlerFunc(tg.handler))
	ts2 := httptest.NewServer(http.HandlerFunc(gh.handler))
	t.Cleanup(ts1.Close)
	t.Cleanup(ts2.Close)
	st, _ := LoadState(filepath.Join(t.TempDir(), "state.json"))
	st.MentorID = mentor
	// Программа в большинстве тестов уже утверждена: запрос утверждения проверяется отдельными тестами.
	st.Approval = Approval{Status: ApprovedByMentor, By: "Иван Петров", At: time.Date(2027, 1, 25, 18, 40, 0, 0, msk)}
	st.MentorName = "Иван Петров"
	st.MentorStarted = true
	cfg := Config{TelegramAPI: ts1.URL, BotToken: "T", AdminID: denis, GitHubAPI: ts2.URL, GitHubToken: "G",
		Repo: repo, Branch: "main", StatePath: st.path}
	r := &rig{t: t, tg: tg, gh: gh}
	t.Cleanup(func() {
		if len(tg.errors) > 0 {
			t.Errorf("Telegram отклонил бы сообщения: %q", tg.errors)
		}
	})
	r.b = NewBot(cfg, st)
	r.b.now = func() time.Time { return r.now }
	return r
}

// at — понедельник 01.02.2027 в ЧЧ:ММ по МСК (или другой день через day).
func (r *rig) at(day int, hhmm string) {
	t, _ := time.ParseInLocation("2006-01-02 15:04", fmt.Sprintf("2027-02-%02d %s", day, hhmm), msk)
	r.now = t
	r.b.Tick(context.Background())
}

// later — сдвинуть часы вперёд и выполнить планировщик.
func (r *rig) later(d time.Duration) {
	r.now = r.now.Add(d)
	r.b.Tick(context.Background())
}

func (r *rig) click(from int64, data string) {
	r.tg.record(event{Chat: from, Kind: "user_button", Text: data})
	r.upd++
	r.b.Handle(context.Background(), Update{UpdateID: r.upd, Callback: &tgCallback{ID: "c", From: tgUser{ID: from},
		Data: data, Message: &tgMessage{MessageID: 1, Chat: tgChat{ID: from, Type: "private"}}}})
	r.b.Tick(context.Background())
}

func (r *rig) say(from int64, text string) {
	r.tg.record(event{Chat: from, Kind: "user_text", Text: text})
	r.upd++
	m := &tgMessage{From: &tgUser{ID: from, FirstName: "X"}, Text: text}
	m.Chat.ID, m.Chat.Type = from, "private"
	r.b.Handle(context.Background(), Update{UpdateID: r.upd, Message: m})
	r.b.Tick(context.Background())
}

func (r *rig) lesson() *Lesson { return r.b.st.Lessons["2027-02-01"] }

func contains(t *testing.T, s, sub string) {
	t.Helper()
	if !strings.Contains(s, sub) {
		t.Fatalf("ожидалось %q в:\n%s", sub, s)
	}
}

// ---------------------------------------------------------------- тесты расписания

func TestNoMessagesBefore10AndNotOnOtherDays(t *testing.T) {
	r := newRig(t)
	r.at(1, "09:59")
	if n := len(r.tg.msgs); n != 0 {
		t.Fatalf("до 10:00 сообщений: %d, ожидалось 0", n)
	}
	r = newRig(t)
	r.at(2, "10:00") // бот впервые запущен во вторник: прошлый понедельник — не его зона ответственности
	r.at(3, "14:00")
	if n := len(r.tg.msgs); n != 0 {
		t.Fatalf("сообщений: %d, ожидалось 0", n)
	}
}

func TestAskAt10BothAndRepeatAt14OnlyToSilent(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	if len(r.tg.to(denis)) != 1 || len(r.tg.to(mentor)) != 1 {
		t.Fatal("в 10:00 вопрос должен прийти обоим")
	}
	r.at(1, "10:00") // повторный тик не дублирует
	r.click(denis, "att:2027-02-01:yes")
	r.tg.reset()
	r.at(1, "14:00")
	if len(r.tg.to(denis)) != 0 {
		t.Fatal("ответившему повтор не нужен")
	}
	if m := r.tg.to(mentor); len(m) != 1 || !strings.HasPrefix(m[0].Text, "Повторно") {
		t.Fatalf("наставнику должен прийти повтор: %+v", m)
	}
	r.at(1, "14:30")
	if len(r.tg.to(mentor)) != 1 {
		t.Fatal("повтор только один раз")
	}
}

func TestBothAnsweredNoRepeat(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.click(mentor, "att:2027-02-01:yes")
	r.tg.reset()
	r.at(1, "14:00")
	r.at(1, "16:00")
	if len(r.tg.msgs) != 0 {
		t.Fatalf("ответили оба — уведомлений быть не должно: %+v", r.tg.msgs)
	}
}

func TestBotDownAt10CatchesUp(t *testing.T) {
	r := newRig(t)
	r.at(1, "11:37") // бот был выключен в 10:00
	if len(r.tg.to(denis)) != 1 {
		t.Fatal("после запуска вопрос должен уйти сразу")
	}
	r.at(1, "14:05")
	if len(r.tg.to(denis)) != 2 {
		t.Fatal("в 14:00 — повтор")
	}
}

func TestRestartDoesNotResend(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	if err := r.b.st.Save(); err != nil {
		t.Fatal(err)
	}
	st, err := LoadState(r.b.st.path)
	if err != nil {
		t.Fatal(err)
	}
	r.b.st = st
	r.tg.reset()
	r.at(1, "10:30")
	if len(r.tg.msgs) != 0 {
		t.Fatal("после перезапуска вопрос не должен повторяться")
	}
}

// ---------------------------------------------------------------- изменение ответа

func TestChangeBefore16AndForceMajorAfter(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.at(1, "12:00")
	r.click(denis, "att:2027-02-01:no")
	r.say(denis, "срочно вызвали на работу")
	if m := r.lesson().Mark(RoleStudent); m.Answer != AnsNo || m.ForceMajor || m.Reason != "срочно вызвали на работу" {
		t.Fatalf("до 16:00 отказ без пометки форс-мажор: %+v", m)
	}
	r.later(10 * time.Second)
	r.click(denis, "att:2027-02-01:yes") // до 16:00 можно вернуть
	if r.lesson().Mark(RoleStudent).Answer != AnsYes {
		t.Fatal("до 16:00 ответ меняется свободно")
	}
	r.at(1, "17:20")
	r.click(denis, "att:2027-02-01:no")
	r.say(denis, "заболел ребёнок")
	m := r.lesson().Mark(RoleStudent)
	if m.Answer != AnsNo || !m.ForceMajor {
		t.Fatalf("после 16:00 — только форс-мажор: %+v", m)
	}
	r.later(10 * time.Second)
	r.click(denis, "att:2027-02-01:yes")
	if r.lesson().Mark(RoleStudent).Answer != AnsNo {
		t.Fatal("после 16:00 вернуть «буду» нельзя")
	}
	r.later(31 * time.Second)
	att, _ := r.gh.file("mentor/attendance.md")
	contains(t, att, "форс-мажор")
	contains(t, att, "Денис: заболел ребёнок")
}

func TestDeadlineNotifiesAboutSilent(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.tg.reset()
	r.at(1, "16:00")
	m := r.tg.to(denis)
	if len(m) != 1 || !strings.Contains(m[0].Text, "Преподаватель не ответил") {
		t.Fatalf("Денису — что наставник молчит: %+v", m)
	}
}

// ---------------------------------------------------------------- отмена наставником и ДЗ без занятия

func TestMentorCancelsGivesHomeworkWithoutLesson(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.at(1, "10:20")
	r.click(mentor, "att:2027-02-01:no")
	r.say(mentor, "заболел")
	r.later(61 * time.Second) // уведомление — через минуту, уже с причиной, одним сообщением
	last := r.tg.to(denis)[len(r.tg.to(denis))-1].Text
	contains(t, last, "Преподаватель не сможет")
	contains(t, last, "Причина: заболел")
	r.click(mentor, "hw:2027-02-01:fill")
	r.say(mentor, "Сделать ветку и PR с прошлым ДЗ")
	r.say(mentor, "PR открыт\nописание по шаблону")
	r.click(mentor, "f:nomore")
	r.click(mentor, "f:v:2027-02-08")
	r.click(mentor, "f:send")
	f, ok := r.gh.file("mentor/lessons/2027-02-01.md")
	if !ok {
		t.Fatal("файл ДЗ без занятия не записан")
	}
	contains(t, f, "Не состоялось — ДЗ выдано без занятия")
	contains(t, f, "- [ ] PR открыт")
	contains(t, f, "**Срок:** 2027-02-08")
	r.later(31 * time.Second)
	att, _ := r.gh.file("mentor/attendance.md")
	contains(t, att, "отменено — ДЗ выдано")
	contains(t, att, "наставник: заболел")
	r.tg.reset()
	r.at(1, "18:55")
	if len(r.tg.to(mentor)) != 0 {
		t.Fatal("отменённое занятие — анкету не присылать")
	}
}

// ---------------------------------------------------------------- анкета, дополнение, отзыв

func fillForm(r *rig) {
	r.click(mentor, "form:2027-02-01:start")
	r.click(mentor, "f:t:1") // T03 — текущий пункт
	r.say(mentor, "разобрали input()\nпреобразование типов")
	r.say(mentor, "путает str и int после input()")
	r.click(mentor, "f:p:ai")
	r.click(mentor, "f:p:g2")
	r.say(mentor, "Калькулятор стажа: ввод лет и месяцев, вывод итога")
	r.click(mentor, "f:p:asis")
	r.click(mentor, "f:nomore")
	r.say(mentor, "07.02")
}

func TestLessonFormFlow(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.click(mentor, "att:2027-02-01:yes")
	contains(t, r.tg.to(mentor)[len(r.tg.to(mentor))-1].Text, "сводка") // сводка — сразу после «Буду»
	r.tg.reset()
	r.at(1, "17:00")
	r.at(1, "18:55")
	if m := r.tg.to(mentor); len(m) != 1 || !strings.Contains(m[0].Text, "Заполните анкету") {
		t.Fatalf("в 18:55 — анкета наставнику: %+v", m)
	}
	if len(r.tg.to(denis)) != 0 {
		t.Fatal("ученику анкету не присылать")
	}
	fillForm(r)
	last := r.tg.to(mentor)[len(r.tg.to(mentor))-1]
	contains(t, last.Text, "Проверьте анкету")
	contains(t, last.Text, "T03 Переменные, типы, ввод и вывод")
	r.click(mentor, "f:send")
	f, ok := r.gh.file("mentor/lessons/2027-02-01.md")
	if !ok {
		t.Fatal("файл занятия не записан")
	}
	for _, s := range []string{"# Занятие 2027-02-01 · T03", "## Сложности у Дениса", "- путает str и int после input()",
		"## План устранения", "## Оценка темы наставником\n\nЧастично", "**Срок:** 2027-02-07"} {
		contains(t, f, s)
	}
	contains(t, r.tg.to(denis)[len(r.tg.to(denis))-1].Text, "Преподаватель записал занятие")

	// Дополнить: тот же файл, без нового файла
	before := len(r.gh.files)
	r.click(mentor, "res:2027-02-01:add")
	r.click(mentor, "res:2027-02-01:add_difficulties")
	r.say(mentor, "забывает int() перед сложением")
	r.later(31 * time.Second) // повторная запись того же файла — не чаще раза в 30 секунд
	f2, _ := r.gh.file("mentor/lessons/2027-02-01.md")
	contains(t, f2, "_Дополнено 01.02 18:55:_ забывает int() перед сложением")
	contains(t, f2, "- путает str и int после input()")
	if len(r.gh.files) != before {
		t.Fatal("дополнение не должно создавать новый файл")
	}

	// 20:00 — напоминания нет: анкета заполнена
	r.tg.reset()
	r.at(1, "20:00")
	r.at(2, "10:00")
	if len(r.tg.msgs) != 0 {
		t.Fatalf("анкета заполнена — напоминаний нет: %+v", r.tg.msgs)
	}

	// Отозвать
	r.click(mentor, "res:2027-02-01:revoke")
	r.click(mentor, "res:2027-02-01:revoke_yes")
	if _, ok := r.gh.file("mentor/lessons/2027-02-01.md"); ok {
		t.Fatal("после отзыва файл должен быть удалён")
	}
	contains(t, r.tg.to(denis)[len(r.tg.to(denis))-1].Text, "отозвал")
}

func TestFixFieldFromPreviewAndBadDate(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	r.click(mentor, "form:2027-02-01:start")
	r.click(mentor, "f:t:other")
	r.say(mentor, "Повторение T01–T02")
	r.say(mentor, "повторили git")
	r.click(mentor, "f:p:nodiff")
	r.say(mentor, "нет")
	r.click(mentor, "f:p:g1")
	r.say(mentor, "задание")
	r.say(mentor, "критерий")
	r.click(mentor, "f:nomore")
	r.say(mentor, "31.02")
	contains(t, r.tg.to(mentor)[len(r.tg.to(mentor))-1].Text, "Не понял дату")
	r.say(mentor, "10.02")
	r.click(mentor, "f:fix:grade")
	r.click(mentor, "f:p:g2")
	last := r.tg.to(mentor)[len(r.tg.to(mentor))-1]
	contains(t, last.Text, "Проверьте анкету")
	contains(t, last.Text, "5. Оценка темы: Частично")
	contains(t, last.Text, "срок 10.02.2027")
}

func TestFormNotFilledReminders(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.click(mentor, "att:2027-02-01:yes")
	r.at(1, "18:55")
	r.tg.reset()
	r.at(1, "19:59")
	if len(r.tg.msgs) != 0 {
		t.Fatal("до 20:00 напоминаний нет")
	}
	r.at(1, "20:00")
	if m := r.tg.to(mentor); len(m) != 1 || !strings.Contains(m[0].Text, "Напоминание") {
		t.Fatalf("в 20:00 — напоминание наставнику: %+v", m)
	}
	r.at(1, "23:00")
	r.at(2, "09:59")
	if len(r.tg.to(mentor)) != 1 {
		t.Fatal("до 10:00 вторника — без повторов")
	}
	r.at(2, "10:00")
	m := r.tg.to(mentor)
	if len(m) != 2 || !strings.Contains(m[1].Text, "КРИТИЧНО") || len(m[1].KB) == 0 {
		t.Fatalf("во вторник 10:00 — критическое напоминание с кнопкой: %+v", m)
	}
	if d := r.tg.to(denis); len(d) != 1 || !strings.Contains(d[0].Text, "Свяжись с ним") {
		t.Fatalf("Денису — сразу сообщение, что анкета не заполнена: %+v", d)
	}
	r.at(2, "15:00")
	if len(r.tg.to(mentor)) != 2 || len(r.tg.to(denis)) != 1 {
		t.Fatal("критическое — один раз")
	}
	// Наставник может заполнить анкету позже кнопкой из напоминания
	r.click(mentor, "form:2027-02-01:start")
	if d := r.b.st.Dialogs[mentor]; d == nil || d.Date != "2027-02-01" {
		t.Fatal("анкета за понедельник должна открыться во вторник")
	}
}

func TestStudentCannotFillForm(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	r.click(denis, "form:2027-02-01:start")
	r.say(denis, "/lesson")
	if r.b.st.Dialogs[denis] != nil {
		t.Fatal("ученик не может открыть анкету")
	}
}

// ---------------------------------------------------------------- доступ и надёжность

// sendContact — Денис отправляет контакт (скрепка → Контакт).
func (r *rig) sendContact(from, userID int64, first, lastName string) {
	r.tg.record(event{Chat: from, Kind: "user_text", Text: "👤 Контакт: " + strings.TrimSpace(first+" "+lastName)})
	r.upd++
	m := &tgMessage{From: &tgUser{ID: from}, Contact: &tgContact{UserID: userID, FirstName: first, LastName: lastName}}
	m.Chat = tgChat{ID: from, Type: "private"}
	r.b.Handle(context.Background(), Update{UpdateID: r.upd, Message: m})
}

// shareUser — Денис выбрал человека кнопкой «Выбрать преподавателя» (список чатов и контактов Telegram).
func (r *rig) shareUser(from, userID int64, first, lastName, username string) {
	r.tg.record(event{Chat: from, Kind: "user_text", Text: "👤 выбран в Telegram: " + strings.TrimSpace(first+" "+lastName)})
	r.upd++
	m := &tgMessage{From: &tgUser{ID: from}, UsersShared: &tgUsersShared{RequestID: 1,
		Users: []tgUser{{ID: userID, FirstName: first, LastName: lastName, Username: username}}}}
	m.Chat = tgChat{ID: from, Type: "private"}
	r.b.Handle(context.Background(), Update{UpdateID: r.upd, Message: m})
}

// addMentor — Денис добавляет преподавателя контактом, преподаватель нажимает «Старт».
func addMentor(r *rig) {
	r.say(denis, "/mentor_add")
	r.shareUser(denis, mentor, "Иван", "Петров", "ivan_aqa")
	r.click(denis, "madd:ok")
	r.say(mentor, "/start")
}

func TestOnlyAddedUsersCanUseBot(t *testing.T) {
	r := newRig(t)
	r.b.st.MentorID, r.b.st.MentorName, r.b.st.MentorStarted = 0, "", false
	// Посторонний нашёл бота поиском: ни ответа ему, ни запроса Денису.
	r.say(999, "/start")
	r.say(999, "привет")
	r.click(999, "att:2027-02-01:yes")
	r.say(mentor, "/start") // будущий преподаватель тоже пока посторонний
	if len(r.tg.msgs) != 0 || r.tg.calls != 0 {
		t.Fatalf("посторонним бот не отвечает вовсе: сообщений %d, запросов к Telegram %d", len(r.tg.msgs), r.tg.calls)
	}
	// Денис добавляет преподавателя заранее.
	r.say(denis, "/mentor_add")
	contains(t, last(r, denis).Text, "Выбрать преподавателя")
	r.say(denis, "Иван") // не выбор и не контакт
	contains(t, last(r, denis).Text, "Выбери преподавателя кнопкой")
	r.sendContact(denis, 0, "Без", "Телеграма")
	contains(t, last(r, denis).Text, "не виден аккаунт Telegram")
	r.sendContact(denis, mentor, "Иван", "Петров")
	m := last(r, denis)
	contains(t, m.Text, "Как подписать преподавателя?")
	if m.KB[0][0].Text != "Как в контакте: Иван Петров" {
		t.Fatal(m.KB)
	}
	r.click(denis, "madd:ok")
	contains(t, last(r, denis).Text, "добавлен(а) с ролью «Преподаватель»")
	contains(t, last(r, denis).Text, "https://t.me/lessons_denis_bot")
	if r.b.st.MentorID != mentor || r.b.st.MentorStarted {
		t.Fatal("добавлен, но «Старт» ещё не нажат")
	}
	// До «Старта» ему ничего не уходит (Telegram и не позволит), Денис видит статус.
	r.at(1, "10:00")
	if len(r.tg.to(mentor)) != 0 {
		t.Fatal("до «Старта» преподавателю не пишем")
	}
	r.say(denis, "/users")
	contains(t, last(r, denis).Text, "Иван Петров — Преподаватель (добавлен, ещё не нажал «Старт»)")
	// Преподаватель нажимает «Старт»: первое — памятка «Бот занятий Дениса…», затем запрос утверждения.
	r.say(mentor, "/start")
	got := r.tg.to(mentor)
	if !strings.HasPrefix(got[0].Text, "Бот занятий Дениса.") {
		t.Fatalf("первое сообщение преподавателю: %q", got[0].Text)
	}
	for _, msg := range got {
		if strings.Contains(msg.Text, "Запрос отправлен") {
			t.Fatal("никаких «запрос отправлен владельцу»")
		}
	}
	contains(t, last(r, denis).Text, "нажал «Старт» — подключение преподавателя завершено")
	r.say(denis, "/users")
	contains(t, last(r, denis).Text, "Иван Петров — Преподаватель (подключён)")
	// Повторно добавить нельзя, у преподавателя этой команды нет, посторонние — по-прежнему тишина.
	r.say(denis, "/mentor_add 555 Кто-то")
	contains(t, last(r, denis).Text, "уже добавлен")
	r.say(mentor, "/mentor_add")
	contains(t, last(r, mentor).Text, "только владельцу")
	r.say(mentor, "/users")
	contains(t, last(r, mentor).Text, "только владельцу")
	n := len(r.tg.msgs)
	r.say(555, "/start")
	if len(r.tg.msgs) != n {
		t.Fatal("посторонние — тишина")
	}
}

func TestMentorAddByID(t *testing.T) {
	r := newRig(t)
	r.b.st.MentorID, r.b.st.MentorStarted = 0, false
	r.say(denis, "/mentor_add abc")
	contains(t, last(r, denis).Text, "Формат: /mentor_add ID Имя")
	r.say(denis, "/mentor_add 111 Я сам") // свой ID
	contains(t, last(r, denis).Text, "Формат")
	r.say(denis, "/mentor_add 222 Иван Петров")
	if r.b.st.MentorID != mentor || r.b.st.MentorName != "Иван Петров" {
		t.Fatal("добавление по ID с именем")
	}
	r.click(mentor, "madd:ok") // подделка
	r.say(denis, "/mentor_remove")
	r.say(denis, "/mentor_add 222")
	r.say(denis, "Пётр Иванов")
	if r.b.st.MentorName != "Пётр Иванов" {
		t.Fatal("имя отдельным сообщением")
	}
}

func TestGitHubOutageRetries(t *testing.T) {
	r := newRig(t)
	r.gh.fail = true
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:no")
	r.say(denis, "командировка")
	if len(r.b.st.Outbox) == 0 {
		t.Fatal("при сбое запись должна остаться в очереди")
	}
	r.gh.fail = false
	r.at(1, "12:00")
	r.later(31 * time.Second)
	if len(r.b.st.Outbox) != 0 {
		t.Fatal("после восстановления очередь должна опустеть")
	}
	att, _ := r.gh.file("mentor/attendance.md")
	contains(t, att, "Денис: командировка")
}

func TestStaleButtonRejected(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.at(2, "11:00")
	r.click(denis, "att:2027-02-01:yes")
	if r.lesson().Mark(RoleStudent).Answer != AnsNone {
		t.Fatal("кнопка прошлого понедельника не должна менять отметку")
	}
}

func TestParseDue(t *testing.T) {
	cases := map[string]string{"07.02": "2027-02-07", "7.2": "2027-02-07", "05.01": "2028-01-05", "10.02.2027": "2027-02-10"}
	for in, want := range cases {
		if got, ok := parseDue(in, "2027-02-01"); !ok || got != want {
			t.Errorf("%s → %s, %v; ожидалось %s", in, got, ok, want)
		}
	}
	for _, bad := range []string{"31.02", "завтра", "01.01.2020", ""} {
		if _, ok := parseDue(bad, "2027-02-01"); ok {
			t.Errorf("%q должно быть ошибкой", bad)
		}
	}
}

func TestLongTextsFitTelegramAndFileKeepsAll(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	tooLong := strings.Repeat("очень подробное описание задания ", 300) // ~10 000 символов
	long := strings.Repeat("подробное описание задания ", 120)          // ~3 200 символов — в пределах лимита
	r.click(mentor, "form:2027-02-01:start")
	r.click(mentor, "f:t:0")
	r.say(mentor, "прошли")
	r.click(mentor, "f:p:nodiff")
	r.click(mentor, "f:p:ai")
	r.click(mentor, "f:p:g1")
	r.say(mentor, tooLong)
	contains(t, r.tg.to(mentor)[len(r.tg.to(mentor))-1].Text, "Слишком длинный ответ")
	if d := r.b.st.Dialogs[mentor]; d.Step != "hw_task" {
		t.Fatal("слишком длинный ответ не принимается, шаг не меняется")
	}
	r.later(11 * time.Second) // сократить текст — не мгновенно; части разрезанного сообщения отбрасываются 10 секунд
	r.say(mentor, long)
	r.click(mentor, "f:p:asis")
	r.click(mentor, "f:nomore")
	r.click(mentor, "f:v:2027-02-08")
	r.click(mentor, "f:send")
	f, ok := r.gh.file("mentor/lessons/2027-02-01.md")
	if !ok || !strings.Contains(f, strings.TrimSpace(long)) {
		t.Fatal("в файл должен попасть полный текст ДЗ")
	}
}

func TestAllButtonsWithinTelegramLimits(t *testing.T) {
	for k, v := range presets {
		if len("f:p:"+k) > 64 || v == "" {
			t.Errorf("кнопка %s", k)
		}
	}
	for _, kb := range []Keyboard{Keyboard{{{"➕ Дополнить", "res:2027-02-01:add"}, {"↩️ Отозвать", "res:2027-02-01:revoke"}}}, attendanceKeyboard("2027-02-01", &Mark{}, 600),
		attendanceKeyboard("2027-02-01", &Mark{Answer: AnsYes}, 1000)} {
		for _, row := range kb {
			for _, b := range row {
				if len(b.Data) > 64 {
					t.Errorf("callback_data %q длиннее 64 байт", b.Data)
				}
			}
		}
	}
}

func TestStudentCancelsMentorNotifiedNoForm(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(mentor, "att:2027-02-01:yes")
	r.click(denis, "att:2027-02-01:no")
	r.say(denis, "командировка")
	r.later(61 * time.Second)
	var all []string
	for _, m := range r.tg.to(mentor) {
		all = append(all, m.Text)
	}
	contains(t, strings.Join(all, "\n"), "Выдать Денису ДЗ без занятия")
	r.click(mentor, "hw:2027-02-01:skip")
	r.tg.reset()
	r.at(1, "17:00")
	r.at(1, "18:55")
	r.at(1, "20:00")
	if len(r.tg.to(mentor)) != 0 {
		t.Fatal("занятие отменено — ни сводки, ни анкеты")
	}
	att, _ := r.gh.file("mentor/attendance.md")
	contains(t, att, "| отменено |")
}

func TestMentorNotConnectedYet(t *testing.T) {
	r := newRig(t)
	r.b.st.MentorID = 0
	r.at(1, "10:00")
	contains(t, r.tg.to(denis)[0].Text, "Преподаватель ещё не подключён")
	r.click(denis, "att:2027-02-01:yes")
	r.at(1, "16:00")
	contains(t, r.tg.to(denis)[len(r.tg.to(denis))-1].Text, "не подключён")
	r.at(1, "18:55")
	if len(r.tg.errors) != 0 {
		t.Fatal(r.tg.errors)
	}
}

func TestUnknownTextWithoutDialog(t *testing.T) {
	r := newRig(t)
	r.say(mentor, "привет")
	contains(t, r.tg.to(mentor)[0].Text, "Не понял")
}

// Бот читает настоящие ai/STATE.md и PROGRESS.md: формат этих файлов не должен разойтись с регулярками.
func TestParsesRealRepoFiles(t *testing.T) {
	state, err1 := os.ReadFile("../ai/STATE.md")
	progress, err2 := os.ReadFile("../PROGRESS.md")
	if err1 != nil || err2 != nil {
		t.Skip("файлы репозитория недоступны")
	}
	if reCurrent.FindStringSubmatch(string(state)) == nil {
		t.Fatal("не нашёл «Текущий пункт» в ai/STATE.md")
	}
	if n := len(reRow.FindAllStringSubmatch(string(progress), -1)); n != 120 {
		t.Fatalf("в PROGRESS.md найдено %d пунктов, ожидалось 120", n)
	}
}

func TestToggleSpamGivesOneNotification(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(mentor, "att:2027-02-01:yes")
	r.click(denis, "att:2027-02-01:yes")
	r.tg.reset()
	for i := 0; i < 20; i++ { // Денис щёлкает туда-сюда каждые 6 секунд
		r.later(6 * time.Second)
		if i%2 == 0 {
			r.click(denis, "att:2027-02-01:no")
		} else {
			r.click(denis, "att:2027-02-01:yes")
		}
	}
	r.later(2 * time.Minute)
	if n := len(r.tg.to(mentor)); n != 0 {
		t.Fatalf("итог — «буду», наставник не должен получить ни одного сообщения, получил %d", n)
	}
}

// Нагрузочный тест: тысячи нажатий и посторонних — бот не падает, не спамит и не плодит коммиты.
func TestFloodIsBounded(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	start := time.Now()
	for i := 0; i < 3000; i++ {
		if i%3 == 0 {
			r.click(denis, "att:2027-02-01:no")
		} else {
			r.click(denis, "att:2027-02-01:yes")
		}
	}
	for i := 0; i < 1000; i++ {
		r.say(int64(10000+i), "/start")
	}
	r.b.st.MentorID = mentor
	r.later(2 * time.Minute)
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("4000 событий обрабатывались %v", d)
	}
	if n := len(r.tg.msgs); n > 60 {
		t.Fatalf("отправлено %d сообщений — бот спамит", n)
	}
	t.Logf("нагрузка: сообщений %d, коммитов %d", len(r.tg.msgs), len(r.gh.commits))
	if n := len(r.gh.commits); n > 5 {
		t.Fatalf("сделано %d коммитов — запись не объединяется", n)
	}
	raw, _ := json.Marshal(r.b.st)
	if len(raw) > 20000 {
		t.Fatalf("состояние разрослось до %d байт", len(raw))
	}
}

// ---------------------------------------------------------------- сводка, ДЗ из нескольких заданий, отчёт о решённом ДЗ

func TestBriefOnMentorYesOnceAndCopies(t *testing.T) {
	r := newRig(t)
	r.gh.files["mentor/briefs/2027-02-01.md"] = "# К занятию 2027-02-01\n\n**Вердикт по теме:** T02 — пройдена\n- понятия 3/3 <ok>\n"
	r.b.st.Copies = true
	r.at(1, "10:00")
	r.click(mentor, "att:2027-02-01:yes")
	m := r.tg.to(mentor)
	last := m[len(m)-1].Text
	contains(t, last, "<b>Вердикт по теме:</b> T02 — пройдена")
	contains(t, last, "• понятия 3/3 &lt;ok&gt;")
	if d := r.tg.to(denis); !strings.Contains(d[len(d)-1].Text, "Вердикт") {
		t.Fatal("при включённых копиях Денис получает ту же сводку")
	}
	n := len(r.tg.to(mentor))
	r.later(10 * time.Second)
	r.click(mentor, "att:2027-02-01:no")
	r.later(10 * time.Second)
	r.click(mentor, "att:2027-02-01:yes")
	if len(r.tg.to(mentor)) != n+1 { // +1: просьба указать причину
		t.Fatalf("сводка отправляется один раз: было %d, стало %d", n, len(r.tg.to(mentor)))
	}
}

func TestBriefMissingAlertsStudent(t *testing.T) {
	r := newRig(t)
	delete(r.gh.files, "mentor/briefs/2027-02-01.md")
	r.at(1, "10:00")
	r.click(mentor, "att:2027-02-01:yes")
	contains(t, r.tg.to(denis)[len(r.tg.to(denis))-1].Text, "сводки mentor/briefs/2027-02-01.md")
}

func TestMultiTaskHomeworkInLessonFile(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	r.click(mentor, "form:2027-02-01:start")
	r.click(mentor, "f:t:1")
	r.say(mentor, "прошли")
	r.click(mentor, "f:p:nodiff")
	r.click(mentor, "f:p:ai")
	r.click(mentor, "f:p:g1")
	r.say(mentor, "Посчитать стаж")
	r.say(mentor, "вывод по образцу")
	r.click(mentor, "f:more")
	r.say(mentor, "Найти дубликаты")
	r.click(mentor, "f:p:asis")
	r.click(mentor, "f:nomore")
	r.click(mentor, "f:v:2027-02-08")
	r.click(mentor, "f:send")
	f, _ := r.gh.file("mentor/lessons/2027-02-01.md")
	contains(t, f, "**Заданий:** 2")
	contains(t, f, "### Задание 1\n\nПосчитать стаж")
	contains(t, f, "### Задание 2\n\nНайти дубликаты")
}

func putResult(r *rig, dir string, tasks int) {
	res := HWResult{Lesson: dir, AcceptedAt: "04.02.2027 21:10", Summary: "Задание 2: путал str и int, закрыли подводящими задачами."}
	for i := 1; i <= tasks; i++ {
		res.Tasks = append(res.Tasks, HWResultTask{N: i, Text: fmt.Sprintf("Текст задания %d", i),
			Files: []string{fmt.Sprintf("task_%d.py", i)}, Run: fmt.Sprintf("python task_%d.py", i), Output: "ok", Attempts: i})
		r.gh.files[fmt.Sprintf("homework/%s/task_%d.py", dir, i)] = fmt.Sprintf("print('задание %d')  # a < b", i)
	}
	raw, _ := json.Marshal(res)
	r.gh.files["homework/"+dir+"/result.json"] = string(raw)
}

func TestHomeworkReportWindows(t *testing.T) {
	r := newRig(t)
	r.at(4, "21:10") // четверг, ДЗ принято после 20:00
	putResult(r, "2027-02-01", 2)
	r.later(5 * time.Minute)
	if len(r.tg.to(mentor)) != 0 {
		t.Fatal("после 20:00 — не беспокоить")
	}
	r.at(5, "10:00")
	if len(r.tg.to(mentor)) != 0 {
		t.Fatal("в 10:00 ещё рано — отчёт в 10:01")
	}
	r.at(5, "10:01")
	m := r.tg.to(mentor)
	if len(m) != 1 {
		t.Fatalf("в 10:01 — один отчёт: %+v", m)
	}
	contains(t, m[0].Text, "все задания (2) приняты")
	contains(t, m[0].Text, "Задание 2 «Текст задания 2» — с 2-й попытки")
	contains(t, m[0].Text, "Итог: Задание 2: путал str и int")
	r.at(5, "12:00")
	if len(r.tg.to(mentor)) != 1 {
		t.Fatal("отчёт — один раз")
	}
}

func TestHomeworkReportDaytimeAndNight(t *testing.T) {
	r := newRig(t)
	r.at(4, "15:00")
	putResult(r, "2027-02-01", 1)
	r.later(5 * time.Minute)
	if len(r.tg.to(mentor)) != 1 {
		t.Fatal("днём — отчёт при ближайшей проверке, не позже чем через 5 минут")
	}
	r.at(5, "03:00") // ночью принято ещё одно ДЗ
	putResult(r, "2027-01-25", 1)
	r.at(5, "03:10")
	r.at(5, "10:00")
	if len(r.tg.to(mentor)) != 1 {
		t.Fatal("ночное ДЗ — не раньше 10:01")
	}
	r.at(5, "10:01")
	if len(r.tg.to(mentor)) != 2 {
		t.Fatal("ночное ДЗ — в 10:01")
	}
}

func TestShowSolutionAndReview(t *testing.T) {
	r := newRig(t)
	r.at(4, "15:00")
	putResult(r, "2027-02-01", 2)
	r.gh.files["homework/2027-02-01/task_2.py"] = strings.Repeat("x = 1\n", 1000) // длинный код — файлом
	r.later(5 * time.Minute)
	r.tg.reset()
	r.click(mentor, "hwr:2027-02-01:show")
	var all []string
	for _, m := range r.tg.to(mentor) {
		all = append(all, m.Text)
	}
	text := strings.Join(all, "\n---\n")
	contains(t, text, "<b>Задание 1</b>\nТекст задания 1")
	contains(t, text, "<pre><code class=\"language-python\">print(&#39;задание 1&#39;)  # a &lt; b</code></pre>")
	contains(t, text, "<b>Задание 2</b>")
	if len(r.tg.docs) != 1 {
		t.Fatalf("длинный код — одним файлом: %v", r.tg.docs)
	}
	if strings.Index(text, "Задание 1") > strings.Index(text, "Задание 2") {
		t.Fatal("сначала задание 1, потом задание 2")
	}
	r.click(mentor, "hwr:2027-02-01:review")
	r.say(mentor, "В задании 1 нет обработки пустого ввода")
	r.later(31 * time.Second)
	f, ok := r.gh.file("homework/2027-02-01/review.md")
	if !ok {
		t.Fatal("замечание не записано в репозиторий")
	}
	contains(t, f, "нет обработки пустого ввода")
	contains(t, r.tg.to(denis)[len(r.tg.to(denis))-1].Text, "оставил замечание")
}

func TestInvalidResultReportedOnceThenFixed(t *testing.T) {
	r := newRig(t)
	r.at(4, "15:00")
	r.gh.files["homework/2027-02-01/result.json"] = "{не json"
	r.later(5 * time.Minute)
	r.later(5 * time.Minute)
	if d := r.tg.to(denis); len(d) != 1 || !strings.Contains(d[0].Text, "с ошибкой") {
		t.Fatalf("об ошибке формата — один раз Денису: %+v", d)
	}
	putResult(r, "2027-02-01", 1)
	r.later(5 * time.Minute)
	if len(r.tg.to(mentor)) != 1 {
		t.Fatal("после исправления отчёт уходит наставнику")
	}
}

func TestMentorHasNoAdminCommands(t *testing.T) {
	r := newRig(t)
	r.say(mentor, "/copies on")
	r.say(mentor, "/mentor_remove")
	r.say(mentor, "/status")
	if r.b.st.Copies || r.b.st.MentorID != mentor {
		t.Fatal("управление ботом — только у владельца")
	}
	contains(t, r.tg.to(mentor)[0].Text, "только владельцу")
}

func TestNextWindow(t *testing.T) {
	at := func(hhmm string) time.Time {
		x, _ := time.ParseInLocation("2006-01-02 15:04", "2027-02-04 "+hhmm, msk)
		return x
	}
	cases := map[string]string{"09:59": "2027-02-04 10:01", "10:00": "2027-02-04 10:00", "19:59": "2027-02-04 19:59",
		"20:00": "2027-02-05 10:01", "23:30": "2027-02-05 10:01", "00:10": "2027-02-04 10:01"}
	for in, want := range cases {
		if got := nextWindow(at(in)).Format("2006-01-02 15:04"); got != want {
			t.Errorf("%s → %s, ожидалось %s", in, got, want)
		}
	}
}

// Сводки читаются в Telegram: в шаблоне и в первой сводке не должно быть таблиц, и они должны влезать в сообщения.
func TestBriefTemplateIsTelegramFriendly(t *testing.T) {
	for _, p := range []string{"../mentor/briefs/_TEMPLATE.md", "../mentor/briefs/2027-02-01.md"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Skip("файлы репозитория недоступны")
		}
		for _, ln := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(strings.TrimSpace(ln), "|") {
				t.Fatalf("%s: таблица в сводке — в Telegram она не читается: %q", p, ln)
			}
		}
		for _, part := range splitHTML(mdToHTML(string(raw)), 3800) {
			if len([]rune(part)) > 4096 {
				t.Fatalf("%s: часть длиннее лимита Telegram", p)
			}
		}
	}
}
