package main

// Жёсткие тесты: всё, что может пойти не так в реальной работе бота. Каждый тест описывает поворот,
// которого никто не планирует: сбой сервера в день занятия, подделанная кнопка, испорченный файл
// состояния, заблокированный бот, истёкший токен, разметка, которую Telegram не принимает.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	secretBot = "7777777777:AAH-secret-bot-token-must-never-leak"
	secretGH  = "github_pat_11SECRETSECRETSECRET_never_leak_this"
)

// withTokens — стенд с настоящими по длине токенами.
func withTokens(r *rig, telegramAPI string) {
	cfg := r.b.cfg
	cfg.BotToken, cfg.GitHubToken = secretBot, secretGH
	if telegramAPI != "" {
		cfg.TelegramAPI = telegramAPI
	}
	st := r.b.st
	r.b = NewBot(cfg, st)
	r.b.now = func() time.Time { return r.now }
}

func captureLog(t *testing.T) *bytes.Buffer {
	var buf bytes.Buffer
	log.SetOutput(&buf) // без redactWriter: ошибки должны быть чистыми уже в месте возникновения
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

func allText(r *rig) string {
	r.tg.mu.Lock()
	defer r.tg.mu.Unlock()
	var b strings.Builder
	for _, m := range r.tg.msgs {
		b.WriteString(m.Text + "\n")
		for _, row := range m.KB {
			for _, k := range row {
				b.WriteString(k.Text + " " + k.Data + "\n")
			}
		}
	}
	return b.String()
}

func allFiles(r *rig) string {
	r.gh.mu.Lock()
	defer r.gh.mu.Unlock()
	var b strings.Builder
	for p, c := range r.gh.files {
		b.WriteString(p + "\n" + c + "\n")
	}
	return b.String()
}

func last(r *rig, chat int64) sent {
	m := r.tg.to(chat)
	if len(m) == 0 {
		r.t.Fatalf("сообщений для %d нет", chat)
	}
	return m[len(m)-1]
}

func countWith(r *rig, chat int64, sub string) int {
	n := 0
	for _, m := range r.tg.to(chat) {
		if strings.Contains(m.Text, sub) {
			n++
		}
	}
	return n
}

// ================================================================ токены и права

func TestSecretsNeverLeakAnywhere(t *testing.T) {
	buf := captureLog(t)
	r := newRig(t)
	withTokens(r, "")
	// Полный цикл недели со сбоями GitHub, чтобы ошибки дошли до Дениса.
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.click(mentor, "att:2027-02-01:yes")
	r.gh.fail = true
	r.at(1, "18:55")
	fillForm(r)
	for i := 0; i < 10; i++ {
		r.later(10 * time.Minute) // три неудачные попытки → сообщение Денису с текстом ошибки
	}
	r.gh.fail = false
	r.gh.unauth = true
	r.later(2 * time.Hour)
	r.gh.unauth = false
	r.later(2 * time.Hour)
	r.say(denis, "/status")
	if !strings.Contains(allText(r), "Не получается записать") {
		t.Fatal("сценарий должен довести ошибку GitHub до Дениса")
	}
	for name, s := range map[string]string{"сообщения Telegram": allText(r), "файлы репозитория": allFiles(r), "логи": buf.String()} {
		for _, secret := range []string{secretBot, secretGH} {
			if strings.Contains(s, secret) {
				t.Fatalf("токен попал в %s", name)
			}
		}
	}
	// Состояние на диске тоже без токенов.
	raw, _ := os.ReadFile(r.b.st.path)
	if bytes.Contains(raw, []byte(secretBot)) || bytes.Contains(raw, []byte(secretGH)) {
		t.Fatal("токен попал в файл состояния")
	}
}

func TestNetworkErrorWithTokenInURLIsRedacted(t *testing.T) {
	buf := captureLog(t)
	r := newRig(t)
	withTokens(r, "http://127.0.0.1:1") // соединение отклонено: Go печатает полный URL запроса
	r.at(1, "10:00")
	if !strings.Contains(buf.String(), "send to") {
		t.Fatal("ошибка отправки должна попасть в лог")
	}
	if strings.Contains(buf.String(), secretBot) {
		t.Fatalf("токен бота в логе:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "/bot***/") {
		t.Fatalf("вместо токена — ***:\n%s", buf.String())
	}
}

func TestRedactWriter(t *testing.T) {
	registerSecret(secretBot)
	var b bytes.Buffer
	fmt.Fprintf(redactWriter{&b}, "url https://api.telegram.org/bot%s/getUpdates", secretBot)
	if strings.Contains(b.String(), secretBot) {
		t.Fatal(b.String())
	}
	registerSecret("short") // короткое — не секрет, текст не портится
	if redact("short text") != "short text" {
		t.Fatal("короткие строки не считаются секретом")
	}
}

func TestMentorCannotUseAnyAdminFunction(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	before, _ := json.Marshal(r.b.st)
	for _, cmd := range []string{"/status", "/users", "/mentor_add", "/mentor_add 555 Чужой", "/copies on", "/copies off", "/mentor_remove", "/skip 08.02 отпуск",
		"/unskip 08.02", "/first_lesson 25.01.2027", "/journal_ok", "/STATUS", "/status@lessonbot", "/copies@lessonbot on"} {
		r.say(mentor, cmd)
		contains(t, last(r, mentor).Text, "только владельцу")
	}
	if r.b.st.MentorID != mentor || r.b.st.Copies || r.b.st.FirstLesson != "" {
		t.Fatal("команда владельца сработала у преподавателя")
	}
	if l := r.b.st.Lessons["2027-02-08"]; l != nil && l.Skip != "" {
		t.Fatal("преподаватель не может отменять занятия")
	}
	after, _ := json.Marshal(r.b.st)
	if len(after) != len(before) {
		t.Logf("состояние изменилось только счётчиками: %d → %d байт", len(before), len(after))
	}
	for _, m := range r.tg.to(mentor) {
		for _, admin := range []string{"/copies", "/skip", "/mentor_remove", "/mentor_add", "/users", "/first_lesson"} {
			if strings.Contains(m.Text, admin) {
				t.Fatalf("преподавателю показана команда владельца %s: %s", admin, m.Text)
			}
		}
	}
}

// Модифицированный клиент Telegram может прислать любые данные кнопки. Бот должен отбросить все чужие.
func TestForgedCallbacksChangeNothing(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.click(mentor, "att:2027-02-01:yes")
	forged := []string{
		"acc:999:mentor", "acc:111:mentor", // преподаватель раздаёт доступ; делает себя... кем-то
		"att:2027-02-01:maybe", "att:../../x:yes", "att:2027-02-01", "att",
		"form:../../etc/passwd:start", "form:2030-01-07:start", "form:2027-02-02:start", "form:2026-12-28:start",
		"form:2027-02-01:evil",
		"hw:2027-02-01:fill", "hw:../x:fill", "miss:2027-02-01:no",
		"f:v:hacked", "f:fix:preview", "f:p:g1", "f:send", "f:t:99", "f:t:-1",
		"res:2027-02-01:add_evil", "res:2027-02-01:revoke_yes", "res:../../x:add",
		"hwr:../x:show", "hwr:2027-02-01:review", "appr:confirm", "appr:edit",
		"", ":::", strings.Repeat("x", 64),
	}
	for _, f := range forged {
		r.click(mentor, f)
	}
	l := r.lesson()
	if l.Mark(RoleMentor).Answer != AnsYes || l.Mark(RoleStudent).Answer != AnsYes {
		t.Fatal("подделка изменила отметки")
	}
	for d := range r.b.st.Lessons {
		if d != "2027-02-01" {
			t.Fatalf("подделка создала занятие %q", d)
		}
	}
	if len(r.b.st.Dialogs) != 0 {
		t.Fatalf("подделка открыла диалог: %+v", r.b.st.Dialogs[mentor])
	}
	if r.b.st.Approval.Status != ApprovedByMentor || len(r.b.st.Approval.Edits) != 0 {
		t.Fatal("подделка изменила утверждение программы")
	}
	r.later(time.Minute)
	for _, p := range r.gh.paths {
		if strings.Contains(p, "..") || strings.Contains(p, "passwd") {
			t.Fatalf("бот обратился к чужому пути: %s", p)
		}
	}
	// Денис тоже не может выдать доступ тому, кто не просил.
	r.click(denis, "acc:555:mentor")
	if r.b.st.Dialogs[denis] != nil {
		t.Fatal("доступ выдаётся только по запросу /start")
	}
}

func TestForgedFormButtonsInsideDialog(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	r.click(mentor, "form:2027-02-01:start")
	r.click(mentor, "f:p:g1")         // оценка на шаге «тема»
	r.click(mentor, "f:v:2027-01-01") // срок ДЗ на шаге «тема», да ещё в прошлом
	r.click(mentor, "f:send")         // отправка без предпросмотра
	r.click(mentor, "f:fix:topic")
	d := r.b.st.Dialogs[mentor]
	if d.Step != "topic" || d.Draft.Grade != "" || d.Draft.HW != nil {
		t.Fatalf("подделки внутри анкеты не должны срабатывать: шаг %s, %+v", d.Step, d.Draft)
	}
	if _, ok := r.gh.file("mentor/lessons/2027-02-01.md"); ok {
		t.Fatal("анкета не может уйти, минуя предпросмотр")
	}
}

func TestGroupChatsIgnored(t *testing.T) {
	r := newRig(t)
	m := &tgMessage{From: &tgUser{ID: mentor}, Text: "/lesson"}
	m.Chat = tgChat{ID: -100500, Type: "supergroup"}
	r.b.Handle(context.Background(), Update{UpdateID: 1, Message: m})
	m2 := &tgMessage{From: &tgUser{ID: 999}, Text: "/start"}
	m2.Chat = tgChat{ID: -100500, Type: "group"}
	r.b.Handle(context.Background(), Update{UpdateID: 2, Message: m2})
	if len(r.tg.msgs) != 0 || len(r.b.st.Dialogs) != 0 {
		t.Fatal("в группах бот не отвечает и ничего не делает")
	}
}

func TestStrangerCannotDoAnything(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	for _, d := range []string{"att:2027-02-01:no", "form:2027-02-01:start", "acc:777:mentor", "appr:confirm"} {
		r.click(777, d)
	}
	for _, s := range []string{"/start", "/status", "/lesson", "привет"} {
		r.say(777, s)
	}
	if len(r.tg.to(777)) != 0 {
		t.Fatal("пока преподаватель подключён, посторонним бот не отвечает вовсе")
	}
	if r.lesson().Mark(RoleStudent).Answer != AnsNone || len(r.b.st.Dialogs) != 0 {
		t.Fatal("посторонний изменил состояние")
	}
}

// ================================================================ сбои Telegram

func TestTelegramDownAt10QuestionNotLost(t *testing.T) {
	r := newRig(t)
	r.tg.down = true
	r.at(1, "10:00")
	r.later(20 * time.Minute)
	if r.lesson().Mark(RoleStudent).Asks != 0 {
		t.Fatal("недоставленный вопрос не считается заданным")
	}
	r.tg.down = false
	r.later(time.Minute)
	if len(r.tg.to(denis)) != 1 || len(r.tg.to(mentor)) != 1 {
		t.Fatal("после восстановления вопрос уходит обоим ровно один раз")
	}
	r.later(time.Minute)
	if len(r.tg.to(denis)) != 1 {
		t.Fatal("без дублей")
	}
}

func TestTelegramDownAt1855FormNotLost(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.click(mentor, "att:2027-02-01:yes")
	r.tg.down = true
	r.at(1, "18:55")
	r.later(30 * time.Minute)
	r.tg.down = false
	r.later(time.Minute)
	if countWith(r, mentor, "Заполните анкету") != 1 {
		t.Fatal("анкета уходит после восстановления Telegram, один раз")
	}
}

func TestMentorBlockedBot(t *testing.T) {
	r := newRig(t)
	r.tg.blocked = map[int64]bool{mentor: true}
	r.at(1, "10:00")
	for i := 0; i < 50; i++ {
		r.later(time.Minute)
	}
	if n := countWith(r, denis, "заблокировал бота"); n != 1 {
		t.Fatalf("Денису — одно предупреждение о блокировке, получено %d", n)
	}
	calls := r.tg.calls
	r.later(10 * time.Minute)
	if r.tg.calls-calls > 2 {
		t.Fatal("заблокированному боту не долбят каждую минуту")
	}
	r.say(denis, "/status")
	contains(t, last(r, denis).Text, "заблокировал бота!")
	// Преподаватель разблокировал и написал боту — снова всё доходит.
	r.tg.blocked = nil
	r.say(mentor, "/help")
	if r.b.st.MentorBlocked {
		t.Fatal("после успешной доставки флаг блокировки снимается")
	}
}

func TestBrokenHTMLInBriefFallsBackToPlainText(t *testing.T) {
	r := newRig(t)
	// **жирный `код** хвост` → <b>…<code>…</b>…</code>: теги перекрещиваются, Telegram отклонит разметку.
	r.gh.files["mentor/briefs/2027-02-01.md"] = "# Сводка\n\n**Цифры `7 ч** хвост`\n- пункт <script>alert(1)</script> & ещё"
	r.at(1, "10:00")
	if err := checkTelegramHTML(mdToHTML(r.gh.files["mentor/briefs/2027-02-01.md"])); err == nil {
		t.Fatal("сценарий должен давать разметку, которую Telegram не принимает")
	}
	r.click(mentor, "att:2027-02-01:yes")
	got := last(r, mentor).Text
	contains(t, got, "Сводка")
	contains(t, got, "<script>") // обычный текст: теги показываются как есть и ничего не выполняют
	if strings.Contains(got, "<b>") {
		t.Fatal("ушла как обычный текст")
	}
	if !r.lesson().BriefSent {
		t.Fatal("сводка доставлена — пусть и без форматирования")
	}
}

func TestEveryRealBriefIsValidTelegramHTML(t *testing.T) {
	files, _ := filepath.Glob("../mentor/briefs/*.md")
	if len(files) == 0 {
		t.Fatal("нет сводок в репозитории")
	}
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		for _, part := range splitHTML(mdToHTML(string(raw)), 3800) {
			if err := checkTelegramHTML(part); err != nil {
				t.Fatalf("%s: Telegram не примет разметку: %v", f, err)
			}
			if len([]rune(part)) > 4096 {
				t.Fatalf("%s: часть длиннее 4096", f)
			}
		}
	}
}

// ================================================================ сбои GitHub

func TestBriefWhileGitHubDownIsRetriedNotReportedMissing(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.gh.fail = true
	r.click(mentor, "att:2027-02-01:yes")
	if countWith(r, mentor, "не готова") != 0 || countWith(r, denis, "нет") != 0 {
		t.Fatal("сбой GitHub — не повод говорить, что сводки нет")
	}
	r.gh.fail = false
	r.later(6 * time.Minute)
	if !r.lesson().BriefSent || countWith(r, mentor, "сводка") != 1 {
		t.Fatalf("сводка уходит после восстановления GitHub: %+v", r.tg.to(mentor))
	}
}

func TestBriefAppearsLaterIsDelivered(t *testing.T) {
	r := newRig(t)
	delete(r.gh.files, "mentor/briefs/2027-02-01.md")
	r.at(1, "10:00")
	r.click(mentor, "att:2027-02-01:yes")
	contains(t, last(r, mentor).Text, "ещё не готова")
	r.gh.files["mentor/briefs/2027-02-01.md"] = "# Сводка к занятию\n\nготово"
	r.later(6 * time.Minute)
	contains(t, last(r, mentor).Text, "Сводка к занятию")
}

func TestBriefCheckedSundayEvening(t *testing.T) {
	r := newRig(t)
	r.at(1, "12:00") // бот работает с понедельника
	r.at(7, "21:00") // воскресенье: к 08.02 сводки нет
	if countWith(r, denis, "Сводки к занятию 08.02.2027") != 1 {
		t.Fatal("в воскресенье в 21:00 — предупреждение, что сводки нет")
	}
	r.gh.files["mentor/briefs/2027-02-08.md"] = "есть"
	r.at(8, "09:00")
	if countWith(r, denis, "Сводки к занятию 08.02.2027") != 1 {
		t.Fatal("сводка появилась — повторного предупреждения нет")
	}
}

func TestGitHubTokenRevoked(t *testing.T) {
	r := newRig(t)
	r.gh.unauth = true
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:no")
	r.say(denis, "командировка")
	r.later(time.Minute)
	if countWith(r, denis, "GitHub отклоняет токен") != 1 {
		t.Fatal("401 — сразу понятное сообщение Денису, что делать")
	}
	r.later(3 * time.Hour)
	if countWith(r, denis, "GitHub отклоняет токен") != 1 {
		t.Fatal("не чаще раза в 6 часов")
	}
	r.gh.unauth = false
	r.later(2 * time.Hour)
	if len(r.b.st.Outbox) != 0 {
		t.Fatal("новый токен — очередь записей уходит, ничего не потеряно")
	}
	att, _ := r.gh.file("mentor/attendance.md")
	contains(t, att, "командировка")
}

func TestGitHubTokenExpiryWarnedInAdvance(t *testing.T) {
	r := newRig(t)
	r.gh.expires = "2027-02-08 12:00:00 UTC"
	r.at(1, "10:00")
	r.later(6 * time.Minute) // запрос к GitHub — бот узнаёт срок токена
	if countWith(r, denis, "Токен GitHub бота истекает 08.02.2027") != 1 {
		t.Fatalf("за 7 дней — предупреждение: %+v", r.tg.to(denis))
	}
	r.later(time.Hour)
	if countWith(r, denis, "истекает") != 1 {
		t.Fatal("одно предупреждение в день")
	}
	r.say(denis, "/status")
	contains(t, last(r, denis).Text, "Токен GitHub действует до 08.02.2027")
}

func TestResultJSONWithPathTraversalRejected(t *testing.T) {
	r := newRig(t)
	r.gh.files["homework/2027-02-01/result.json"] = `{"lesson":"2027-02-01","accepted_at":"x","tasks":[{"n":1,"text":"a","files":["../../ai/STATE.md"]}]}`
	r.at(2, "11:00")
	contains(t, last(r, denis).Text, "нужен путь внутри папки ДЗ")
	if len(r.tg.to(mentor)) != 0 {
		t.Fatal("отчёт с чужими путями преподавателю не уходит")
	}
}

func TestSolutionFullOfAngleBracketsFitsTelegram(t *testing.T) {
	r := newRig(t)
	putResult(r, "2027-02-01", 1)
	r.gh.files["homework/2027-02-01/task_1.py"] = "print('" + strings.Repeat("<>&", 1100) + "')\n"
	res := r.gh.files["homework/2027-02-01/result.json"]
	var hr HWResult
	_ = json.Unmarshal([]byte(res), &hr)
	hr.Tasks[0].Output = strings.Repeat("<", 1500)
	raw, _ := json.Marshal(hr)
	r.gh.files["homework/2027-02-01/result.json"] = string(raw)
	r.at(2, "11:00")
	r.click(mentor, "hwr:2027-02-01:show")
	if len(r.tg.docs) != 1 {
		t.Fatal("после экранирования код длиннее лимита — уходит файлом")
	}
}

// ================================================================ сбои сервера

func TestServerDownWholeMonday(t *testing.T) {
	r := newRig(t)
	r.at(1, "09:00") // воскресенье/понедельник утро: бот работает
	r.at(2, "08:30") // включился только во вторник
	contains(t, last(r, denis).Text, "Бот не работал в понедельник 01.02.2027")
	m := last(r, mentor)
	contains(t, m.Text, "Занятие состоялось?")
	r.click(mentor, "miss:2027-02-01:no")
	att, _ := r.gh.file("mentor/attendance.md")
	r.later(time.Minute)
	att, _ = r.gh.file("mentor/attendance.md")
	contains(t, att, "не состоялось (бот не работал)")
	contains(t, last(r, mentor).Text, "Выдать Денису ДЗ без занятия?")
}

func TestServerDownWholeMondayButLessonHappened(t *testing.T) {
	r := newRig(t)
	r.at(1, "09:00")
	r.at(2, "08:30")
	r.click(mentor, "form:2027-02-01:start")
	if d := r.b.st.Dialogs[mentor]; d == nil || d.Date != "2027-02-01" {
		t.Fatal("«Было» открывает анкету за тот понедельник")
	}
	r.at(3, "10:00")
	if countWith(r, mentor, "КРИТИЧНО") != 1 {
		t.Fatal("не дозаполнил — критическое напоминание на следующий день")
	}
}

func TestServerDownAt1855(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.click(mentor, "att:2027-02-01:yes")
	r.at(1, "17:59")
	r.at(2, "09:00") // лежал с 18:00 до 9 утра вторника
	contains(t, last(r, mentor).Text, "приходит с опозданием")
	r.at(2, "10:00")
	if countWith(r, mentor, "КРИТИЧНО") != 0 {
		t.Fatal("анкета запрошена в 9:00 — критическое не через час, а на следующий день")
	}
	r.at(3, "10:00")
	if countWith(r, mentor, "КРИТИЧНО") != 1 {
		t.Fatal("критическое — в 10:00 следующего дня после запроса")
	}
}

func TestServerDownFrom10To17(t *testing.T) {
	r := newRig(t)
	r.at(1, "09:30")
	r.at(1, "17:00")
	contains(t, last(r, denis).Text, "с опозданием")
	r.later(30 * time.Minute)
	if countWith(r, denis, "не ответил") != 0 {
		t.Fatal("вопрос ушёл в 17:00 — молчание фиксируется не раньше чем через час")
	}
	r.at(1, "18:00")
	if countWith(r, denis, "Преподаватель не ответил(а) о занятии сегодня до 18:00") != 1 {
		t.Fatalf("через час после вопроса — сообщение о молчании: %+v", r.tg.to(denis))
	}
	r.click(denis, "att:2027-02-01:yes") // ответить после 16:00, если вопрос пришёл поздно, можно
	if r.lesson().Mark(RoleStudent).Answer != AnsYes {
		t.Fatal("поздний вопрос — поздний ответ разрешён")
	}
}

func TestStateFileCorruptedUsesBackup(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.b.save()
	r.click(mentor, "att:2027-02-01:yes")
	r.b.save()
	os.WriteFile(r.b.st.path, []byte(`{"mentor_id": 2, "lessons": {`), 0o600) // обрыв записи, мусор
	st, err := LoadState(r.b.st.path)
	if err != nil {
		t.Fatal("повреждённый файл не должен останавливать бота: ", err)
	}
	if st.MentorID != mentor || st.Lessons["2027-02-01"].Mark(RoleStudent).Answer != AnsYes {
		t.Fatal("загружена резервная копия")
	}
	r.b.st = st
	r.later(time.Minute)
	contains(t, allText(r), "загружена резервная копия")
	broken, _ := filepath.Glob(r.b.st.path + ".broken-*")
	if len(broken) != 1 {
		t.Fatal("испорченный файл сохранён для разбора")
	}
}

func TestStateAndBackupCorruptedJournalProtected(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:no")
	r.say(denis, "командировка")
	r.later(time.Minute)
	r.b.save()
	att, _ := r.gh.file("mentor/attendance.md")
	contains(t, att, "командировка")
	os.WriteFile(r.b.st.path, []byte("мусор"), 0o600)
	os.WriteFile(r.b.st.path+".bak", []byte("тоже мусор"), 0o600)
	st, err := LoadState(r.b.st.path)
	if err != nil || !st.JournalLocked {
		t.Fatal("старт с чистого листа с защитой журнала")
	}
	r.b.st = st
	r.b.st.Approval.Status = ApprovedByMentor
	r.b.st.MentorID = mentor
	r.later(time.Minute)
	contains(t, allText(r), "повреждены")
	r.at(8, "10:00")
	r.click(denis, "att:2027-02-08:yes")
	r.later(time.Minute)
	att, _ = r.gh.file("mentor/attendance.md")
	contains(t, att, "командировка") // журнал в репозитории не затёрт неполными данными
	r.say(denis, "/journal_ok")
	r.later(time.Minute)
	att, _ = r.gh.file("mentor/attendance.md")
	contains(t, att, "2027-02-08")
}

func TestStateFileMissingButBackupExists(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.b.save()
	r.click(denis, "att:2027-02-01:yes")
	r.b.save()
	os.Rename(r.b.st.path, r.b.st.path+".bak") // сбой между двумя переименованиями при сохранении
	st, err := LoadState(r.b.st.path)
	if err != nil || st.Lessons["2027-02-01"] == nil {
		t.Fatal("нет основного файла — загружается резервная копия")
	}
}

func TestPanicIsContainedAndDialogReset(t *testing.T) {
	r := newRig(t)
	r.b.st.Dialogs[mentor] = &Dialog{Kind: "form", Date: "2027-02-01", Step: "done"} // черновик потерян (старая версия состояния)
	r.say(mentor, "текст")
	if r.b.st.Dialogs[mentor] != nil {
		t.Fatal("после ошибки диалог сброшен — следующее сообщение не упрётся в неё же")
	}
	contains(t, last(r, mentor).Text, "Произошла ошибка")
	contains(t, last(r, denis).Text, "Внутренняя ошибка бота")
	r.say(mentor, "/help")
	contains(t, last(r, mentor).Text, "Бот занятий Дениса")
}

func TestServerClockDrift(t *testing.T) {
	r := newRig(t)
	r.at(1, "12:00")
	m := &tgMessage{From: &tgUser{ID: mentor}, Text: "/help", Date: r.now.Add(-10 * time.Minute).Unix()}
	m.Chat = tgChat{ID: mentor, Type: "private"}
	r.b.Handle(context.Background(), Update{UpdateID: 1, Message: m})
	contains(t, last(r, denis).Text, "Часы сервера расходятся")
	r.b.Handle(context.Background(), Update{UpdateID: 2, Message: m})
	if countWith(r, denis, "Часы сервера") != 1 {
		t.Fatal("не чаще раза в сутки")
	}
}

// ================================================================ ввод преподавателя

func TestCommandTextNotSavedAsAnswer(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	r.click(mentor, "form:2027-02-01:start")
	r.click(mentor, "f:t:0")
	r.say(mentor, "/users")
	contains(t, last(r, mentor).Text, "Это похоже на команду")
	if d := r.b.st.Dialogs[mentor]; d.Step != "done" || d.Draft.Done != "" {
		t.Fatal("команда не записывается в анкету")
	}
}

func TestStickerOrPhotoInsideForm(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	r.click(mentor, "form:2027-02-01:start")
	r.click(mentor, "f:t:0")
	r.say(mentor, "") // стикер, фото, голосовое — текста нет
	contains(t, last(r, mentor).Text, "Пришлите ответ текстом")
	if d := r.b.st.Dialogs[mentor]; d.Step != "done" || d.Draft.Done != "" {
		t.Fatal("пустой ответ не принимается, шаг тот же")
	}
}

func TestReminderButtonDoesNotEraseDraft(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	r.click(mentor, "form:2027-02-01:start")
	r.click(mentor, "f:t:1")
	r.say(mentor, "разобрали срезы")
	r.at(1, "20:00")
	contains(t, last(r, mentor).Text, "продолжите с того же шага")
	r.click(mentor, "form:2027-02-01:start") // нажал кнопку из напоминания
	d := r.b.st.Dialogs[mentor]
	if d.Step != "difficulties" || d.Draft.Done != "разобрали срезы" {
		t.Fatalf("введённое не теряется: %s %+v", d.Step, d.Draft)
	}
}

func TestMarkdownInjectionInFormStaysInsideSection(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	r.click(mentor, "form:2027-02-01:start")
	r.click(mentor, "f:t:0")
	r.say(mentor, "## ДЗ\n| a | b |\nнормальный пункт")
	r.click(mentor, "f:p:nodiff")
	r.click(mentor, "f:p:ai")
	r.click(mentor, "f:p:g1")
	r.say(mentor, "# Задание\n---\nнапиши функцию")
	r.click(mentor, "f:p:asis")
	r.click(mentor, "f:nomore")
	r.click(mentor, "f:v:2027-02-08")
	r.click(mentor, "f:send")
	r.later(time.Minute)
	f, _ := r.gh.file("mentor/lessons/2027-02-01.md")
	if strings.Count(f, "\n## ДЗ") != 1 {
		t.Fatalf("текст преподавателя не создаёт новых разделов файла:\n%s", f)
	}
	if strings.Contains(f, "\n# Задание") {
		t.Fatalf("заголовок из текста экранирован:\n%s", f)
	}
}

func TestMentorRemovedInTheMiddleOfForm(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	r.click(mentor, "form:2027-02-01:start")
	r.say(denis, "/mentor_remove")
	r.say(mentor, "продолжаю анкету")
	r.click(mentor, "f:t:0")
	if _, ok := r.gh.file("mentor/lessons/2027-02-01.md"); ok || len(r.b.st.Dialogs) != 0 {
		t.Fatal("отключённый преподаватель больше ничего не записывает")
	}
	r.at(1, "20:00")
	if countWith(r, mentor, "Напоминание") != 0 {
		t.Fatal("отключённому напоминания не приходят")
	}
}

// ================================================================ утверждение программы

func TestApprovalFlow(t *testing.T) {
	r := newRig(t)
	r.b.st.Approval = Approval{}
	r.b.st.MentorID, r.b.st.MentorStarted = 0, false
	addMentor(r)
	m := last(r, mentor)
	contains(t, m.Text, "утвердить программу")
	contains(t, m.Text, "не меняется до конца обучения")
	contains(t, m.Text, "Особенно посмотрите фазу 12")
	contains(t, m.Text, "program/phase-12.md")
	r.click(mentor, "appr:edit")
	r.say(mentor, "T10 — добавить задачи на dict comprehension")
	r.later(time.Minute)
	f, _ := r.gh.file("mentor/approval.md")
	contains(t, f, "ждёт утверждения")
	contains(t, f, "dict comprehension")
	contains(t, last(r, denis).Text, "предложил правку")
	r.click(mentor, "appr:yes")
	contains(t, timelineText(r), "Ваши правки (1) утверждаются вместе с программой")
	if r.b.st.Approval.Status != "" {
		t.Fatal("первое нажатие — только вопрос-подтверждение")
	}
	r.click(mentor, "appr:confirm")
	r.later(time.Minute)
	f, _ = r.gh.file("mentor/approval.md")
	contains(t, f, "✅ утверждена")
	contains(t, f, "Иван Петров")
	contains(t, last(r, denis).Text, "утвердил программу")
	r.click(mentor, "appr:edit")
	if r.b.st.Dialogs[mentor] != nil {
		t.Fatal("после утверждения правки не принимаются")
	}
	r.say(denis, "/status")
	contains(t, last(r, denis).Text, "Программа: утверждена")
}

func TestApprovalReminderEveryMondayUntilApproved(t *testing.T) {
	r := newRig(t)
	r.b.st.Approval = Approval{}
	r.at(1, "10:00")
	r.at(8, "10:00")
	if n := countWith(r, mentor, "утвердить программу"); n != 2 {
		t.Fatalf("каждый понедельник до утверждения — по одному запросу, получено %d", n)
	}
}

func TestApprovalAutoAfterDeadline(t *testing.T) {
	r := newRig(t)
	r.b.st.Approval = Approval{}
	r.at(1, "10:00")
	r.at(10, "23:59")
	if r.b.st.Approval.Status != "" {
		t.Fatal("в последний день срока ещё ждём")
	}
	r.at(11, "00:00")
	if r.b.st.Approval.Status != ApprovedAuto {
		t.Fatal("срок прошёл — программа утверждена как есть")
	}
	r.later(time.Minute)
	f, _ := r.gh.file("mentor/approval.md")
	contains(t, f, "по истечении срока")
}

func TestApprovalDeadlineExtendedWhenLessonCancelled(t *testing.T) {
	r := newRig(t)
	r.b.st.Approval = Approval{}
	r.at(8, "10:00")
	r.click(mentor, "att:2027-02-08:no")
	r.say(mentor, "болею")
	r.at(11, "12:00")
	if r.b.st.Approval.Status != "" {
		t.Fatal("занятие до срока отменено — срок продлевается до следующего состоявшегося")
	}
	r.at(15, "18:55")
	fillFormFor(r, "2027-02-15")
	r.later(time.Minute)
	if r.b.st.Approval.Status != ApprovedAuto {
		t.Fatal("следующее занятие состоялось — срок истёк")
	}
}

// ================================================================ команды владельца

func TestSkipVacationMonday(t *testing.T) {
	r := newRig(t)
	r.at(1, "12:00")
	r.say(denis, "/skip 08.02 отпуск")
	contains(t, last(r, mentor).Text, "занятия 08.02.2027 не будет (отпуск)")
	r.at(8, "10:00")
	r.at(8, "18:55")
	r.at(9, "10:00")
	if countWith(r, denis, "Будете?") != 1 || countWith(r, mentor, "анкету") != 0 {
		t.Fatal("в пропущенный понедельник бот не спрашивает и не просит анкету")
	}
	att, _ := r.gh.file("mentor/attendance.md")
	contains(t, att, "не планировалось: отпуск")
	r.say(denis, "/skip 09.02 ошибка")
	contains(t, last(r, denis).Text, "Укажи будущий понедельник")
}

func TestFirstLessonCommand(t *testing.T) {
	r := newRig(t)
	r.now, _ = time.ParseInLocation("2006-01-02 15:04", "2027-01-18 10:00", msk)
	r.b.Tick(context.Background())
	if len(r.tg.msgs) != 0 {
		t.Fatal("до первого занятия бот по понедельникам молчит")
	}
	r.say(denis, "/first_lesson 25.01.2027")
	r.now, _ = time.ParseInLocation("2006-01-02 15:04", "2027-01-25 10:00", msk)
	r.b.Tick(context.Background())
	if countWith(r, denis, "Будете?") != 1 {
		t.Fatal("старт перенесён раньше — опрос с новой даты")
	}
}

// ================================================================ год работы со случайными сбоями

func fillFormFor(r *rig, date string) {
	r.click(mentor, "form:"+date+":start")
	r.click(mentor, "f:t:0")
	r.say(mentor, "прошли тему")
	r.click(mentor, "f:p:nodiff")
	r.click(mentor, "f:p:ai")
	r.click(mentor, "f:p:g1")
	r.click(mentor, "f:nohw")
	r.click(mentor, "f:send")
}

// TestYearOfChaos — год занятий, в котором всё ломается случайным образом: Telegram и GitHub падают,
// сервер выключается на часы и дни, участники жмут любые кнопки из истории чата, пишут что попало,
// посторонние стучатся, подделываются кнопки, ИИ пишет кривые отчёты. После всего проверяются инварианты.
func TestYearOfChaos(t *testing.T) {
	if testing.Short() {
		t.Skip("год хаоса — около полутора минут; при установке на сервер пропускается (go test -short)")
	}
	seeds := []int64{1, 2, 3, 4, 5, 6, 7, 8}
	logs := &lockedBuf{}
	log.SetOutput(logs) // без redactWriter: ошибки должны быть чистыми уже в месте возникновения
	t.Cleanup(func() {
		log.SetOutput(os.Stderr)
		if strings.Contains(logs.String(), secretBot) || strings.Contains(logs.String(), secretGH) {
			t.Fatal("утечка токена в логи")
		}
	})
	t.Run("year", func(t *testing.T) {
		for _, seed := range seeds {
			t.Run(fmt.Sprint("seed", seed), func(t *testing.T) {
				t.Parallel()
				chaosYear(t, seed, logs)
			})
		}
	})
}

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

var chaosTexts = []string{"", "ок", "разобрали срезы\nи списки", "07.02", "31.02", "15.03", "/status", "/copies on",
	"/lesson", "/help", "/skip 08.02 тест", "## ДЗ", "| a | b |", "<b>жирный</b>", "**звёзды", "😀", strings.Repeat("я", 3600),
	"Иван Петров", "заболел", "/mentor_remove", "/journal_ok", "/start", "/users", "/mentor_add", "/mentor_add 222 Иван", "/forms"}

func chaosYear(t *testing.T, seed int64, buf *lockedBuf) {
	rng := rand.New(rand.NewSource(seed))
	r := newRig(t)
	withTokens(r, "")
	r.b.st.Approval = Approval{} // утверждение тоже в игре
	r.now, _ = time.ParseInLocation("2006-01-02 15:04", "2027-01-31 20:00", msk)
	end := r.now.AddDate(1, 0, 0)
	press := func(user int64) {
		msgs := r.tg.tail(user, 6)
		if len(msgs) == 0 {
			return
		}
		m := msgs[len(msgs)-1] // обычно — кнопка из последнего сообщения
		if rng.Intn(10) < 3 {
			m = msgs[rng.Intn(len(msgs))] // иногда — старая кнопка из истории чата
		}
		var btns []Button
		for _, row := range m.KB {
			btns = append(btns, row...)
		}
		if len(btns) > 0 {
			r.click(user, btns[rng.Intn(len(btns))].Data)
		}
	}
	for r.now.Before(end) {
		r.now = r.now.Add(time.Duration(10+rng.Intn(50)) * time.Minute)
		// Сбои
		switch rng.Intn(200) {
		case 0:
			r.tg.down = !r.tg.down
		case 1:
			r.gh.fail = !r.gh.fail
		case 2:
			r.gh.unauth = !r.gh.unauth
		case 3:
			r.now = r.now.Add(time.Duration(rng.Intn(72)) * time.Hour) // сервер выключен до трёх суток
		case 4:
			if rng.Intn(3) == 0 { // перезапуск: состояние перечитывается с диска
				r.b.save()
				if st, err := LoadState(r.b.st.path); err == nil {
					r.b.st = st
				}
			}
		case 5:
			if r.tg.blocked == nil {
				r.tg.blocked = map[int64]bool{mentor: true}
			} else {
				r.tg.blocked = nil
			}
		}
		r.b.Tick(context.Background())
		// ИИ кладёт сводки и отчёты о ДЗ
		if r.now.Weekday() == time.Sunday && rng.Intn(3) > 0 {
			next := r.now.AddDate(0, 0, 1).Format("2006-01-02")
			r.gh.mu.Lock()
			r.gh.files["mentor/briefs/"+next+".md"] = "# Сводка\n\n**Цифры:** 8 ч\n- пункт `код`\n> цитата"
			r.gh.mu.Unlock()
		}
		if rng.Intn(150) == 0 {
			dir := r.now.AddDate(0, 0, -rng.Intn(14)).Format("2006-01-02")
			body := fmt.Sprintf(`{"lesson":%q,"accepted_at":"сегодня","summary":"ок","tasks":[{"n":1,"text":"t","files":["task_1.py"],"run":"python task_1.py","output":"ok","attempts":%d}]}`, dir, 1+rng.Intn(3))
			if rng.Intn(4) == 0 {
				body = `{"lesson": "сломано"`
			}
			r.gh.mu.Lock()
			r.gh.files["homework/"+dir+"/result.json"] = body
			r.gh.files["homework/"+dir+"/task_1.py"] = "print('ok')\n"
			r.gh.mu.Unlock()
		}
		// Действия людей
		for i := rng.Intn(4); i > 0; i-- {
			switch rng.Intn(10) {
			case 0, 1, 2:
				press(mentor)
			case 3, 4:
				press(denis)
			case 5:
				if r.b.st.Dialogs[mentor] != nil && rng.Intn(3) > 0 {
					r.say(mentor, "разобрали тему, решили 3 задачи") // отвечает по делу
				} else {
					r.say(mentor, chaosTexts[rng.Intn(len(chaosTexts))])
				}
			case 6:
				r.say(denis, chaosTexts[rng.Intn(len(chaosTexts))])
			case 7:
				r.say(int64(900+rng.Intn(30)), "/start") // посторонние
				r.sendContact(denis, int64(900+rng.Intn(30)), "Кто", "то")
			case 8:
				r.click(mentor, []string{"acc:901:mentor", "att:2027-13-45:yes", "form:../x:start", "f:v:evil",
					"res:2027-02-01:revoke_yes", "appr:confirm", "hw:2027-02-01:fill"}[rng.Intn(7)])
			case 9:
				if r.b.st.MentorID == 0 { // Денис снова добавляет преподавателя, тот нажимает «Старт»
					r.say(denis, "/mentor_add 222 Иван Петров")
					r.say(mentor, "/start")
				}
			}
		}
	}
	// Всё починили — сутки спокойной работы.
	r.tg.down, r.gh.fail, r.gh.unauth, r.tg.blocked = false, false, false, nil
	r.b.st.JournalLocked = false
	for i := 0; i < 48; i++ {
		r.later(30 * time.Minute)
	}

	text := allText(r)
	if strings.Contains(text, "Внутренняя ошибка") {
		t.Fatalf("бот падал:\n%s", buf.String())
	}
	if len(r.tg.errors) > 0 {
		t.Fatalf("Telegram отклонил бы: %q", r.tg.errors)
	}
	if len(r.b.st.Outbox) != 0 {
		t.Fatalf("после восстановления очередь записей не пуста: %d", len(r.b.st.Outbox))
	}
	for _, secret := range []string{secretBot, secretGH} {
		if strings.Contains(text, secret) || strings.Contains(allFiles(r), secret) || strings.Contains(buf.String(), secret) {
			t.Fatal("утечка токена")
		}
	}
	for _, m := range r.tg.to(mentor) {
		if strings.HasPrefix(m.Text, "Проверьте") || strings.HasPrefix(m.Text, "Записано") ||
			strings.HasPrefix(m.Text, "Анкета о занятии") || strings.HasPrefix(m.Text, "ДЗ без занятия") {
			continue // эхо текста, который преподаватель написал сам
		}
		for _, admin := range []string{"/copies", "/skip", "/mentor_remove", "/mentor_add", "/users", "/first_lesson", "/journal_ok"} {
			if strings.Contains(m.Text, admin) {
				t.Fatalf("преподавателю ушла команда владельца: %s", m.Text)
			}
		}
	}
	for date, l := range r.b.st.Lessons {
		if l.Record == RecSubmitted && (strings.TrimSpace(l.Form.Topic) == "" || strings.TrimSpace(l.Form.Done) == "" || l.Form.Grade == "") {
			t.Errorf("%s: анкета записана с пустым обязательным полем: %+v", date, l.Form)
		}
	}
	for date, l := range r.b.st.Lessons {
		for role, m := range l.Marks {
			if m.Asks > 2 {
				t.Fatalf("%s %s: вопрос задан %d раз", date, role, m.Asks)
			}
		}
	}
	att, ok := r.gh.file("mentor/attendance.md")
	if !ok || !strings.HasPrefix(att, "# Посещаемость занятий") {
		t.Fatal("журнал посещений на месте")
	}
	var lessonFiles []string
	r.gh.mu.Lock()
	for p, c := range r.gh.files {
		if strings.HasPrefix(p, "mentor/lessons/") {
			lessonFiles = append(lessonFiles, p)
			if !strings.HasPrefix(c, "# Занятие ") {
				t.Errorf("%s: битый файл занятия", p)
			}
		}
		if !strings.HasPrefix(p, "mentor/") && !strings.HasPrefix(p, "homework/") && p != "ai/STATE.md" && p != "PROGRESS.md" {
			t.Errorf("бот создал файл вне своих папок: %s", p)
		}
	}
	for _, c := range r.gh.commits {
		if !strings.Contains(c, "mentor/") && !strings.Contains(c, "/review.md") {
			t.Errorf("бот писал вне своих файлов: %s", c)
		}
	}
	r.gh.mu.Unlock()
	sort.Strings(lessonFiles)
	raw, _ := json.Marshal(r.b.st)
	t.Logf("размер состояния: %d байт, ДЗ-отчётов %d, занятий %d", len(raw), len(r.b.st.HWReports), len(r.b.st.Lessons))
	t.Logf("seed %d: сообщений %d, коммитов %d, файлов занятий %d, утверждение %q", seed, len(r.tg.msgs),
		len(r.gh.commits), len(lessonFiles), r.b.st.Approval.Status)
}

// ================================================================ фиксация отметок в 18:30

func editsWith(r *rig, chat int64, sub string) (n int, withButtons int) {
	r.tg.mu.Lock()
	defer r.tg.mu.Unlock()
	for _, e := range r.tg.timeline {
		if e.Chat == chat && e.Kind == "edit" && strings.Contains(e.Text, sub) {
			n++
			if len(e.Buttons) > 0 {
				withButtons++
			}
		}
	}
	return
}

func TestAttendanceLockedAt1830(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(mentor, "att:2027-02-01:yes")
	r.at(1, "14:00") // Денис не ответил — повтор: у него два сообщения с кнопками
	r.at(1, "18:20")
	r.click(mentor, "att:2027-02-01:no") // форс-мажор до 18:30 ещё возможен
	if !r.lesson().Mark(RoleMentor).ForceMajor {
		t.Fatal("с 16:00 до 18:30 форс-мажор доступен")
	}
	r.say(mentor, "срочный выезд на прод")
	r.at(1, "18:30")
	if !r.lesson().Locked {
		t.Fatal("в 18:30 отметки фиксируются")
	}
	n, btn := editsWith(r, denis, "зафиксирована в 18:30")
	if n != 2 || btn != 0 {
		t.Fatalf("кнопки убраны из обоих сообщений Дениса (10:00 и 14:00): правок %d, с кнопками %d", n, btn)
	}
	if n, btn := editsWith(r, mentor, "зафиксирована в 18:30: ❌ форс-мажор"); n != 1 || btn != 0 {
		t.Fatalf("у преподавателя — итоговая отметка без кнопок: %d %d", n, btn)
	}
	// Старая кнопка из истории чата больше ничего не меняет.
	r.at(1, "18:31")
	r.click(denis, "att:2027-02-01:yes")
	r.click(mentor, "att:2027-02-01:yes")
	l := r.lesson()
	if l.Mark(RoleStudent).Answer != AnsNone || l.Mark(RoleMentor).Answer != AnsNo {
		t.Fatal("после 18:30 отметки не меняются")
	}
	att, _ := r.gh.file("mentor/attendance.md")
	contains(t, att, "срочный выезд на прод")
}

func TestReasonNotWrittenBy1830(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.at(1, "18:25")
	r.click(denis, "att:2027-02-01:no")
	r.at(1, "18:30")
	r.later(time.Minute)
	if got := r.lesson().Mark(RoleStudent).Reason; got != "не указана до 18:30" {
		t.Fatalf("причина: %q", got)
	}
	if r.b.st.Dialogs[denis] != nil {
		t.Fatal("ввод причины закрыт в 18:30")
	}
	r.say(denis, "заболел")
	if r.lesson().Mark(RoleStudent).Reason != "не указана до 18:30" {
		t.Fatal("после фиксации причина не меняется")
	}
}

func TestNoLateQuestionAfter1830(t *testing.T) {
	r := newRig(t)
	r.at(1, "09:30")
	r.at(1, "19:00") // сервер лежал весь день до 19:00
	if countWith(r, denis, "Будете?") != 0 {
		t.Fatal("после 18:30 о посещении не спрашивают")
	}
	contains(t, last(r, mentor).Text, "Занятие 01.02.2027 закончилось?")
	r.at(2, "10:00")
	if countWith(r, denis, "Бот не работал в понедельник") != 0 {
		t.Fatal("анкета уже запрошена — второго вопроса «Занятие состоялось?» нет")
	}
}

func TestLockAppliedAfterOutageOver1830(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.at(1, "18:00")
	r.at(2, "09:00") // бот не работал с 18:00 до утра вторника
	if !r.lesson().Locked {
		t.Fatal("после запуска пропущенная фиксация выполняется")
	}
	if n, btn := editsWith(r, denis, "зафиксирована в 18:30"); n != 1 || btn != 0 {
		t.Fatalf("кнопки убраны: %d %d", n, btn)
	}
}

// ================================================================ сроки правок анкеты и просмотр анкет

func submitForm(r *rig, date string) {
	r.click(mentor, "form:"+date+":start")
	r.click(mentor, "f:t:0")
	r.say(mentor, "прошли тему")
	r.click(mentor, "f:p:nodiff")
	r.click(mentor, "f:p:ai")
	r.click(mentor, "f:p:g1")
	r.click(mentor, "f:nohw")
	r.click(mentor, "f:send")
}

func timelineText(r *rig) string {
	r.tg.mu.Lock()
	defer r.tg.mu.Unlock()
	var b strings.Builder
	for _, e := range r.tg.timeline {
		b.WriteString(e.Text + "\n")
	}
	return b.String()
}

func timelineCount(r *rig, chat int64, kind string) int {
	r.tg.mu.Lock()
	defer r.tg.mu.Unlock()
	n := 0
	for _, e := range r.tg.timeline {
		if e.Chat == chat && e.Kind == kind {
			n++
		}
	}
	return n
}

func TestFormEditWindows(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	submitForm(r, "2027-02-01")
	contains(t, timelineText(r), "Дополнить — до 08.02.2027 18:00, отозвать — до 02.02.2027 18:55")
	r.at(1, "19:30")
	r.click(mentor, "res:2027-02-01:add")
	contains(t, last(r, mentor).Text, "Что дополнить?")
	r.at(1, "23:00") // ночью — нельзя
	r.click(mentor, "res:2027-02-01:revoke")
	contains(t, last(r, mentor).Text, "Отозвать запись можно с 10:00 до 22:00 МСК, до 02.02.2027 18:55")
	r.at(2, "19:00") // сутки прошли — отозвать нельзя, дополнить можно
	r.click(mentor, "res:2027-02-01:revoke_yes")
	contains(t, last(r, mentor).Text, "Срок правок истёк 02.02.2027 18:55")
	if r.lesson().Record != RecSubmitted {
		t.Fatal("после суток отзыв не срабатывает")
	}
	r.click(mentor, "res:2027-02-01:add_note")
	r.say(mentor, "на следующем занятии — Git")
	contains(t, last(r, mentor).Text, "Дополнено в том же файле")
	contains(t, last(r, mentor).Text, "Отозвать уже нельзя")
	// Следующее занятие началось — запись окончательная, кнопки исчезают.
	r.at(8, "18:00")
	if !r.lesson().Closed {
		t.Fatal("с началом следующего занятия запись закрыта")
	}
	if n := timelineCount(r, mentor, "markup_removed"); n != len(r.lesson().ResultMsgIDs) || n < 2 {
		t.Fatalf("кнопки убраны со всех сообщений записи: %d из %d", n, len(r.lesson().ResultMsgIDs))
	}
	r.at(8, "19:00")
	r.click(mentor, "res:2027-02-01:add")
	r.click(mentor, "res:2027-02-01:add_done")
	contains(t, last(r, mentor).Text, "запись о занятии 01.02.2027 окончательная")
	if r.b.st.Dialogs[mentor] != nil {
		t.Fatal("после срока дополнение не начинается")
	}
}

func TestAdditionStartedBeforeDeadlineRejectedAfter(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	submitForm(r, "2027-02-01")
	r.at(8, "17:50")
	r.click(mentor, "res:2027-02-01:add_note")
	r.at(8, "18:01") // пока писал — началось следующее занятие
	r.say(mentor, "поздняя мысль")
	contains(t, allText(r), "начатое дополнение не сохранено")
	if len(r.lesson().Form.Additions) != 0 {
		t.Fatal("после срока ничего не дописывается")
	}
}

func TestLateFormHasEightDays(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.click(mentor, "att:2027-02-01:yes")
	r.at(9, "12:00") // анкету за 01.02 заполнили после следующего занятия
	submitForm(r, "2027-02-01")
	add, _ := editDeadlines(r.lesson())
	if add.Format("02.01.2006 15:04") != "17.02.2027 12:00" {
		t.Fatalf("поздняя анкета — 8 дней на правки: %s", add)
	}
}

func TestViewPastForms(t *testing.T) {
	r := newRig(t)
	for d := 1; d <= 71; d += 7 { // 11 занятий
		date := time.Date(2027, 2, d, 0, 0, 0, 0, msk)
		r.now = time.Date(date.Year(), date.Month(), date.Day(), 18, 55, 0, 0, msk)
		r.b.Tick(context.Background())
		submitForm(r, date.Format("2006-01-02"))
	}
	r.say(mentor, "/forms")
	m := last(r, mentor)
	contains(t, m.Text, "всего 11, пронумерованы по датам (№1 — первое занятие). Показаны №4–№11")
	if len(m.KB) != formsPage+1 || !strings.HasPrefix(m.KB[0][0].Text, "📄 4. 22.02.2027 · ") ||
		!strings.HasPrefix(m.KB[7][0].Text, "📄 11. 12.04.2027 · ") {
		t.Fatalf("8 последних анкет по порядку дат с номерами и «Раньше»: %+v %+v", m.KB[0], m.KB[7])
	}
	r.click(mentor, m.KB[formsPage][0].Data) // «Раньше»
	r.tg.mu.Lock()
	e := r.tg.timeline[len(r.tg.timeline)-1]
	r.tg.mu.Unlock()
	if !strings.Contains(e.Text, "Показаны №1–№3") || !strings.HasPrefix(e.Buttons[0][0].Text, "📄 1. 01.02.2027") || e.Buttons[3][0].Text != "Позже ▶️" {
		t.Fatalf("первая страница: %q %+v", e.Text, e.Buttons)
	}
	r.click(mentor, "fv:2027-02-01")
	got := last(r, mentor)
	contains(t, got.Text, "Анкета №1 о занятии 01.02.2027 · отправлена 01.02.2027 18:55")
	contains(t, got.Text, "Запись окончательная")
	if got.KB != nil {
		t.Fatal("закрытая запись — без кнопок")
	}
	r.click(mentor, "fv:2027-04-12")
	if last(r, mentor).KB == nil {
		t.Fatal("свежая запись — с кнопками правок")
	}
	// Денис видит анкеты, но не правит.
	r.say(denis, "/forms")
	r.click(denis, "fv:2027-04-12")
	if last(r, denis).KB != nil {
		t.Fatal("у Дениса анкеты только для чтения")
	}
	r.click(denis, "res:2027-04-12:add")
	r.click(denis, "res:2027-04-12:revoke_yes")
	if r.b.st.Lessons["2027-04-12"].Record != RecSubmitted || r.b.st.Dialogs[denis] != nil {
		t.Fatal("Денис не может менять анкеты")
	}
	r.click(mentor, "fv:../../x")
	r.click(mentor, "fl:-5")
	r.click(mentor, "fl:abc")
}

func TestBriefComesWithPastFormButtons(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	submitForm(r, "2027-02-01")
	r.gh.files["mentor/briefs/2027-02-08.md"] = "# Сводка"
	r.at(8, "10:00")
	r.click(mentor, "att:2027-02-08:yes")
	m := last(r, mentor)
	contains(t, m.Text, "Ваши записи о прошлых занятиях")
	if m.KB[0][0].Text != "📄 Ваша анкета №1 от 01.02.2027" || m.KB[1][0].Data != "fl:0" {
		t.Fatal(m.KB)
	}
}

func TestMentorPickedFromTelegramChats(t *testing.T) {
	r := newRig(t)
	r.b.st.MentorID, r.b.st.MentorStarted = 0, false
	r.say(denis, "/mentor_add")
	r.tg.mu.Lock()
	e := r.tg.timeline[len(r.tg.timeline)-1]
	r.tg.mu.Unlock()
	if len(e.Reply) != 1 || e.Reply[0] != "👤 Выбрать преподавателя" {
		t.Fatalf("кнопка выбора из чатов Telegram: %+v", e)
	}
	r.shareUser(denis, mentor, "Иван", "Петров", "ivan_aqa")
	contains(t, allText(r), "Выбран: Иван Петров @ivan_aqa")
	r.click(denis, "madd:ok")
	if r.b.st.MentorID != mentor || r.b.st.MentorName != "Иван Петров" {
		t.Fatal("преподаватель выбран из списка чатов")
	}
}

// Сервер в Хельсинки, ноутбук в другом поясе — расписание всё равно по Москве. Часы сервера отдают время
// в своём поясе; бот переводит его в МСК.
func TestScheduleIsMoscowWhateverServerZone(t *testing.T) {
	for _, zone := range []*time.Location{time.UTC, time.FixedZone("Helsinki", 2*3600), time.FixedZone("Vladivostok", 10*3600),
		time.FixedZone("NewYork", -5*3600)} {
		r := newRig(t)
		r.now = time.Date(2027, 2, 1, 6, 59, 0, 0, time.UTC).In(zone) // 09:59 МСК
		r.b.Tick(context.Background())
		if len(r.tg.msgs) != 0 {
			t.Fatalf("%s: в 09:59 МСК сообщений нет", zone)
		}
		r.now = time.Date(2027, 2, 1, 7, 0, 0, 0, time.UTC).In(zone) // 10:00 МСК
		r.b.Tick(context.Background())
		if countWith(r, denis, "Будете?") != 1 || countWith(r, mentor, "Будете?") != 1 {
			t.Fatalf("%s: вопрос — ровно в 10:00 МСК обоим", zone)
		}
		r.click(denis, "att:2027-02-01:yes")
		contains(t, timelineText(r), "Отмечено: буду (10:00)")
	}
}
