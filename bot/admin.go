package main

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// adminCommand — команды владельца бота (Дениса). Преподавателю они недоступны: handleText вызывает
// эту функцию только для роли ученика. Возвращает false, если команда не распознана.
func (b *Bot) adminCommand(ctx context.Context, cmd, arg string) bool {
	switch cmd {
	case "/status":
		b.send(ctx, RoleStudent, b.statusText(), nil)
	case "/copies":
		switch strings.ToLower(arg) {
		case "on":
			b.st.Copies = true
			b.send(ctx, RoleStudent, "Копии включены: ты получаешь копии сводки и отчётов о ДЗ, которые уходят преподавателю.", nil)
		case "off":
			b.st.Copies = false
			b.send(ctx, RoleStudent, "Копии выключены.", nil)
		default:
			b.send(ctx, RoleStudent, "Напиши /copies on или /copies off.", nil)
		}
	case "/mentor_remove":
		if b.st.MentorID != 0 {
			delete(b.st.Dialogs, b.st.MentorID)
		}
		b.st.MentorID, b.st.MentorName, b.st.MentorBlocked = 0, "", false
		b.st.AccessAsked = map[int64]bool{}
		b.send(ctx, RoleStudent, "Преподаватель отключён от бота. Новый преподаватель подключается командой /start.", nil)
	case "/skip", "/unskip":
		dateArg, reason, _ := strings.Cut(arg, " ")
		date, ok := b.mondayArg(dateArg)
		if !ok {
			b.send(ctx, RoleStudent, "Укажи будущий понедельник: "+cmd+" ДД.ММ"+map[string]string{"/skip": " причина", "/unskip": ""}[cmd], nil)
			return true
		}
		l := b.st.Lesson(date)
		if cmd == "/unskip" {
			l.Skip = ""
			b.send(ctx, RoleStudent, "Занятие "+dmy(date)+" снова по расписанию.", nil)
		} else {
			if strings.TrimSpace(reason) == "" {
				reason = "без причины"
			}
			l.Skip = oneLine(reason)
			b.send(ctx, RoleStudent, fmt.Sprintf("Занятие %s не планируется (%s). В этот день бот не спрашивает о посещении.", dmy(date), l.Skip), nil)
			b.send(ctx, RoleMentor, fmt.Sprintf("Денис отметил: занятия %s не будет (%s).", dmy(date), l.Skip), nil)
		}
		b.writeAttendance()
	case "/first_lesson":
		t, err := time.ParseInLocation("02.01.2006", arg, msk)
		if err != nil || t.Weekday() != time.Monday {
			b.send(ctx, RoleStudent, "Укажи понедельник: /first_lesson ДД.ММ.ГГГГ", nil)
			return true
		}
		b.st.FirstLesson = t.Format("2006-01-02")
		b.send(ctx, RoleStudent, "Первое занятие — "+arg+". До этой даты бот по понедельникам молчит.", nil)
	case "/journal_ok":
		b.st.JournalLocked = false
		b.writeAttendance()
		b.send(ctx, RoleStudent, "Журнал посещений снова ведётся ботом.", nil)
	default:
		return false
	}
	return true
}

// mondayArg — «ДД.ММ» или «ДД.ММ.ГГГГ» → ближайший такой понедельник, не раньше сегодняшнего дня.
func (b *Bot) mondayArg(s string) (string, bool) {
	today := b.clock().Format("2006-01-02")
	d, ok := parseDue(s, today)
	if !ok {
		return "", false
	}
	t, _ := time.Parse("2006-01-02", d)
	return d, t.Weekday() == time.Monday
}

// tokenTick — заранее предупредить Дениса, что токен GitHub скоро истечёт (за 14, 7, 3, 1 и 0 дней).
func (b *Bot) tokenTick(ctx context.Context, now time.Time) {
	if b.gh.Expires.IsZero() {
		return
	}
	days := int(b.gh.Expires.Sub(now).Hours() / 24)
	switch days {
	case 14, 7, 3, 1, 0:
		b.alert(ctx, fmt.Sprintf("token-%d", days), 20*time.Hour, fmt.Sprintf("⏳ Токен GitHub бота истекает %s (осталось дней: %d). "+
			"Выпусти новый fine-grained токен (Contents: Read and write, только этот репозиторий), замени GITHUB_TOKEN "+
			"в /etc/lessonbot/lessonbot.env и выполни: sudo systemctl restart lessonbot",
			b.gh.Expires.In(msk).Format("02.01.2006"), days))
	}
}
