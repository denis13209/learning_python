package main

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Правки анкеты и просмотр прошлых анкет.
//
// Дополнить — каждый день с 10:00 до 22:00 МСК, пока не началось следующее занятие (понедельник, 18:00),
// и не дольше 8 дней после отправки анкеты. Отозвать — в те же часы, в течение 24 часов после отправки.
// После срока запись окончательная: её не меняет ни преподаватель, ни Денис, кнопки исчезают.
const (
	editFrom     = 10 * 60
	editTo       = 22 * 60
	revokeWithin = 24 * time.Hour
	closeAfter   = 8 * 24 * time.Hour
	formsPage    = 8
)

// editDeadlines — до какого момента запись можно дополнить и отозвать.
func editDeadlines(l *Lesson) (addUntil, revokeUntil time.Time) {
	sub := l.Form.SubmittedAt.In(msk)
	next, _ := time.ParseInLocation("2006-01-02 15:04", l.Date+" 18:00", msk)
	next = next.AddDate(0, 0, 7)
	addUntil = sub.Add(closeAfter)
	if next.After(sub) && next.Before(addUntil) {
		addUntil = next
	}
	revokeUntil = sub.Add(revokeWithin)
	if revokeUntil.After(addUntil) {
		revokeUntil = addUntil
	}
	return
}

func inEditHours(now time.Time) bool { m := minutes(now); return m >= editFrom && m < editTo }

// editCheck — можно ли сейчас дополнить (revoke=false) или отозвать (revoke=true) запись; если нет — почему.
func (b *Bot) editCheck(l *Lesson, revoke bool) (bool, string) {
	now := b.clock()
	add, rev := editDeadlines(l)
	until, what := add, "Дополнить запись"
	if revoke {
		until, what = rev, "Отозвать запись"
	}
	if l.Closed || !now.Before(until) {
		return false, fmt.Sprintf("Срок правок истёк %s: запись о занятии %s окончательная и больше не меняется. Посмотреть — /forms.",
			stamp(until), dmy(l.Date))
	}
	if !inEditHours(now) {
		return false, fmt.Sprintf("%s можно с 10:00 до 22:00 МСК, до %s.", what, stamp(until))
	}
	return true, ""
}

// resultKeyboardFor — кнопки под записью: только те правки, срок которых не истёк.
func (b *Bot) resultKeyboardFor(l *Lesson) Keyboard {
	now := b.clock()
	add, rev := editDeadlines(l)
	var row []Button
	if !l.Closed && now.Before(add) {
		row = append(row, Button{"➕ Дополнить", "res:" + l.Date + ":add"})
	}
	if !l.Closed && now.Before(rev) {
		row = append(row, Button{"↩️ Отозвать", "res:" + l.Date + ":revoke"})
	}
	if row == nil {
		return nil
	}
	return Keyboard{row}
}

// editHint — строка о сроках правок под записью.
func (b *Bot) editHint(l *Lesson) string {
	add, rev := editDeadlines(l)
	now := b.clock()
	switch {
	case l.Closed || !now.Before(add):
		return "Запись окончательная: срок правок истёк " + stamp(add) + "."
	case now.Before(rev):
		return fmt.Sprintf("Дополнить — до %s, отозвать — до %s; в обоих случаях с 10:00 до 22:00 МСК.", stamp(add), stamp(rev))
	}
	return fmt.Sprintf("Дополнить — до %s, с 10:00 до 22:00 МСК. Отозвать уже нельзя.", stamp(add))
}

// closeRecords — срок правок истёк: запись окончательная, кнопки «Дополнить / Отозвать» убираются из всех сообщений.
func (b *Bot) closeRecords(ctx context.Context, now time.Time) {
	for _, l := range b.st.Lessons {
		if l.Closed || (l.Record != RecSubmitted && l.Record != RecHWOnly) || l.Form.SubmittedAt.IsZero() {
			continue
		}
		if add, _ := editDeadlines(l); now.Before(add) {
			continue
		}
		l.Closed = true
		if d := b.st.Dialogs[b.st.MentorID]; d != nil && d.Kind == "add" && d.Date == l.Date {
			delete(b.st.Dialogs, b.st.MentorID)
			b.send(ctx, RoleMentor, "Срок правок записи о занятии "+dmy(l.Date)+" истёк — начатое дополнение не сохранено. "+
				"Запись окончательная.", nil)
		}
		if chat := b.chatOf(RoleMentor); chat != 0 {
			for _, id := range l.ResultMsgIDs {
				if err := b.tg.EditMarkup(ctx, chat, id); err != nil {
					log.Printf("close record: %v", err)
				}
			}
		}
	}
}

// trackResult — запомнить сообщение с кнопками правок.
func (l *Lesson) trackResult(id int64) {
	if id > 0 {
		l.ResultMsgIDs = append(l.ResultMsgIDs, id)
	}
}

// ---------------------------------------------------------------- просмотр анкет

// records — занятия с записью по порядку дат: №1 — самая ранняя.
func (b *Bot) records() []*Lesson {
	var out []*Lesson
	for _, l := range b.st.Lessons {
		if l.Record == RecSubmitted || l.Record == RecHWOnly {
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

// recordNo — номер записи по порядку дат (1 — первая), 0 — записи нет.
func (b *Bot) recordNo(date string) int {
	for i, l := range b.records() {
		if l.Date == date {
			return i + 1
		}
	}
	return 0
}

func recordLabel(n int, l *Lesson) string {
	if l.Record == RecHWOnly {
		return fmt.Sprintf("%d. %s · ДЗ без занятия", n, dmy(l.Date))
	}
	return fmt.Sprintf("%d. %s · %s", n, dmy(l.Date), truncate(oneLine(l.Form.Topic), 30))
}

// showForms — список анкет (/forms), пронумерованный по датам: №1 — первое занятие. По 8 на странице;
// первой открывается страница с последними анкетами. offset — сколько последних анкет пропустить (листание назад).
func (b *Bot) showForms(ctx context.Context, role string, offset int, cb *tgCallback) {
	recs := b.records()
	if len(recs) == 0 {
		b.send(ctx, role, "Анкет пока нет: первая появится после первого занятия.", nil)
		return
	}
	if offset < 0 || offset >= len(recs) {
		offset = 0
	}
	end := len(recs) - offset
	start := end - formsPage
	if start < 0 {
		start = 0
	}
	var kb Keyboard
	for i := start; i < end; i++ {
		kb = append(kb, []Button{{"📄 " + recordLabel(i+1, recs[i]), "fv:" + recs[i].Date}})
	}
	var nav []Button
	if start > 0 {
		nav = append(nav, Button{"◀️ Раньше", "fl:" + strconv.Itoa(len(recs)-start)})
	}
	if offset > 0 {
		nav = append(nav, Button{"Позже ▶️", "fl:" + strconv.Itoa(max(offset-formsPage, 0))})
	}
	if nav != nil {
		kb = append(kb, nav)
	}
	text := fmt.Sprintf("Анкеты о занятиях: всего %d, пронумерованы по датам (№1 — первое занятие). Показаны №%d–№%d. "+
		"Нажмите, чтобы посмотреть.", len(recs), start+1, end)
	if cb != nil {
		b.edit(ctx, cb, text, kb)
		return
	}
	b.send(ctx, role, text, kb)
}

// showForm — анкета целиком, только для чтения; преподавателю — кнопки правок, если срок не истёк.
func (b *Bot) showForm(ctx context.Context, role, date string) {
	l := b.st.Lessons[date]
	if l == nil || (l.Record != RecSubmitted && l.Record != RecHWOnly) {
		b.send(ctx, role, "Анкеты за эту дату нет.", nil)
		return
	}
	n := b.recordNo(date)
	head := fmt.Sprintf("Анкета №%d о занятии %s", n, dmy(date))
	if l.Record == RecHWOnly {
		head = fmt.Sprintf("Запись №%d — ДЗ без занятия %s", n, dmy(date))
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s · отправлена %s\n\n%s", head, stamp(l.Form.SubmittedAt.In(msk)), previewOf(l.Record == RecHWOnly, &l.Form))
	if len(l.Form.Additions) > 0 {
		sb.WriteString("\n\nДополнения:")
		for _, a := range l.Form.Additions {
			fmt.Fprintf(&sb, "\n• %s, %s: %s", stamp(a.At.In(msk)), fieldTitles[a.Field], a.Text)
		}
	}
	fmt.Fprintf(&sb, "\n\n%s\nФайл: %s", b.editHint(l), b.fileURL("mentor/lessons/"+date+".md"))
	var kb Keyboard
	if role == RoleMentor {
		kb = b.resultKeyboardFor(l)
	}
	id := b.send(ctx, role, sb.String(), kb)
	if kb != nil {
		l.trackResult(id)
	}
}

// sendRecordButtons — после сводки: быстрый доступ к своей последней анкете и ко всем анкетам.
func (b *Bot) sendRecordButtons(ctx context.Context, today string) {
	var prev *Lesson
	n := 0
	for i, l := range b.records() {
		if l.Date < today {
			prev, n = l, i+1
		}
	}
	if prev == nil {
		return
	}
	b.send(ctx, RoleMentor, "Ваши записи о прошлых занятиях — чтобы вспомнить, что вы писали:",
		Keyboard{{{fmt.Sprintf("📄 Ваша анкета №%d от %s", n, dmy(prev.Date)), "fv:" + prev.Date}}, {{"📚 Все мои анкеты", "fl:0"}}})
}

// setCommands — меню команд у Дениса и преподавателя; у посторонних меню нет.
func (b *Bot) setCommands(ctx context.Context) {
	if err := b.tg.SetCommands(ctx, b.cfg.AdminID, [][2]string{{"status", "занятие, преподаватель, программа"},
		{"users", "участники бота и роли"}, {"forms", "анкеты преподавателя"}, {"help", "все команды"}}); err != nil {
		log.Printf("setMyCommands: %v", err)
	}
	if chat := b.chatOf(RoleMentor); chat != 0 {
		if err := b.tg.SetCommands(ctx, chat, [][2]string{{"forms", "мои анкеты о прошлых занятиях"},
			{"lesson", "заполнить анкету о последнем занятии"}, {"help", "памятка"}}); err != nil {
			log.Printf("setMyCommands: %v", err)
		}
	}
}
