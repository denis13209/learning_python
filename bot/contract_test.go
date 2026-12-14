package main

// Три участника — Денис, живой наставник и ИИ-преподаватель — общаются только через бота и файлы репозитория.
// Здесь год занятий проигрывается так, как его увидит каждый из них:
//   - наставник отвечает в боте и заполняет анкеты с самым разным текстом, дополняет и отзывает их;
//   - ИИ-преподаватель читает файлы занятий НЕЗАВИСИМЫМ разборщиком (написан по ai/PROMPT.md, а не по коду бота),
//     кладёт сводки и отчёты о ДЗ;
//   - бот доставляет сводки и отчёты наставнику.
// Проверяется, что каждое слово наставника доходит до ИИ без искажений, а каждый отчёт ИИ — до наставника.

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// ---------------------------------------------------------------- разборщик ИИ-преподавателя

// aiLesson — то, что ИИ-преподаватель понимает из mentor/lessons/ГГГГ-ММ-ДД.md.
type aiLesson struct {
	Date, Topic, Status, Grade, Due string
	Done, Difficulties, Plan        []string
	Tasks                           []aiTask
	Additions                       map[string][]string // раздел → тексты «Дополнено …»
	Sections                        []string
}

type aiTask struct {
	Text     string
	Criteria []string
}

var (
	reAITitle    = regexp.MustCompile(`^# Занятие (\d{4}-\d{2}-\d{2})(?: · (.+))?$`)
	reAIStatus   = regexp.MustCompile(`^\| (Состоялось|Не состоялось — ДЗ выдано без занятия) \| \d{2}\.\d{2}\.\d{4} \d{2}:\d{2} \| (—|\d{2}\.\d{2}\.\d{4} \d{2}:\d{2}) \|$`)
	reAIAddition = regexp.MustCompile(`^- _Дополнено \d{2}\.\d{2} \d{2}:\d{2}:_ (.*)$`)
	reAIDue      = regexp.MustCompile(`^\*\*Срок:\*\* (\d{4}-\d{2}-\d{2}) · \*\*Заданий:\*\* (\d+)$`)
	reAITask     = regexp.MustCompile(`^### Задание (\d+)$`)
)

var aiSectionKey = map[string]string{"Что прошли": "done", "Сложности у Дениса": "difficulties", "План устранения": "plan",
	"Оценка темы наставником": "grade", "ДЗ": "hw", "Комментарий": "note"}

// parseLessonAsAI — строгий разбор: всё, что не укладывается в описанный в PROMPT.md формат, — ошибка.
func parseLessonAsAI(md string) (*aiLesson, error) {
	lines := strings.Split(strings.TrimRight(md, "\n"), "\n")
	l := &aiLesson{Additions: map[string][]string{}}
	m := reAITitle.FindStringSubmatch(lines[0])
	if m == nil {
		return nil, fmt.Errorf("заголовок: %q", lines[0])
	}
	l.Date, l.Topic = m[1], m[2]
	sec, task := "", -1
	inCriteria := false
	for i := 1; i < len(lines); i++ {
		ln := lines[i]
		switch {
		case strings.HasPrefix(ln, "## "):
			sec = aiSectionKey[strings.TrimPrefix(ln, "## ")]
			if sec == "" {
				return nil, fmt.Errorf("строка %d: неизвестный раздел %q", i+1, ln)
			}
			l.Sections = append(l.Sections, sec)
			task, inCriteria = -1, false
			continue
		case sec == "" && reAIStatus.MatchString(ln):
			l.Status = reAIStatus.FindStringSubmatch(ln)[1]
			continue
		case sec == "":
			continue // пояснение и шапка таблицы статуса
		}
		if a := reAIAddition.FindStringSubmatch(ln); a != nil {
			l.Additions[sec] = append(l.Additions[sec], a[1])
			continue
		}
		switch sec {
		case "done", "difficulties", "plan":
			if ln == "" {
				continue
			}
			if !strings.HasPrefix(ln, "- ") {
				return nil, fmt.Errorf("строка %d: в разделе %s не пункт списка: %q", i+1, sec, ln)
			}
			item := strings.TrimPrefix(ln, "- ")
			switch sec {
			case "done":
				l.Done = append(l.Done, item)
			case "difficulties":
				l.Difficulties = append(l.Difficulties, item)
			default:
				l.Plan = append(l.Plan, item)
			}
		case "grade":
			if ln != "" {
				if l.Grade != "" {
					return nil, fmt.Errorf("строка %d: вторая строка оценки", i+1)
				}
				l.Grade = ln
			}
		case "note":
			if ln != "" {
				return nil, fmt.Errorf("строка %d: в комментарии не дополнение: %q", i+1, ln)
			}
		case "hw":
			if d := reAIDue.FindStringSubmatch(ln); d != nil {
				l.Due = d[1]
				continue
			}
			if t := reAITask.FindStringSubmatch(ln); t != nil {
				if fmt.Sprint(len(l.Tasks)+1) != t[1] {
					return nil, fmt.Errorf("строка %d: задания идут не по порядку", i+1)
				}
				l.Tasks = append(l.Tasks, aiTask{})
				task, inCriteria = len(l.Tasks)-1, false
				continue
			}
			if ln == "Без ДЗ." || task < 0 {
				if ln != "" && ln != "Без ДЗ." {
					return nil, fmt.Errorf("строка %d: текст ДЗ вне задания: %q", i+1, ln)
				}
				continue
			}
			if ln == "**Критерии приёмки:**" {
				inCriteria = true
				continue
			}
			if inCriteria {
				if ln == "" {
					continue
				}
				if !strings.HasPrefix(ln, "- [ ] ") {
					return nil, fmt.Errorf("строка %d: критерий без «- [ ]»: %q", i+1, ln)
				}
				l.Tasks[task].Criteria = append(l.Tasks[task].Criteria, strings.TrimPrefix(ln, "- [ ] "))
				continue
			}
			// Текст задания: строки, похожие на разметку, экранированы «\».
			t := &l.Tasks[task]
			if t.Text != "" || ln != "" {
				t.Text += strings.TrimPrefix(ln, `\`) + "\n"
			}
		}
	}
	for i := range l.Tasks {
		l.Tasks[i].Text = strings.TrimSpace(l.Tasks[i].Text)
	}
	if l.Status == "" {
		return nil, fmt.Errorf("нет статуса занятия")
	}
	return l, nil
}

// ---------------------------------------------------------------- наставник

// Тексты, которые наставник может написать на самом деле: списки с маркерами, разметка, код, длинные строки.
var mentorLines = []string{
	"разобрали копирование списков", "решили 3 задачи на срезы", "- уже с дефисом", "• с точкой", "* со звёздочкой",
	"**жирный** текст", "# похоже на заголовок", "| a | b |", "---", "1. нумерованный пункт", "  с отступом  ",
	"<b>html</b> & <i>теги</i>", "код: `print(a[::-1])`", "путь C:\\Users\\denis", "эмодзи 😀 и «кавычки»",
	"_курсив_ и [ссылка](http://x)", "python -m pytest -k \"smoke and not slow\"", strings.Repeat("длинная строка ", 30),
}

func mentorText(rng *rand.Rand, minLines, maxLines int) string {
	n := minLines + rng.Intn(maxLines-minLines+1)
	var out []string
	for i := 0; i < n; i++ {
		out = append(out, mentorLines[rng.Intn(len(mentorLines))])
	}
	return strings.Join(out, "\n")
}

// mentorForm — что наставник на самом деле ввёл.
type mentorForm struct {
	Topic, Grade, Due        string
	Done, Difficulties, Plan string
	Tasks                    []HWTask
	Additions                map[string][]string
	HWOnly                   bool
}

// expectedItems — как ИИ должен увидеть многострочный ответ: по пункту на строку, маркер списка снят.
func expectedItems(text string) []string {
	var out []string
	for _, ln := range strings.Split(strings.TrimSpace(text), "\n") {
		ln = strings.TrimSpace(ln)
		for _, p := range []string{"- ", "• ", "* "} {
			if strings.HasPrefix(ln, p) {
				ln = strings.TrimSpace(strings.TrimPrefix(ln, p))
				break
			}
		}
		if ln != "" {
			out = append(out, strings.ReplaceAll(ln, "|", "/"))
		}
	}
	if len(out) == 0 {
		return []string{"—"}
	}
	return out
}

func fillRandomForm(r *rigX, date string) *mentorForm {
	rng := r.rng
	f := &mentorForm{Additions: map[string][]string{}}
	r.click(mentor, "form:"+date+":start")
	if rng.Intn(3) == 0 {
		r.click(mentor, "f:t:other")
		f.Topic = []string{"Разбор рабочего кейса", "T05 Условия + вопросы по собеседованию", "pytest:\nфикстуры"}[rng.Intn(3)]
		r.say(mentor, f.Topic)
	} else {
		i := rng.Intn(3)
		r.click(mentor, fmt.Sprintf("f:t:%d", i))
		f.Topic = r.b.st.Dialogs[mentor].Choices[i]
	}
	f.Done = mentorText(rng, 1, 5)
	r.say(mentor, f.Done)
	if rng.Intn(3) == 0 {
		r.click(mentor, "f:p:nodiff")
		f.Difficulties = presets["nodiff"]
	} else {
		f.Difficulties = mentorText(rng, 1, 3)
		r.say(mentor, f.Difficulties)
	}
	if rng.Intn(2) == 0 {
		r.click(mentor, "f:p:ai")
		f.Plan = presets["ai"]
	} else {
		f.Plan = mentorText(rng, 1, 3)
		r.say(mentor, f.Plan)
	}
	g := []string{"g1", "g2", "g3"}[rng.Intn(3)]
	r.click(mentor, "f:p:"+g)
	f.Grade = presets[g]
	r.fillHW(f, date, false)
	r.click(mentor, "f:send")
	return f
}

func (r *rigX) fillHW(f *mentorForm, date string, hwOnly bool) {
	rng := r.rng
	n := rng.Intn(4)
	if hwOnly && n == 0 {
		n = 1
	}
	if n == 0 {
		r.click(mentor, "f:nohw")
		return
	}
	for i := 0; i < n; i++ {
		text := mentorText(rng, 1, 4)
		r.say(mentor, text)
		task := HWTask{Text: text}
		if rng.Intn(3) == 0 {
			r.click(mentor, "f:p:asis")
			task.Criteria = presets["asis"]
		} else {
			task.Criteria = mentorText(rng, 1, 3)
			r.say(mentor, task.Criteria)
		}
		f.Tasks = append(f.Tasks, task)
		if i < n-1 {
			r.click(mentor, "f:more")
		} else {
			r.click(mentor, "f:nomore")
		}
	}
	def, _ := time.Parse("2006-01-02", date)
	f.Due = def.AddDate(0, 0, 7).Format("2006-01-02")
	r.click(mentor, "f:v:"+f.Due)
}

// ---------------------------------------------------------------- ИИ-преподаватель

func aiBrief(date, current string) string {
	return "# Сводка к занятию " + date + "\n\n**Коротко:** тема " + current + " — понятий освоено 2 из 3.\n" +
		"**Что нужно от вас:** ничего особого, занятие по плану.\n\n**Подробно по теме:** ai/topics/T03.md\n" +
		"<!-- метка " + date + " -->\n"
}

// aiResult — отчёт о ДЗ, который ИИ строит из того, что сам прочитал в файле занятия.
func aiResult(l *aiLesson, accepted time.Time) string {
	res := HWResult{Lesson: l.Date, AcceptedAt: stamp(accepted), Summary: "Все задания с первой попытки."}
	for i, t := range l.Tasks {
		res.Tasks = append(res.Tasks, HWResultTask{N: i + 1, Text: t.Text, Files: []string{fmt.Sprintf("task_%d.py", i+1)},
			Run: fmt.Sprintf("python task_%d.py", i+1), Output: "ok", Attempts: 1})
	}
	raw, _ := json.Marshal(res)
	return string(raw)
}

// ---------------------------------------------------------------- стенд на год

type rigX struct {
	*rig
	rng *rand.Rand
}

func (r *rigX) setFile(p, c string) {
	r.gh.mu.Lock()
	r.gh.files[p] = c
	r.gh.mu.Unlock()
}

func (r *rigX) runTo(t time.Time) {
	for r.now.Before(t) {
		step := 30 * time.Minute
		if t.Sub(r.now) < step {
			step = t.Sub(r.now)
		}
		r.later(step)
	}
}

func mondayAt(monday time.Time, days int, hhmm string) time.Time {
	t, _ := time.ParseInLocation("2006-01-02 15:04", monday.AddDate(0, 0, days).Format("2006-01-02")+" "+hhmm, msk)
	return t
}

func sameItems(t *testing.T, where string, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s: ИИ понял иначе\n  наставник: %q\n  ИИ:        %q", where, want, got)
	}
}

func mentorSaw(r *rigX, sub string) bool {
	for _, m := range r.tg.to(mentor) {
		if strings.Contains(m.Text, sub) {
			return true
		}
	}
	return false
}

// checkUnderstanding — всё, что ввёл наставник, ИИ видит в файле дословно (с учётом описанных правил записи).
func checkUnderstanding(t *testing.T, date string, f *mentorForm, l *aiLesson) {
	t.Helper()
	w := "занятие " + date
	if f.HWOnly {
		if l.Status != "Не состоялось — ДЗ выдано без занятия" || l.Grade != "" || len(l.Done) != 0 {
			t.Errorf("%s: ДЗ без занятия понято как %q, оценка %q", w, l.Status, l.Grade)
		}
	} else {
		if l.Status != "Состоялось" {
			t.Errorf("%s: статус %q", w, l.Status)
		}
		if l.Topic != oneLine(f.Topic) {
			t.Errorf("%s: тема — наставник %q, ИИ %q", w, f.Topic, l.Topic)
		}
		if l.Grade != f.Grade {
			t.Errorf("%s: оценка — наставник %q, ИИ %q", w, f.Grade, l.Grade)
		}
		sameItems(t, w+", что прошли", l.Done, expectedItems(f.Done))
		sameItems(t, w+", сложности", l.Difficulties, expectedItems(f.Difficulties))
		sameItems(t, w+", план", l.Plan, expectedItems(f.Plan))
	}
	if len(l.Tasks) != len(f.Tasks) {
		t.Fatalf("%s: заданий ДЗ — наставник %d, ИИ %d", w, len(f.Tasks), len(l.Tasks))
	}
	if len(f.Tasks) > 0 && l.Due != f.Due {
		t.Errorf("%s: срок ДЗ — наставник %s, ИИ %s", w, f.Due, l.Due)
	}
	for i, task := range f.Tasks {
		want := strings.TrimSpace(task.Text)
		var trimmed []string
		for _, ln := range strings.Split(want, "\n") {
			trimmed = append(trimmed, strings.TrimSpace(ln))
		}
		if l.Tasks[i].Text != strings.Join(trimmed, "\n") {
			t.Errorf("%s: задание %d —\n  наставник: %q\n  ИИ:        %q", w, i+1, task.Text, l.Tasks[i].Text)
		}
		sameItems(t, fmt.Sprintf("%s: критерии задания %d", w, i+1), l.Tasks[i].Criteria, expectedItems(task.Criteria))
	}
	for field, texts := range f.Additions {
		var want []string
		for _, s := range texts {
			want = append(want, oneLine(s))
		}
		sameItems(t, w+", дополнения к "+field, l.Additions[field], want)
	}
}

// TestThreeParticipantsYear — год: наставник, ИИ-преподаватель и Денис понимают друг друга через бота.
func TestThreeParticipantsYear(t *testing.T) {
	seeds, weeks := []int64{11, 12, 13, 14}, 52
	if testing.Short() {
		seeds, weeks = seeds[:1], 10 // при установке на сервер — короткий прогон
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) {
			t.Parallel()
			threeParticipants(t, seed, weeks)
		})
	}
}

type yearStats struct {
	held, hwOnly, cancelled, additions, revoked, reports, briefs, tasks int
}

func threeParticipants(t *testing.T, seed int64, weeks int) {
	r := &rigX{rig: newRig(t), rng: rand.New(rand.NewSource(seed))}
	rng := r.rng
	r.now, _ = time.ParseInLocation("2006-01-02 15:04", "2027-01-31 12:00", msk)
	var st yearStats
	monday, _ := time.ParseInLocation("2006-01-02", "2027-02-01", msk)
	forms := map[string]*mentorForm{}
	for week := 0; week < weeks; week++ {
		date := monday.Format("2006-01-02")
		// Воскресенье: ИИ кладёт сводку к понедельнику.
		r.runTo(mondayAt(monday, -1, "20:00"))
		r.setFile("mentor/briefs/"+date+".md", aiBrief(date, "T03"))
		// Понедельник 10:00 — вопрос обоим.
		r.runTo(mondayAt(monday, 0, "10:00"))
		cancel := rng.Intn(8) == 0
		r.click(denis, "att:"+date+":yes")
		if cancel {
			r.click(mentor, "att:"+date+":no")
			r.say(mentor, "командировка")
		} else {
			r.click(mentor, "att:"+date+":yes")
			if !mentorSaw(r, "метка "+date) && !mentorSaw(r, "Сводка к занятию "+date) {
				t.Fatalf("%s: наставник нажал «Буду», а сводку не получил", date)
			}
			st.briefs++
		}
		r.runTo(mondayAt(monday, 0, "18:55"))
		var f *mentorForm
		switch {
		case cancel && rng.Intn(2) == 0:
			// ДЗ без занятия
			if l := r.b.st.Lessons[date]; l != nil && l.HWOffered {
				r.click(mentor, "hw:"+date+":fill")
				f = &mentorForm{HWOnly: true, Additions: map[string][]string{}}
				r.fillHW(f, date, true)
				r.click(mentor, "f:send")
				st.hwOnly++
			}
		case cancel:
			st.cancelled++
		default:
			f = fillRandomForm(r, date)
			st.held++
			// Отзыв в течение суток и новая анкета.
			if rng.Intn(10) == 0 {
				r.runTo(mondayAt(monday, 0, "21:00"))
				r.click(mentor, "res:"+date+":revoke")
				r.click(mentor, "res:"+date+":revoke_yes")
				r.runTo(mondayAt(monday, 0, "21:30"))
				if _, ok := r.gh.file("mentor/lessons/" + date + ".md"); ok {
					t.Fatalf("%s: отозванная анкета осталась в репозитории", date)
				}
				// ИИ по ошибке пробует сдать ДЗ по отозванной анкете — бот должен отказать.
				r.setFile("homework/"+date+"/result.json", aiResult(&aiLesson{Date: date, Tasks: []aiTask{{Text: "x"}}}, r.now))
				r.runTo(mondayAt(monday, 0, "21:45"))
				if rep := r.b.st.HWReports[date]; rep == nil || !strings.Contains(rep.Invalid, "отозвана") {
					t.Fatalf("%s: отчёт по отозванной анкете не отклонён: %+v", date, rep)
				}
				r.gh.mu.Lock()
				delete(r.gh.files, "homework/"+date+"/result.json")
				r.gh.mu.Unlock()
				delete(r.b.st.HWReports, date)
				f = fillRandomForm(r, date)
				st.revoked++
			}
		}
		if f != nil {
			forms[date] = f
			// Вторник — суббота: дополнения в разрешённые часы.
			for k := rng.Intn(3); k > 0; k-- {
				r.runTo(mondayAt(monday, 1+rng.Intn(4), fmt.Sprintf("%02d:%02d", 10+rng.Intn(11), rng.Intn(60))))
				fields := []string{"done", "difficulties", "plan", "hw", "note"}
				if f.HWOnly {
					fields = []string{"hw", "note"}
				}
				field := fields[rng.Intn(len(fields))]
				text := mentorText(rng, 1, 2)
				r.click(mentor, "res:"+date+":add")
				r.click(mentor, "res:"+date+":add_"+field)
				r.say(mentor, text)
				f.Additions[field] = append(f.Additions[field], text)
				st.additions++
			}
			// Суббота: ИИ читает анкету так, как написано в PROMPT.md, и сверяет с тем, что вводил наставник.
			r.runTo(mondayAt(monday, 5, "11:00"))
			md, ok := r.gh.file("mentor/lessons/" + date + ".md")
			if !ok {
				t.Fatalf("%s: файла занятия нет", date)
			}
			l, err := parseLessonAsAI(md)
			if err != nil {
				t.Fatalf("%s: ИИ не смог прочитать файл занятия: %v\n%s", date, err, md)
			}
			checkUnderstanding(t, date, f, l)
			// ИИ принял ДЗ полностью — пишет result.json из прочитанного; наставник получает отчёт.
			if len(l.Tasks) > 0 {
				if rng.Intn(6) == 0 { // ИИ ошибся при чтении: потерял задание — бот должен поймать
					bad := *l
					bad.Tasks = bad.Tasks[:len(bad.Tasks)-1]
					if len(bad.Tasks) == 0 {
						bad.Tasks = []aiTask{{Text: "не то задание"}}
					}
					r.setFile("homework/"+date+"/result.json", aiResult(&bad, r.now))
					r.later(6 * time.Minute)
					if rep := r.b.st.HWReports[date]; rep == nil || rep.Invalid == "" {
						t.Fatalf("%s: неверный отчёт ИИ не пойман", date)
					}
					if last(r.rig, denis).Text == "" || !strings.Contains(last(r.rig, denis).Text, "result.json записан с ошибкой") {
						t.Fatalf("%s: Денис не узнал об ошибке отчёта: %q", date, last(r.rig, denis).Text)
					}
				}
				for i := range l.Tasks {
					r.setFile(fmt.Sprintf("homework/%s/task_%d.py", date, i+1), "print('ok')\n")
				}
				r.setFile("homework/"+date+"/result.json", aiResult(l, r.now))
				r.runTo(mondayAt(monday, 5, "12:00"))
				rep := r.b.st.HWReports[date]
				if rep == nil || rep.Invalid != "" || !rep.Sent {
					t.Fatalf("%s: отчёт о ДЗ не дошёл до наставника: %+v", date, rep)
				}
				for i, task := range l.Tasks {
					if !mentorSaw(r, fmt.Sprintf("Задание %d «%s» — с 1-й попытки", i+1, shortTask(task.Text))) {
						t.Errorf("%s: в отчёте наставнику нет задания %q", date, task.Text)
					}
				}
				st.reports++
				st.tasks += len(l.Tasks)
			}
		}
		monday = monday.AddDate(0, 0, 7)
	}
	if len(r.tg.errors) > 0 {
		t.Fatalf("Telegram отклонил бы: %q", r.tg.errors)
	}
	dates := make([]string, 0, len(forms))
	for d := range forms {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	t.Logf("seed %d: занятий %d, ДЗ без занятия %d, отменено %d, отзывов %d, дополнений %d, сводок доставлено %d, "+
		"отчётов о ДЗ %d (заданий %d) — все прочитаны ИИ без искажений", seed, st.held, st.hwOnly, st.cancelled,
		st.revoked, st.additions, st.briefs, st.reports, st.tasks)
}
