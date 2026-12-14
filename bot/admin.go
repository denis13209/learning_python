package main

import (
	"context"
	"fmt"
	"log"
	"strconv"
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
		b.st.MentorID, b.st.MentorName, b.st.MentorBlocked, b.st.MentorStarted = 0, "", false, false
		b.send(ctx, RoleStudent, "Преподаватель отключён от бота: больше он ничего не получает, бот ему не отвечает. "+
			"Добавить нового — /mentor_add.", nil)
	case "/mentor_add":
		b.startMentorAdd(ctx, arg)
	case "/users":
		b.send(ctx, RoleStudent, b.usersText(), nil)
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

// ---------------------------------------------------------------- участники

// startMentorAdd — Денис добавляет преподавателя: контактом (скрепка → Контакт) или командой «/mentor_add ID Имя».
// Посторонним бот не отвечает вовсе, поэтому заранее добавленный — единственный, кто, кроме Дениса, может работать с ботом.
func (b *Bot) startMentorAdd(ctx context.Context, arg string) {
	if b.st.MentorID != 0 {
		b.send(ctx, RoleStudent, "Преподаватель уже добавлен: "+b.st.MentorName+". Чтобы заменить — сначала /mentor_remove.", nil)
		return
	}
	if arg != "" {
		idStr, name, _ := strings.Cut(arg, " ")
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil || id <= 0 || id == b.cfg.AdminID {
			b.send(ctx, RoleStudent, "Формат: /mentor_add ID Имя, например /mentor_add 123456789 Иван Петров. "+
				"Или просто /mentor_add и отправь контакт преподавателя.", nil)
			return
		}
		d := &Dialog{Kind: "mentor_add", Step: "name", Field: idStr}
		b.st.Dialogs[b.cfg.AdminID] = d
		if strings.TrimSpace(name) != "" {
			b.finishMentorAdd(ctx, b.cfg.AdminID, d, name)
			return
		}
		b.send(ctx, RoleStudent, "Как подписать преподавателя? Напиши имя одним сообщением, например «Иван Петров».", nil)
		return
	}
	b.st.Dialogs[b.cfg.AdminID] = &Dialog{Kind: "mentor_add", Step: "contact"}
	// Кнопка под полем ввода открывает стандартный выбор Telegram: твои чаты и контакты, поиск по имени.
	pick := map[string]any{
		"keyboard": [][]map[string]any{{{"text": "👤 Выбрать преподавателя", "request_users": map[string]any{
			"request_id": 1, "user_is_bot": false, "max_quantity": 1, "request_name": true, "request_username": true}}}},
		"resize_keyboard": true, "one_time_keyboard": true}
	if _, err := b.tg.SendReply(ctx, b.cfg.AdminID, "Добавление преподавателя. Нажми кнопку «👤 Выбрать преподавателя» внизу "+
		"и выбери его из своих чатов и контактов Telegram — как при пересылке сообщения.\n\n"+
		"Другие способы: отправить его контакт (скрепка 📎 → «Контакт») или /mentor_add ID Имя.", pick); err != nil {
		log.Printf("mentor pick: %v", err)
	}
}

func (b *Bot) mentorAddInput(ctx context.Context, uid int64, d *Dialog, m *tgMessage) {
	switch d.Step {
	case "contact":
		c := m.Contact
		if s := m.UsersShared; s != nil && len(s.Users) > 0 {
			u := s.Users[0]
			c = &tgContact{UserID: u.ID, FirstName: u.FirstName, LastName: u.LastName}
			name := strings.TrimSpace(u.FirstName + " " + u.LastName)
			if u.Username != "" {
				name += " @" + u.Username
			}
			if _, err := b.tg.SendReply(ctx, b.cfg.AdminID, "Выбран: "+strings.TrimSpace(name),
				map[string]any{"remove_keyboard": true}); err != nil {
				log.Printf("mentor pick: %v", err)
			}
		}
		if c == nil {
			b.send(ctx, RoleStudent, "Выбери преподавателя кнопкой «👤 Выбрать преподавателя» внизу или отправь его контакт.", nil)
			return
		}
		if c.UserID == 0 {
			b.send(ctx, RoleStudent, "У этого контакта не виден аккаунт Telegram. Попроси преподавателя узнать свой ID у @userinfobot "+
				"и отправь /mentor_add ID Имя.", nil)
			return
		}
		if c.UserID == b.cfg.AdminID {
			b.send(ctx, RoleStudent, "Это твой собственный контакт. Отправь контакт преподавателя.", nil)
			return
		}
		d.Step, d.Field = "name", strconv.FormatInt(c.UserID, 10)
		d.Note = strings.TrimSpace(c.FirstName + " " + c.LastName)
		var kb Keyboard
		if d.Note != "" {
			kb = Keyboard{{{"Как в контакте: " + truncate(d.Note, 40), "madd:ok"}}}
		}
		b.send(ctx, RoleStudent, "Как подписать преподавателя? Нажми кнопку или напиши имя одним сообщением.", kb)
	case "name":
		b.finishMentorAdd(ctx, uid, d, strings.TrimSpace(m.Text))
	}
}

func (b *Bot) finishMentorAdd(ctx context.Context, uid int64, d *Dialog, name string) {
	delete(b.st.Dialogs, uid)
	id, _ := strconv.ParseInt(d.Field, 10, 64)
	if id == 0 || b.st.MentorID != 0 || name == "" {
		return
	}
	b.st.MentorID, b.st.MentorName, b.st.MentorStarted, b.st.MentorBlocked = id, oneLine(name), false, false
	link := "ссылку на бота."
	if u := b.botUsername(ctx); u != "" {
		link = "ссылку на бота:\nhttps://t.me/" + u + "\n\nПусть"
	} else {
		link += " Пусть"
	}
	b.send(ctx, RoleStudent, fmt.Sprintf("✅ %s добавлен(а) с ролью «Преподаватель».\n\nОтправь преподавателю %s "+
		"откроет бота и нажмёт «Старт». Бот сразу пришлёт ему памятку и запрос на утверждение программы, а тебе — "+
		"что подключение завершено.\n\nКроме вас двоих, бот никому не отвечает.", b.st.MentorName, link), nil)
}

func (b *Bot) botUsername(ctx context.Context) string {
	if b.botName == "" {
		b.botName = b.tg.Username(ctx)
	}
	return b.botName
}

// usersText — перечень участников бота с ролями (/users).
func (b *Bot) usersText() string {
	out := []string{"Участники бота:", "• Денис — владелец бота, ученик (управление ботом)"}
	if b.st.MentorID == 0 {
		out = append(out, "• преподаватель не добавлен — /mentor_add")
	} else {
		state := "подключён"
		switch {
		case !b.st.MentorStarted:
			state = "добавлен, ещё не нажал «Старт»"
		case b.st.MentorBlocked:
			state = "заблокировал бота — сообщения не доходят"
		}
		out = append(out, fmt.Sprintf("• %s — Преподаватель (%s)", b.st.MentorName, state))
	}
	out = append(out, "", "Остальным бот не отвечает.")
	return strings.Join(out, "\n")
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
