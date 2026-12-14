package main

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Утверждение программы обучения. Преподаватель утверждает программу или предлагает правки кнопками;
// бот записывает итог в mentor/approval.md. После утверждения кнопки больше ничего не меняют.

const (
	ApprovedByMentor = "approved"
	ApprovedAuto     = "auto"
)

func (b *Bot) programURL() string { return b.fileURL("program/README.md") }

func (b *Bot) approvalLine() string {
	a := b.st.Approval
	switch a.Status {
	case ApprovedByMentor:
		return fmt.Sprintf("утверждена %s (%s)", a.At.In(msk).Format("02.01.2006"), a.By)
	case ApprovedAuto:
		return "утверждена " + a.At.In(msk).Format("02.01.2006") + " по истечении срока"
	}
	return "ждёт утверждения, срок — " + dmy(b.cfg.ApprovalDeadline) + fmt.Sprintf(" (предложено правок: %d)", len(a.Edits))
}

func approvalKeyboard() Keyboard {
	return Keyboard{{{"✅ Утверждаю программу", "appr:yes"}}, {{"✏️ Предложить правку", "appr:edit"}}}
}

func (b *Bot) askApproval(ctx context.Context) {
	b.send(ctx, RoleMentor, fmt.Sprintf("📋 Нужно ваше решение: утвердить программу обучения Дениса.\n\n"+
		"Срок — до %s включительно. До утверждения можно предложить правки: ИИ-преподаватель внесёт их в программу.\n"+
		"После утверждения программа не меняется до конца обучения: ни темы, ни порядок, ни планка.\n\n"+
		"Особенно посмотрите фазу 12 «Рыночные навыки» (Kafka, RabbitMQ, Redis, Testcontainers): глубину каждой темы "+
		"задаёт её «обязательный результат» — поправить её под опыт вашей команды можно только сейчас.\n\n"+
		"Программа: %s\nФаза 12: %s", dmy(b.cfg.ApprovalDeadline), b.programURL(), b.fileURL("program/phase-12.md")), approvalKeyboard())
}

func (b *Bot) approvalButton(ctx context.Context, uid int64, action string, cb *tgCallback) {
	if b.st.Approval.Status != "" {
		b.edit(ctx, cb, "Программа уже "+b.approvalLine()+". Изменить её нельзя.", nil)
		return
	}
	switch action {
	case "yes":
		text := "Подтвердите: после утверждения программа не меняется до конца обучения — ни темы, ни порядок, ни планка."
		if n := len(b.st.Approval.Edits); n > 0 {
			text += fmt.Sprintf("\n\nВаши правки (%d) утверждаются вместе с программой: ИИ-преподаватель внесёт ещё не внесённые "+
				"в ближайшем занятии — это будет последнее изменение.", n)
		}
		b.edit(ctx, cb, text, Keyboard{{{"Да, утверждаю", "appr:confirm"}}, {{"Назад", "appr:back"}}})
	case "back":
		b.edit(ctx, cb, "Программа ждёт утверждения до "+dmy(b.cfg.ApprovalDeadline)+".\n"+b.programURL(), approvalKeyboard())
	case "confirm":
		b.st.Approval = Approval{Status: ApprovedByMentor, At: b.clock(), By: orDash(b.st.MentorName), Edits: b.st.Approval.Edits}
		b.writeApproval()
		b.edit(ctx, cb, "✅ Программа утверждена "+b.clock().Format("02.01.2006")+". С этого момента она не меняется до конца обучения.", nil)
		b.send(ctx, RoleStudent, "✅ Преподаватель утвердил программу обучения "+b.clock().Format("02.01.2006")+
			". Файл: "+b.fileURL("mentor/approval.md"), nil)
	case "edit":
		b.st.Dialogs[uid] = &Dialog{Kind: "approval_edit"}
		b.edit(ctx, cb, "Напишите правку одним сообщением: какой пункт программы и что изменить. "+
			"Например: «T10 — добавить задачи на dict comprehension».", nil)
	}
}

func (b *Bot) applyApprovalEdit(ctx context.Context, uid int64, text string) {
	delete(b.st.Dialogs, uid)
	if b.st.Approval.Status != "" {
		b.send(ctx, RoleMentor, "Программа уже утверждена — правки не принимаются.", nil)
		return
	}
	if len(b.st.Approval.Edits) >= maxAdditions {
		b.send(ctx, RoleMentor, "Правок уже 50 — больше нельзя. Обсудите с Денисом на занятии.", nil)
		return
	}
	b.st.Approval.Edits = append(b.st.Approval.Edits, Addition{Field: "edit", Text: text, At: b.clock()})
	b.writeApproval()
	b.send(ctx, RoleMentor, "Правка записана и передана ИИ-преподавателю. Когда он внесёт её, утвердите программу — "+
		"или предложите ещё правку.", approvalKeyboard())
	b.send(ctx, RoleStudent, "✏️ Преподаватель предложил правку программы:\n"+text+
		"\n\nПередай её ИИ-преподавателю: он внесёт правку до утверждения.", nil)
}

// approvalDeadlinePassed — срок утверждения прошёл. Если занятие до срока не состоялось, срок продлевается
// до конца следующего состоявшегося занятия (анкета отправлена).
func (b *Bot) approvalDeadlinePassed(now time.Time) bool {
	dl := b.cfg.ApprovalDeadline
	if now.Format("2006-01-02") <= dl {
		return false
	}
	lastMissed := ""
	for _, d := range b.st.SortedDates() {
		if l := b.st.Lessons[d]; d <= dl && d >= b.firstLesson() && l.NotHappened() {
			lastMissed = d
		}
	}
	if lastMissed == "" {
		return true
	}
	for _, d := range b.st.SortedDates() {
		if l := b.st.Lessons[d]; d > lastMissed && l.Record == RecSubmitted && !l.Form.SubmittedAt.IsZero() &&
			now.After(l.Form.SubmittedAt) {
			return true
		}
	}
	return false
}

func (b *Bot) approvalTick(ctx context.Context, now time.Time) {
	if b.st.Approval.Status != "" || !b.approvalDeadlinePassed(now) {
		return
	}
	b.st.Approval = Approval{Status: ApprovedAuto, At: now, By: "по истечении срока", Edits: b.st.Approval.Edits}
	b.writeApproval()
	msg := "Срок утверждения программы истёк. Программа считается утверждённой в текущей версии и до конца обучения не меняется."
	b.send(ctx, RoleMentor, msg, nil)
	b.send(ctx, RoleStudent, msg+" Файл: "+b.fileURL("mentor/approval.md"), nil)
}

func (b *Bot) writeApproval() {
	b.st.Enqueue(&WriteOp{Path: "mentor/approval.md", Content: RenderApproval(&b.st.Approval, b.cfg.ApprovalDeadline),
		Message: "Бот: утверждение программы"})
}

// RenderApproval — mentor/approval.md.
func RenderApproval(a *Approval, deadline string) string {
	var sb strings.Builder
	sb.WriteString("# Утверждение программы обучения\n\n> Файл ведёт бот по действиям преподавателя. Вручную не редактировать.\n\n")
	switch a.Status {
	case ApprovedByMentor:
		fmt.Fprintf(&sb, "**Статус: ✅ утверждена** %s, преподаватель — %s.\n\n", stamp(a.At.In(msk)), a.By)
	case ApprovedAuto:
		fmt.Fprintf(&sb, "**Статус: ✅ утверждена по истечении срока** %s: действует текущая версия со всеми уже внесёнными правками.\n\n", stamp(a.At.In(msk)))
	default:
		fmt.Fprintf(&sb, "**Статус: ⏳ ждёт утверждения преподавателем** — срок до %s включительно.\n\n", dmy(deadline))
	}
	sb.WriteString("После утверждения программа не меняется до конца обучения: ни состав тем, ни порядок, ни содержание, ни планка.\n")
	sb.WriteString("\n## Предложенные правки\n\n")
	if len(a.Edits) == 0 {
		sb.WriteString("Нет.\n")
	}
	for _, e := range a.Edits {
		fmt.Fprintf(&sb, "- %s — %s\n", stamp(e.At.In(msk)), oneLine(e.Text))
	}
	return sb.String()
}
