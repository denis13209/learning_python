package main

import (
	"fmt"
	"strings"
	"time"
)

// Поля анкеты: ключ → заголовок раздела в файле занятия.
var fieldTitles = map[string]string{
	"topic":        "Тема",
	"done":         "Что прошли",
	"difficulties": "Сложности у Дениса",
	"plan":         "План устранения",
	"grade":        "Оценка темы наставником",
	"hw":           "ДЗ",
	"note":         "Комментарий",
}

var weekdays = []string{"вс", "пн", "вт", "ср", "чт", "пт", "сб"}

func dmy(d string) string {
	t, err := time.Parse("2006-01-02", d)
	if err != nil {
		return d
	}
	return t.Format("02.01.2006")
}

func hm(t time.Time) string { return t.Format("15:04") }

func stamp(t time.Time) string { return t.Format("02.01.2006 15:04") }

// bullets превращает многострочный текст в список Markdown.
func bullets(text string) string {
	var out []string
	for _, ln := range strings.Split(strings.TrimSpace(text), "\n") {
		ln = strings.TrimSpace(ln)
		for _, mark := range []string{"- ", "• ", "* "} { // снимается только маркер списка; «**жирный**» и «---» остаются как есть
			if strings.HasPrefix(ln, mark) {
				ln = strings.TrimSpace(strings.TrimPrefix(ln, mark))
				break
			}
		}
		if ln != "" {
			out = append(out, "- "+strings.ReplaceAll(ln, "|", "/"))
		}
	}
	if len(out) == 0 {
		return "- —"
	}
	return strings.Join(out, "\n")
}

func additionsFor(f *Form, field string) string {
	var b strings.Builder
	for _, a := range f.Additions {
		if a.Field == field {
			fmt.Fprintf(&b, "\n- _Дополнено %s:_ %s", a.At.Format("02.01 15:04"), oneLine(a.Text))
		}
	}
	return b.String()
}

// safeMD — текст преподавателя внутри файла: строки, похожие на заголовки или таблицы, экранируются,
// чтобы не сломать структуру файла, которую читают ИИ-преподаватель и бот.
func safeMD(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i, ln := range lines {
		t := strings.TrimSpace(ln) // без отступов: строка с 4 пробелами стала бы блоком кода
		lines[i] = t
		// «**…» и «- [» — так файл размечает срок, число заданий и критерии приёмки: такие строки из текста
		// наставника иначе выглядели бы как разметка бота, и ИИ отрезал бы условие раньше.
		if strings.HasPrefix(t, "#") || strings.HasPrefix(t, "|") || strings.HasPrefix(t, "---") ||
			strings.HasPrefix(t, "**") || strings.HasPrefix(t, "- [") {
			lines[i] = "\\" + t
		}
	}
	return strings.Join(lines, "\n")
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func renderHW(hw *HW) string {
	if hw == nil || len(hw.Tasks) == 0 {
		return "Без ДЗ."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "**Срок:** %s · **Заданий:** %d\n", hw.Due, len(hw.Tasks))
	for i, t := range hw.Tasks {
		fmt.Fprintf(&b, "\n### Задание %d\n\n%s\n\n**Критерии приёмки:**\n\n", i+1, safeMD(t.Text))
		for _, ln := range strings.Split(bullets(t.Criteria), "\n") {
			b.WriteString("- [ ] " + strings.TrimPrefix(ln, "- ") + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// hwList — задания ДЗ коротким списком для Telegram.
func hwList(hw *HW) string {
	var out []string
	for i, t := range hw.Tasks {
		out = append(out, fmt.Sprintf("%d) %s", i+1, oneLine(t.Text)))
	}
	return strings.Join(out, "\n")
}

// RenderLesson — файл mentor/lessons/ГГГГ-ММ-ДД.md.
func RenderLesson(l *Lesson) string {
	f := &l.Form
	var b strings.Builder
	title := "Занятие " + l.Date
	if l.Record == RecSubmitted && f.Topic != "" {
		title += " · " + oneLine(f.Topic) // тема в одну строку: перенос сломал бы заголовок файла
	}
	status := "Состоялось"
	if l.Record == RecHWOnly {
		status = "Не состоялось — ДЗ выдано без занятия"
	}
	edited := "—"
	if !f.EditedAt.IsZero() {
		edited = stamp(f.EditedAt)
	}
	fmt.Fprintf(&b, "# %s\n\n> Файл записал бот по анкете наставника. Изменения — только через бота (кнопка «Дополнить»).\n\n", title)
	fmt.Fprintf(&b, "| Статус | Записано | Дополнено |\n|---|---|---|\n| %s | %s | %s |\n", status, stamp(f.SubmittedAt), edited)
	if l.Record == RecSubmitted {
		fmt.Fprintf(&b, "\n## Что прошли\n\n%s%s\n", bullets(f.Done), additionsFor(f, "done"))
		fmt.Fprintf(&b, "\n## Сложности у Дениса\n\n%s%s\n", bullets(f.Difficulties), additionsFor(f, "difficulties"))
		fmt.Fprintf(&b, "\n## План устранения\n\n%s%s\n", bullets(f.Plan), additionsFor(f, "plan"))
		fmt.Fprintf(&b, "\n## Оценка темы наставником\n\n%s\n", f.Grade)
	}
	fmt.Fprintf(&b, "\n## ДЗ\n\n%s%s\n", renderHW(f.HW), additionsFor(f, "hw"))
	if note := additionsFor(f, "note"); note != "" {
		fmt.Fprintf(&b, "\n## Комментарий\n%s\n", note)
	}
	return b.String()
}

func markCell(m *Mark) string {
	switch m.Answer {
	case AnsYes:
		return "✅ буду (" + hm(m.At) + ")"
	case AnsNo:
		if m.ForceMajor {
			return "❌ форс-мажор (" + m.At.Format("02.01 15:04") + ")"
		}
		return "❌ не буду (" + hm(m.At) + ")"
	}
	return "— нет ответа"
}

// Outcome — итог занятия для журнала.
func Outcome(l *Lesson) string {
	if l.Skip != "" {
		return "не планировалось: " + l.Skip
	}
	if l.NotHeld {
		if l.Record == RecHWOnly {
			return "не состоялось (бот не работал) — ДЗ выдано"
		}
		return "не состоялось (бот не работал)"
	}
	if l.Cancelled() {
		switch l.Record {
		case RecHWOnly:
			return "отменено — ДЗ выдано"
		case RecSubmitted:
			return "отменено, но анкета заполнена"
		}
		return "отменено"
	}
	s, m := l.Mark(RoleStudent).Answer, l.Mark(RoleMentor).Answer
	switch {
	case l.Record == RecSubmitted:
		return "состоялось"
	case s == AnsYes && m == AnsYes:
		return "подтверждено"
	}
	return "не подтверждено"
}

// RenderAttendance — файл mentor/attendance.md, полностью строится из состояния.
func RenderAttendance(s *State) string {
	held, cancelled, skipped, byStudent, byMentor, fm := 0, 0, 0, 0, 0, 0
	var rows []string
	dates := s.SortedDates()
	for i := len(dates) - 1; i >= 0; i-- {
		l := s.Lessons[dates[i]]
		st, mn := l.Mark(RoleStudent), l.Mark(RoleMentor)
		switch {
		case l.Skip != "":
			skipped++
		case l.Cancelled() || l.NotHeld:
			cancelled++
		case l.Record == RecSubmitted:
			held++
		}
		if st.Answer == AnsNo {
			byStudent++
		}
		if mn.Answer == AnsNo {
			byMentor++
		}
		if st.ForceMajor || mn.ForceMajor {
			fm++
		}
		var reasons []string
		if st.Answer == AnsNo {
			reasons = append(reasons, "Денис: "+orDash(st.Reason))
		}
		if mn.Answer == AnsNo {
			reasons = append(reasons, "наставник: "+orDash(mn.Reason))
		}
		rec := "—"
		if l.Record == RecSubmitted || l.Record == RecHWOnly {
			rec = fmt.Sprintf("[файл](lessons/%s.md)", l.Date)
		}
		rows = append(rows, fmt.Sprintf("| %s | %s | %s | %s | %s | %s | %s |", l.Date, weekdayOf(l.Date), markCell(st),
			markCell(mn), Outcome(l), strings.ReplaceAll(orDash(strings.Join(reasons, "; ")), "|", "/"), rec))
	}
	var b strings.Builder
	b.WriteString("# Посещаемость занятий\n\n> Занятия — по понедельникам в 18:00 МСК. Отметки фиксируются окончательно в 18:30 того же дня. Файл ведёт бот: вручную не редактировать.\n\n")
	b.WriteString("## Итог\n\n| Проведено | Отменено | Не планировалось | Отказы Дениса | Отказы преподавателя | Форс-мажор после 16:00 |\n|---|---|---|---|---|---|\n")
	fmt.Fprintf(&b, "| %d | %d | %d | %d | %d | %d |\n\n", held, cancelled, skipped, byStudent, byMentor, fm)
	b.WriteString("## По датам\n\n| Дата | День | Денис | Преподаватель | Итог | Причина отказа | Запись |\n|---|---|---|---|---|---|---|\n")
	b.WriteString(strings.Join(rows, "\n"))
	b.WriteString("\n")
	return b.String()
}

func weekdayOf(d string) string {
	t, err := time.Parse("2006-01-02", d)
	if err != nil {
		return ""
	}
	return weekdays[t.Weekday()]
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return oneLine(s)
}

// previewOf — анкета целиком или только ДЗ (если занятия не было).
func previewOf(hwOnly bool, f *Form) string {
	if hwOnly {
		return "ДЗ: " + hwPreview(f)
	}
	return FormPreview(f)
}

func hwPreview(f *Form) string {
	if f.HW == nil {
		return "без ДЗ"
	}
	var parts []string
	for i, t := range f.HW.Tasks {
		parts = append(parts, fmt.Sprintf("Задание %d: %s\nКритерии: %s", i+1, strings.TrimSpace(t.Text), oneLine(t.Criteria)))
	}
	return fmt.Sprintf("срок %s\n%s", dmy(f.HW.Due), strings.Join(parts, "\n"))
}

// FormPreview — текст анкеты для предпросмотра в Telegram.
func FormPreview(f *Form) string {
	hw := hwPreview(f)
	return fmt.Sprintf("1. Тема: %s\n2. Что прошли:\n%s\n3. Сложности: %s\n4. План устранения: %s\n5. Оценка темы: %s\n6. ДЗ: %s",
		f.Topic, f.Done, f.Difficulties, f.Plan, f.Grade, hw)
}
