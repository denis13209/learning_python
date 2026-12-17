//go:build !js

package main

// Сквозной тест цепочки: живой наставник (в боте) → бот → репозиторий → ИИ-преподаватель → Денис → бот → наставник.
// Бот — настоящий код, Telegram — поддельный сервер с ограничениями Bot API, репозиторий — копия настоящего
// (бот пишет в неё как в LOCAL_REPO). ИИ-преподаватель — bot/e2e/ai_teacher.py: пишет файлы по ai/PROMPT.md,
// считает цифры настоящими ai/scripts/metrics.py и progress.py, проверяет сводку validate_brief.py.
// План и техники — bot/e2e/TEST_PLAN.md. Запуск: go test -run TestE2E -v (при -short пропускается).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// recStore — папка-репозиторий, которая запоминает, какие файлы писал бот.
type recStore struct {
	LocalStore
	mu     sync.Mutex
	writes []string
}

func (s *recStore) Put(ctx context.Context, p, content, msg string) error {
	s.mu.Lock()
	s.writes = append(s.writes, "PUT "+p)
	s.mu.Unlock()
	return s.LocalStore.Put(ctx, p, content, msg)
}

func (s *recStore) Delete(ctx context.Context, p, msg string) error {
	s.mu.Lock()
	s.writes = append(s.writes, "DELETE "+p)
	s.mu.Unlock()
	return s.LocalStore.Delete(ctx, p, msg)
}

type e2e struct {
	*rig
	root, py, script string
	store            *recStore
	findings         []string // наблюдения для отчёта: не дефекты кода, а то, что стоит знать
	out              string   // папка для артефактов прогона (E2E_OUT)
}

func (e *e2e) note(format string, a ...any) {
	s := fmt.Sprintf(format, a...)
	e.findings = append(e.findings, s)
	e.t.Log("НАБЛЮДЕНИЕ: " + s)
}

// ai — шаг ИИ-преподавателя. Файлы, которые пишет бот, ИИ трогать не должен: проверяется до и после.
func (e *e2e) ai(cmd string, plan map[string]any) map[string]any {
	e.t.Helper()
	before := e.botFiles()
	raw, _ := json.Marshal(plan)
	c := exec.Command(e.py, "-I", e.script, "--root", e.root, cmd)
	c.Stdin = strings.NewReader(string(raw))
	var stderr strings.Builder
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		e.t.Fatalf("ИИ-преподаватель (%s %v): %v\n%s", cmd, plan["date"], err, stderr.String())
	}
	var res map[string]any
	if err := json.Unmarshal(out, &res); err != nil {
		e.t.Fatalf("ответ ИИ не JSON: %v\n%s", err, out)
	}
	if after := e.botFiles(); after != before {
		e.t.Errorf("ДЕФЕКТ: ИИ-преподаватель изменил файлы, которые пишет только бот (%s)", cmd)
	}
	return res
}

// botFiles — содержимое файлов, которые пишет только бот.
func (e *e2e) botFiles() string {
	var parts []string
	for _, pat := range []string{"mentor/attendance.md", "mentor/approval.md", "mentor/lessons/*.md", "homework/*/review.md"} {
		files, _ := filepath.Glob(filepath.Join(e.root, pat))
		sort.Strings(files)
		for _, f := range files {
			b, _ := os.ReadFile(f)
			parts = append(parts, f+"\n"+string(b))
		}
	}
	return strings.Join(parts, "\n\x00")
}

func (e *e2e) runTo(t time.Time) {
	for e.now.Before(t) {
		step := time.Minute
		if t.Sub(e.now) < step {
			step = t.Sub(e.now)
		}
		e.later(step)
	}
}

func at(date, hhmm string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", date+" "+hhmm, msk)
	if err != nil {
		panic(err)
	}
	return t
}

func addDays(date string, n int) string {
	t, _ := time.Parse("2006-01-02", date)
	return t.AddDate(0, 0, n).Format("2006-01-02")
}

func dmyOf(date string) string {
	t, _ := time.Parse("2006-01-02", date)
	return t.Format("02.01.2006")
}

// mentorSince — сообщения наставнику после n-го.
func (e *e2e) since(chat int64, n int) []sent { return e.tg.to(chat)[n:] }

func joined(ms []sent) string {
	var s []string
	for _, m := range ms {
		s = append(s, m.Text)
	}
	return strings.Join(s, "\n")
}

type hw struct{ text, criteria string } // criteria "" — кнопка «Как в задании»

type formIn struct {
	topic            int // номер кнопки темы
	done, diff, plan string
	grade            string // g1 Освоено, g2 Частично, g3 Не освоено
	tasks            []hw
}

// fillForm — наставник проходит анкету в боте так, как это делает человек.
func (e *e2e) fillForm(date string, f formIn) {
	e.click(mentor, "form:"+date+":start")
	e.click(mentor, fmt.Sprintf("f:t:%d", f.topic))
	e.say(mentor, f.done)
	if f.diff == "" {
		e.click(mentor, "f:p:nodiff")
	} else {
		e.say(mentor, f.diff)
	}
	if f.plan == "" {
		e.click(mentor, "f:p:ai")
	} else {
		e.say(mentor, f.plan)
	}
	e.click(mentor, "f:p:"+f.grade)
	e.fillTasks(date, f.tasks)
	e.click(mentor, "f:send")
}

func (e *e2e) fillTasks(date string, tasks []hw) {
	if len(tasks) == 0 {
		e.click(mentor, "f:nohw")
		return
	}
	for i, t := range tasks {
		e.say(mentor, t.text)
		if t.criteria == "" {
			e.click(mentor, "f:p:asis")
		} else {
			e.say(mentor, t.criteria)
		}
		if i < len(tasks)-1 {
			e.click(mentor, "f:more")
		} else {
			e.click(mentor, "f:nomore")
		}
	}
	e.click(mentor, "f:v:"+addDays(date, 7))
}

// checkLessonRead — ИИ прочитал анкету ровно так, как её ввёл наставник.
func (e *e2e) checkLessonRead(res map[string]any, date string, f formIn, topic string) {
	e.t.Helper()
	ls, _ := res["lessons_read"].([]any)
	var l map[string]any
	for _, x := range ls {
		if m := x.(map[string]any); m["date"] == date {
			l = m
		}
	}
	if l == nil {
		e.t.Errorf("ДЕФЕКТ: ИИ не нашёл анкету за %s", date)
		return
	}
	list := func(k string) []string {
		var out []string
		for _, x := range l[k].([]any) {
			out = append(out, x.(string))
		}
		return out
	}
	if !strings.HasPrefix(l["topic"].(string), topic) {
		e.t.Errorf("ДЕФЕКТ: тема занятия %s — наставник выбрал %q, ИИ прочитал %q", date, topic, l["topic"])
	}
	if got, want := strings.Join(list("done"), "\n"), f.done; got != want {
		e.t.Errorf("ДЕФЕКТ: «Что прошли» %s — наставник %q, ИИ %q", date, want, got)
	}
	if f.diff != "" && strings.Join(list("difficulties"), "\n") != f.diff {
		e.t.Errorf("ДЕФЕКТ: «Сложности» %s — наставник %q, ИИ %v", date, f.diff, list("difficulties"))
	}
	grades := map[string]string{"g1": "Освоено", "g2": "Частично", "g3": "Не освоено"}
	if l["grade"] != grades[f.grade] {
		e.t.Errorf("ДЕФЕКТ: оценка %s — наставник %q, ИИ %q", date, grades[f.grade], l["grade"])
	}
	tasks, _ := l["tasks"].([]any)
	if len(tasks) != len(f.tasks) {
		e.t.Errorf("ДЕФЕКТ: заданий ДЗ %s — наставник %d, ИИ %d", date, len(f.tasks), len(tasks))
		return
	}
	for i, x := range tasks {
		task := x.(map[string]any)
		if task["text"] != f.tasks[i].text {
			e.t.Errorf("ДЕФЕКТ: задание %d %s — наставник %q, ИИ %q", i+1, date, f.tasks[i].text, task["text"])
		}
	}
}

// expectBrief — наставник нажал «Буду» и сразу получил сводку к занятию date: блоки по порядку, цифры из METRICS.
func (e *e2e) expectBrief(date string, from int, b map[string]any) {
	e.t.Helper()
	got := joined(e.since(mentor, from))
	if !strings.Contains(got, "К занятию "+date) {
		e.t.Errorf("ДЕФЕКТ: %s: наставник нажал «Буду», а сводку не получил. Пришло:\n%s", date, got)
		return
	}
	order := []string{"<b>Коротко:</b>", "<b>Что нужно от вас на занятии:</b>", "<b>🔴 Знания:</b>", "<b>🟡 График:</b>",
		"<b>Неделя в цифрах</b>", "<b>ДЗ от", "<b>Что разбирали</b>", "<b>Вердикт по теме", "<b>Следующая тема:</b>",
		"<b>По вашим записям</b>", "<b>Анализ ИИ</b>", "<b>По дням</b>", "<b>Подробно по теме:</b>", "<b>Как читать.</b>"}
	pos := -1
	for _, h := range order {
		i := strings.Index(got, h)
		if i < 0 {
			e.t.Errorf("ДЕФЕКТ: в сводке %s, которую видит наставник, нет блока %s", date, h)
			continue
		}
		if i < pos {
			e.t.Errorf("ДЕФЕКТ: в сводке %s блок %s стоит не на своём месте", date, h)
		}
		pos = i
	}
	if b != nil {
		for _, ln := range b["week_lines"].([]any) {
			if !strings.Contains(got, strings.TrimPrefix(ln.(string), "- ")) {
				e.t.Errorf("ДЕФЕКТ: строка METRICS не дошла до наставника: %s", ln)
			}
		}
	}
	parts := 0
	for _, m := range e.since(mentor, from) {
		if strings.Contains(m.Text, "<b>") {
			parts++
		}
	}
	e.t.Logf("сводка %s у наставника: %d сообщ., %d символов", date, parts, len([]rune(got)))
	if strings.Contains(got, "**") {
		e.t.Errorf("ДЕФЕКТ: в сводке у наставника видны звёздочки разметки")
	}
}

// checkBriefFile — сводка, которую написал ИИ: проверка validate_brief.py, оракул, объём.
func (e *e2e) checkBriefFile(date string, b map[string]any) {
	e.t.Helper()
	if b["valid"] != true {
		e.t.Errorf("ДЕФЕКТ: validate_brief.py не принял сводку %s:\n%s", date, b["validate"])
	}
	for _, x := range b["oracle"].([]any) {
		e.t.Errorf("ДЕФЕКТ (аналитика): %s: %s", date, x)
	}
	if n := int(b["lines_before_days"].(float64)); n > 30 {
		e.t.Errorf("ДЕФЕКТ: сводка %s: до «По дням» %d строк при лимите 30 (ТЗ 6.6)", date, n)
	}
	if long, _ := b["long_days"].([]any); len(long) > 0 {
		e.t.Errorf("ДЕФЕКТ: строки «По дням» длиннее 120 символов: %v", long)
	}
	if e.out != "" {
		os.WriteFile(filepath.Join(e.out, "brief_"+date+".md"), []byte(b["text"].(string)), 0o644)
		m, _ := os.ReadFile(filepath.Join(e.root, "ai", "METRICS.md"))
		os.WriteFile(filepath.Join(e.out, "metrics_for_"+date+".md"), m, 0o644)
	}
}

// expectHWReport — отчёт о решённом ДЗ: не раньше earliest и не позже latest; к этому моменту — у наставника.
func (e *e2e) expectHWReport(lesson string, earliest, latest time.Time) time.Time {
	e.t.Helper()
	n := len(e.tg.to(mentor))
	for e.now.Before(latest) {
		e.later(time.Minute)
		if strings.Contains(joined(e.since(mentor, n)), "Денис решил ДЗ от "+dmyOf(lesson)) {
			if e.now.Before(earliest) {
				e.t.Errorf("ДЕФЕКТ: отчёт о ДЗ %s пришёл в %s — раньше %s", lesson, e.now.Format("02.01 15:04"),
					earliest.Format("02.01 15:04"))
			}
			e.t.Logf("отчёт о ДЗ %s у наставника в %s (ожидалось %s–%s)", lesson, e.now.Format("02.01 15:04"),
				earliest.Format("02.01 15:04"), latest.Format("02.01 15:04"))
			return e.now
		}
	}
	e.t.Errorf("ДЕФЕКТ: отчёт о ДЗ %s не пришёл наставнику до %s. Состояние: %+v", lesson,
		latest.Format("02.01 15:04"), e.b.st.HWReports[lesson])
	return time.Time{}
}

func copyRepo(t *testing.T, dst string) {
	src, _ := filepath.Abs("..")
	for _, p := range []string{"ai", "mentor", "homework", "practice", "program", "docs", "PROGRESS.md", "SKILLS.md", "README.md"} {
		filepath.Walk(filepath.Join(src, p), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || strings.Contains(path, "__pycache__") {
				return nil
			}
			rel, _ := filepath.Rel(src, path)
			b, _ := os.ReadFile(path)
			os.MkdirAll(filepath.Join(dst, filepath.Dir(rel)), 0o755)
			return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
		})
	}
}

func TestE2EChain(t *testing.T) {
	if testing.Short() {
		t.Skip("сквозной тест цепочки — только полный прогон")
	}
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("нет python3 — ИИ-преподаватель эмулируется на Python")
	}
	root := filepath.Join(t.TempDir(), "repo")
	copyRepo(t, root)
	script, _ := filepath.Abs(filepath.Join("e2e", "ai_teacher.py"))

	tg := &fakeTG{}
	ts := httptest.NewServer(http.HandlerFunc(tg.handler))
	t.Cleanup(ts.Close)
	st, _ := LoadState(filepath.Join(t.TempDir(), "state.json"))
	st.MentorID, st.MentorName, st.MentorStarted = mentor, "Иван Петров", true
	st.Approval = Approval{Status: ApprovedByMentor, By: "Иван Петров", At: time.Date(2027, 1, 25, 18, 40, 0, 0, msk)}
	cfg := Config{TelegramAPI: ts.URL, BotToken: "T", AdminID: denis, LocalRepo: root, StatePath: st.path, Repo: repo, Branch: "main",
		FirstLesson: "2027-02-01", ApprovalDeadline: "2027-02-10"}
	r := &rig{t: t, tg: tg}
	r.b = NewBot(cfg, st)
	store := &recStore{LocalStore: LocalStore{Root: root}}
	r.b.gh = store
	r.b.now = func() time.Time { return r.now }
	r.now = at("2027-01-31", "12:00")
	e := &e2e{rig: r, root: root, py: py, script: script, store: store, out: os.Getenv("E2E_OUT")}
	if e.out != "" {
		os.MkdirAll(e.out, 0o755)
	}

	e2eWeeks(e)

	// Бот пишет только свои файлы.
	for _, w := range store.writes {
		p := strings.SplitN(w, " ", 2)[1]
		ok := p == "mentor/attendance.md" || p == "mentor/approval.md" || strings.HasPrefix(p, "mentor/lessons/") ||
			(strings.HasPrefix(p, "homework/") && strings.HasSuffix(p, "/review.md"))
		if !ok {
			t.Errorf("ДЕФЕКТ: бот записал чужой файл %s", p)
		}
	}
	if len(tg.errors) > 0 {
		t.Errorf("ДЕФЕКТ: Telegram отклонил бы сообщения: %q", tg.errors)
	}
	if e.out != "" {
		dump := func(chat int64, name string) {
			var b strings.Builder
			for _, ev := range tg.timeline {
				if ev.Chat != chat {
					continue
				}
				switch ev.Kind {
				case "user_button":
					fmt.Fprintf(&b, "  [нажата кнопка %s]\n", ev.Text)
				case "user_text":
					fmt.Fprintf(&b, "  > %s\n", strings.ReplaceAll(ev.Text, "\n", "\n  > "))
				case "bot", "doc":
					fmt.Fprintf(&b, "БОТ: %s\n", ev.Text)
					for _, row := range ev.Buttons {
						for _, btn := range row {
							fmt.Fprintf(&b, "   [%s]", btn.Text)
						}
						b.WriteString("\n")
					}
				case "edit":
					fmt.Fprintf(&b, "БОТ (изменил сообщение): %s\n", ev.Text)
				}
				b.WriteString("\n")
			}
			os.WriteFile(filepath.Join(e.out, name), []byte(b.String()), 0o644)
		}
		_ = exec.Command("cp", "-r", root, filepath.Join(e.out, "repo")).Run()
		dump(mentor, "chat_mentor.txt")
		dump(denis, "chat_denis.txt")
		os.WriteFile(filepath.Join(e.out, "findings.txt"), []byte(strings.Join(e.findings, "\n")+"\n"), 0o644)
		for _, p := range []string{"ai/METRICS.md", "PROGRESS.md", "ai/STATE.md", "ai/errors/OPEN.md", "ai/errors/CLOSED.md",
			"mentor/attendance.md"} {
			b, _ := os.ReadFile(filepath.Join(root, p))
			os.WriteFile(filepath.Join(e.out, "final_"+strings.ReplaceAll(p, "/", "_")), b, 0o644)
		}
	}
	t.Logf("наставнику за %s: сообщений %d; Денису: %d", "6 недель", len(tg.to(mentor)), len(tg.to(denis)))
}
