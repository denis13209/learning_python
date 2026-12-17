package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"path"
	"regexp"
	"strings"
	"time"
)

// ---------------------------------------------------------------- решённое ДЗ

// Окно уведомлений о решённом ДЗ (МСК): с 10:00 до 20:00; принятое позже — на следующий день в 10:01.
const (
	hwWindowFrom = 10 * 60
	hwWindowTo   = 20 * 60
	hwPollEvery  = 5 * time.Minute
)

// HWResultTask — одно задание из homework/ГГГГ-ММ-ДД/result.json (пишет ИИ-преподаватель).
type HWResultTask struct {
	N        int      `json:"n"`
	Text     string   `json:"text"`
	Files    []string `json:"files"`
	Run      string   `json:"run"`
	Output   string   `json:"output"`
	Attempts int      `json:"attempts"`
}

// HWResult — файл result.json. Появляется, только когда ИИ принял все задания ДЗ.
type HWResult struct {
	Lesson     string         `json:"lesson"`
	AcceptedAt string         `json:"accepted_at"`
	Summary    string         `json:"summary"`
	Tasks      []HWResultTask `json:"tasks"`
}

// HWReport — что бот знает о решённом ДЗ.
type HWReport struct {
	Dir      string     `json:"dir"`
	Result   HWResult   `json:"result"`
	NotifyAt time.Time  `json:"notify_at"`
	Sent     bool       `json:"sent"`
	Invalid  string     `json:"invalid,omitempty"`
	Reviews  []Addition `json:"reviews,omitempty"`
}

var reDateDir = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// nextWindow — когда можно уведомить наставника о ДЗ, принятом в момент now.
func nextWindow(now time.Time) time.Time {
	m := minutes(now)
	day := time.Date(now.Year(), now.Month(), now.Day(), 10, 1, 0, 0, msk)
	switch {
	case m >= hwWindowFrom && m < hwWindowTo:
		return now
	case m >= hwWindowTo:
		return day.AddDate(0, 0, 1)
	}
	return day
}

func validResult(r *HWResult, dir string) error {
	if r.Lesson != dir {
		return fmt.Errorf("поле lesson = %q, а папка — %s", r.Lesson, dir)
	}
	if len(r.Tasks) == 0 {
		return errors.New("нет заданий в tasks")
	}
	for i, t := range r.Tasks {
		if t.N != i+1 || strings.TrimSpace(t.Text) == "" || len(t.Files) == 0 {
			return fmt.Errorf("задание %d: нужны n=%d, text и files", i+1, i+1)
		}
		for _, f := range t.Files {
			if f == "" || strings.HasPrefix(f, "/") || strings.Contains(f, "..") || strings.Contains(f, "\\") {
				return fmt.Errorf("задание %d: файл %q — нужен путь внутри папки ДЗ", i+1, f)
			}
		}
	}
	if len(r.Tasks) > 20 {
		return errors.New("заданий больше 20")
	}
	return nil
}

// sameTaskText — текст задания из result.json совпадает с текстом из анкеты. ИИ читает файл занятия,
// где строки задания, похожие на заголовок или таблицу, экранированы «\», а переносы строк значения не имеют.
func sameTaskText(fromResult, fromForm string) bool {
	norm := func(s string) string {
		var out []string
		for _, ln := range strings.Split(s, "\n") {
			out = append(out, strings.TrimPrefix(strings.TrimSpace(ln), "\\"))
		}
		return oneLine(strings.Join(out, " "))
	}
	return norm(fromResult) == norm(fromForm)
}

// matchLessonHW — отчёт о ДЗ сверяется с анкетой: то же число заданий и тот же текст каждого.
// Так наставник получает отчёт ровно о том ДЗ, которое выдал, а ошибка чтения анкеты ИИ видна сразу.
func (b *Bot) matchLessonHW(r *HWResult, dir string) error {
	l := b.st.Lessons[dir]
	if l == nil {
		return nil // занятие до запуска бота — сверять не с чем
	}
	switch {
	case l.Record == RecRevoked:
		return fmt.Errorf("анкета за %s отозвана — ДЗ по ней недействительно", dmy(dir))
	case l.Record != RecSubmitted && l.Record != RecHWOnly:
		return fmt.Errorf("анкеты за %s нет — ДЗ ещё не выдано", dmy(dir))
	case l.Form.HW == nil || len(l.Form.HW.Tasks) == 0:
		return fmt.Errorf("в анкете за %s ДЗ нет", dmy(dir))
	case len(r.Tasks) != len(l.Form.HW.Tasks):
		return fmt.Errorf("в анкете заданий %d, в отчёте %d", len(l.Form.HW.Tasks), len(r.Tasks))
	}
	for i, t := range r.Tasks {
		if !sameTaskText(t.Text, l.Form.HW.Tasks[i].Text) {
			return fmt.Errorf("задание %d: текст не совпадает с анкетой — нужен дословно из раздела «ДЗ», «Задание %d»", i+1, i+1)
		}
	}
	return nil
}

// pollHomework раз в hwPollEvery ищет новые homework/ГГГГ-ММ-ДД/result.json.
func (b *Bot) pollHomework(ctx context.Context, now time.Time) {
	if now.Sub(b.st.LastHWPoll) < hwPollEvery {
		return
	}
	b.st.LastHWPoll = now
	if b.st.HWReports == nil {
		b.st.HWReports = map[string]*HWReport{}
	}
	entries, err := b.gh.List(ctx, "homework")
	if err != nil {
		if !errors.Is(err, errNotFound) {
			log.Printf("homework list: %v", err)
		}
		return
	}
	for _, e := range entries {
		old := b.st.HWReports[e.Name]
		if e.Type != "dir" || !reDateDir.MatchString(e.Name) || (old != nil && old.Invalid == "") {
			continue
		}
		raw, _, err := b.gh.Get(ctx, "homework/"+e.Name+"/result.json")
		if err != nil {
			continue // ДЗ ещё не принято целиком
		}
		rep := &HWReport{Dir: e.Name}
		if err := json.Unmarshal([]byte(raw), &rep.Result); err != nil {
			rep.Invalid = err.Error()
		} else if err := validResult(&rep.Result, e.Name); err != nil {
			rep.Invalid = err.Error()
		} else if err := b.matchLessonHW(&rep.Result, e.Name); err != nil {
			rep.Invalid = err.Error()
		}
		b.st.HWReports[e.Name] = rep
		if rep.Invalid != "" {
			if old != nil && old.Invalid == rep.Invalid {
				continue // об этой ошибке уже сообщали
			}
			b.send(ctx, RoleStudent, fmt.Sprintf("Файл homework/%s/result.json записан с ошибкой (%s). "+
				"Попроси ИИ-преподавателя исправить его — до этого наставник не получит отчёт.", e.Name, rep.Invalid), nil)
			continue
		}
		rep.NotifyAt = nextWindow(now)
	}
}

// shortTask — начало текста задания, чтобы наставник сразу видел, о каком задании речь.
func shortTask(s string) string {
	r := []rune(oneLine(s))
	if len(r) <= 60 {
		return string(r)
	}
	return strings.TrimSpace(string(r[:57])) + "…"
}

func attemptsText(n int) string {
	if n <= 1 {
		return "с 1-й попытки"
	}
	return fmt.Sprintf("с %d-й попытки", n)
}

func (b *Bot) sendHWReports(ctx context.Context, now time.Time) {
	if b.st.MentorID == 0 {
		return
	}
	for _, r := range b.st.HWReports {
		if r.Sent || r.Invalid != "" || now.Before(r.NotifyAt) {
			continue
		}
		var lines []string
		for _, t := range r.Result.Tasks {
			lines = append(lines, fmt.Sprintf("Задание %d «%s» — %s", t.N, shortTask(t.Text), attemptsText(t.Attempts)))
		}
		text := fmt.Sprintf("✅ Денис решил ДЗ от %s — все задания (%d) приняты ИИ-преподавателем %s.\n%s",
			dmy(r.Dir), len(r.Result.Tasks), r.Result.AcceptedAt, strings.Join(lines, "\n"))
		if s := strings.TrimSpace(r.Result.Summary); s != "" {
			text += "\n\nИтог: " + s
		}
		text += "\n\nПопытка — сколько раз Денис присылал решение, пока оно не прошло все ваши критерии приёмки."
		kb := Keyboard{{{"📄 Показать решение", "hwr:" + r.Dir + ":show"}}, {{"✍️ Замечание к ДЗ", "hwr:" + r.Dir + ":review"}}}
		if b.send(ctx, RoleMentor, text, kb) == 0 {
			r.NotifyAt = now.Add(5 * time.Minute) // не доставлено — повторим
			continue
		}
		r.Sent = true
		if b.st.Copies {
			b.send(ctx, RoleStudent, "Копия для тебя:\n\n"+text, nil)
		}
	}
}

// showSolution — по каждому заданию: текст, затем код (длинный — файлом), затем вывод запуска.
func (b *Bot) showSolution(ctx context.Context, role, dir string) {
	r := b.st.HWReports[dir]
	if r == nil || r.Invalid != "" {
		b.send(ctx, role, "Решение не найдено.", nil)
		return
	}
	chat := b.chatOf(role)
	for _, t := range r.Result.Tasks {
		head := fmt.Sprintf("<b>Задание %d</b>\n%s", t.N, html.EscapeString(strings.TrimSpace(t.Text)))
		b.sendHTML(ctx, chat, head, nil)
		for _, f := range t.Files {
			p := "homework/" + dir + "/" + path.Clean(f)
			code, _, err := b.gh.Get(ctx, p)
			if err != nil {
				b.sendHTML(ctx, chat, "Файл "+html.EscapeString(f)+" не найден в репозитории.", nil)
				continue
			}
			if len([]rune(html.EscapeString(code))) > 3500 {
				if err := b.tg.SendDocument(ctx, chat, path.Base(f), []byte(code), "Задание "+fmt.Sprint(t.N)+": "+f); err != nil {
					log.Printf("sendDocument: %v", err)
				}
				continue
			}
			b.sendHTML(ctx, chat, fmt.Sprintf("<b>%s</b>\n<pre><code class=\"language-python\">%s</code></pre>",
				html.EscapeString(f), html.EscapeString(code)), nil)
		}
		if strings.TrimSpace(t.Output) != "" {
			out := truncate(t.Output, 700) // после экранирования — не больше 3500 символов
			b.sendHTML(ctx, chat, fmt.Sprintf("<b>Вывод запуска</b> <code>%s</code>\n<pre>%s</pre>",
				html.EscapeString(t.Run), html.EscapeString(out)), nil)
		}
	}
	if role == RoleMentor {
		b.send(ctx, role, "Это всё решение ДЗ от "+dmy(dir)+".",
			Keyboard{{{"✍️ Замечание к ДЗ", "hwr:" + dir + ":review"}}})
	}
}

func (b *Bot) applyReview(ctx context.Context, uid int64, d *Dialog, text string) {
	delete(b.st.Dialogs, uid)
	r := b.st.HWReports[d.Date]
	if r == nil {
		return
	}
	if len(r.Reviews) >= maxAdditions {
		b.send(ctx, RoleMentor, "К этому ДЗ уже 50 замечаний — больше нельзя.", nil)
		return
	}
	r.Reviews = append(r.Reviews, Addition{Field: "review", Text: text, At: b.clock()})
	b.st.Enqueue(&WriteOp{Path: "homework/" + r.Dir + "/review.md", Content: RenderReview(r),
		Message: "Бот: замечание наставника к ДЗ " + r.Dir})
	b.send(ctx, RoleMentor, "Замечание сохранено и передано ИИ-преподавателю: он проработает его с Денисом.", nil)
	b.send(ctx, RoleStudent, fmt.Sprintf("Преподаватель оставил замечание к ДЗ от %s:\n%s", dmy(r.Dir), text), nil)
}

// RenderReview — homework/ГГГГ-ММ-ДД/review.md: замечания наставника к решению.
func RenderReview(r *HWReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Замечания наставника к ДЗ %s\n\n> Файл пишет бот. ИИ-преподаватель прорабатывает каждое замечание как ошибку MENT.\n", r.Dir)
	for _, a := range r.Reviews {
		fmt.Fprintf(&b, "\n## %s\n\n%s\n", stamp(a.At), strings.TrimSpace(a.Text))
	}
	return b.String()
}

// ---------------------------------------------------------------- сводка к занятию

// sendBrief — сводка ИИ-преподавателя наставнику сразу после его «Буду» (или в 17:00 — autoBrief).
func (b *Bot) sendBrief(ctx context.Context, l *Lesson) {
	if l.BriefSent || l.Cancelled() {
		return
	}
	md, _, err := b.gh.Get(ctx, "mentor/briefs/"+l.Date+".md")
	switch {
	case errors.Is(err, errNotFound):
		l.BriefSent = true
		b.send(ctx, RoleMentor, "Сводка к сегодняшнему занятию ещё не готова. Денису сообщено.", nil)
		why := "Преподаватель отметил «Буду», но сводки"
		if l.BriefAuto {
			why = "17:00, занятие не отменено, но сводки"
		}
		b.send(ctx, RoleStudent, why+" mentor/briefs/"+l.Date+
			".md в репозитории нет. Попроси ИИ-преподавателя её дописать — бот отправит её, как только файл появится.", nil)
		l.BriefRetryAt = b.clock().Add(5 * time.Minute)
		return
	case err != nil:
		log.Printf("brief: %v", err)
		l.BriefRetryAt = b.clock().Add(5 * time.Minute) // GitHub недоступен — повторим
		return
	}
	parts := splitHTML(mdToHTML(md), 3800)
	for _, part := range parts {
		if !b.sendHTML(ctx, b.st.MentorID, part, nil) {
			l.BriefRetryAt = b.clock().Add(5 * time.Minute)
			return // сводка уйдёт целиком при следующей попытке
		}
	}
	l.BriefSent, l.BriefRetryAt = true, time.Time{}
	b.sendRecordButtons(ctx, l.Date)
	if b.st.Copies {
		for _, part := range parts {
			b.sendHTML(ctx, b.cfg.AdminID, part, nil)
		}
	}
}

// retryBrief — повтор отправки сводки: GitHub был недоступен или файла ещё не было. До начала занятия.
func (b *Bot) retryBrief(ctx context.Context, l *Lesson, now time.Time) {
	if l.BriefRetryAt.IsZero() || now.Before(l.BriefRetryAt) || minutes(now) >= 18*60 || l.Cancelled() ||
		(l.Mark(RoleMentor).Answer != AnsYes && !l.BriefAuto) {
		return
	}
	if l.BriefSent { // файла не было: проверяем, появился ли
		if _, _, err := b.gh.Get(ctx, "mentor/briefs/"+l.Date+".md"); err != nil {
			l.BriefRetryAt = now.Add(5 * time.Minute)
			return
		}
		l.BriefSent = false
	}
	b.sendBrief(ctx, l)
}

// autoBrief — в 17:00 сводка уходит сама, если наставник не нажал «Буду», а занятие не отменено:
// иначе наставник, который не ответил на вопрос, но пришёл на занятие, остался бы без сводки.
func (b *Bot) autoBrief(ctx context.Context, l *Lesson, now time.Time) {
	min := minutes(now)
	if min < briefAutoAt || min >= 18*60 || l.BriefSent || l.BriefAuto || !l.BriefRetryAt.IsZero() ||
		l.Cancelled() || l.Skip != "" || b.st.MentorID == 0 || now.Format("2006-01-02") != l.Date {
		return
	}
	l.BriefAuto = true
	b.sendBrief(ctx, l)
}

// briefChecks — заранее проверить, что сводка к занятию лежит в репозитории: в воскресенье в 21:00
// и в понедельник в 09:00. Нет — предупредить Дениса, пока есть время.
func (b *Bot) briefChecks(ctx context.Context, now time.Time) {
	if b.st.MentorID == 0 {
		return
	}
	min := minutes(now)
	var date, key string
	switch {
	case now.Weekday() == time.Sunday && min >= briefCheckSun:
		date, key = now.AddDate(0, 0, 1).Format("2006-01-02"), "sun"
	case now.Weekday() == time.Monday && min >= briefCheckMon && min < askFirst:
		date, key = now.Format("2006-01-02"), "mon"
	default:
		return
	}
	if !b.lessonDay(date) {
		return
	}
	l := b.st.Lesson(date)
	for _, k := range l.BriefChecked {
		if k == key {
			return
		}
	}
	_, _, err := b.gh.Get(ctx, "mentor/briefs/"+date+".md")
	if err != nil && !errors.Is(err, errNotFound) {
		return // GitHub недоступен — проверим на следующем тике
	}
	l.BriefChecked = append(l.BriefChecked, key)
	if errors.Is(err, errNotFound) {
		b.send(ctx, RoleStudent, fmt.Sprintf("⚠️ Сводки к занятию %s (mentor/briefs/%s.md) нет в репозитории. "+
			"В понедельник в 10:00 преподаватель нажмёт «Буду» и должен её получить. Попроси ИИ-преподавателя написать сводку.", dmy(date), date), nil)
	}
}

// sendHTML отправляет сообщение с разметкой. Если Telegram не принял разметку (например, ИИ написал в сводке
// незакрытый **), сообщение уходит обычным текстом — лучше без жирного, чем никак. false — не доставлено.
func (b *Bot) sendHTML(ctx context.Context, chat int64, text string, kb Keyboard) bool {
	if chat == 0 {
		return false
	}
	text = redact(text)
	_, err := b.tg.SendHTML(ctx, chat, text, kb)
	if err != nil && strings.Contains(err.Error(), "parse entities") {
		_, err = b.tg.Send(ctx, chat, fitMessage(html.UnescapeString(reTag.ReplaceAllString(text, ""))), kb)
	}
	if err != nil {
		log.Printf("sendHTML: %v", err)
		if strings.Contains(err.Error(), "Forbidden") {
			if chat == b.st.MentorID {
				b.markBlocked(ctx, RoleMentor)
			}
			return true // повторять бессмысленно
		}
		return false
	}
	return true
}

var reTag = regexp.MustCompile(`<[^>]+>`)

var (
	reBold = regexp.MustCompile(`\*\*(.+?)\*\*`)
	reCode = regexp.MustCompile("`([^`]+)`")
	reLink = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
)

// mdToHTML — простая разметка сводки для Telegram: заголовки, списки, жирный, код.
func mdToHTML(md string) string {
	var out []string
	for _, ln := range strings.Split(md, "\n") {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "|") { // таблицы в сводке не используются; на всякий случай — строкой
			if strings.Trim(t, "|-: ") == "" {
				continue
			}
			cells := strings.Split(strings.Trim(t, "|"), "|")
			for i := range cells {
				cells[i] = strings.TrimSpace(cells[i])
			}
			t = strings.Join(cells, " · ")
		}
		e := html.EscapeString(t)
		e = reLink.ReplaceAllString(e, "$1")
		e = reBold.ReplaceAllString(e, "<b>$1</b>")
		e = reCode.ReplaceAllString(e, "<code>$1</code>")
		switch {
		case strings.HasPrefix(t, "#"):
			e = "<b>" + strings.TrimSpace(strings.TrimLeft(e, "#")) + "</b>"
		case strings.HasPrefix(t, "> "):
			e = "<i>" + strings.TrimPrefix(e, "&gt; ") + "</i>"
		case strings.HasPrefix(t, "- "):
			e = "• " + strings.TrimPrefix(e, "- ")
		}
		out = append(out, e)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// splitHTML режет длинный текст по строкам, чтобы каждое сообщение было не длиннее limit символов.
func splitHTML(s string, limit int) []string {
	var parts []string
	var cur strings.Builder
	for _, ln := range strings.Split(s, "\n") {
		if cur.Len() > 0 && len([]rune(cur.String()))+len([]rune(ln))+1 > limit {
			parts = append(parts, cur.String())
			cur.Reset()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n")
		}
		cur.WriteString(ln)
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}
