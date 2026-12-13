package main

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Config — настройки из переменных окружения.
type Config struct {
	TelegramAPI string
	BotToken    string
	AdminID     int64 // Денис: ученик и администратор бота
	GitHubAPI   string
	GitHubToken string
	Repo        string
	Branch      string
	StatePath   string
}

// Расписание (МСК). Занятие — по понедельникам.
const (
	askFirst      = 10*60 + 0
	askRepeat     = 14*60 + 0
	changeLimit   = 16*60 + 0
	formAt        = 18*60 + 55
	formRemind    = 20*60 + 0
	nextDayNotice = 10*60 + 0
)

// Защита от «закликивания».
const (
	changeCooldown = 5 * time.Second  // между изменениями своей отметки
	notifyDelay    = time.Minute      // уведомление второму — об итоговом решении
	writeInterval  = 30 * time.Second // не чаще одной записи файла в репозиторий за интервал
	rateLimit      = 30               // действий пользователя в минуту, остальное игнорируется
	maxStrangers   = 20               // сколько запросов доступа помнить
)

var msk = mustLoc("Europe/Moscow")

func mustLoc(name string) *time.Location {
	l, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return l
}

// Bot — вся логика. Работает в одной горутине: без гонок данных.
type Bot struct {
	cfg  Config
	tg   *Telegram
	gh   *GitHub
	st   *State
	now  func() time.Time
	hits map[int64][]time.Time
}

func NewBot(cfg Config, st *State) *Bot {
	return &Bot{cfg: cfg, st: st, now: time.Now,
		tg: NewTelegram(cfg.TelegramAPI, cfg.BotToken),
		gh: NewGitHub(cfg.GitHubAPI, cfg.Repo, cfg.Branch, cfg.GitHubToken)}
}

func (b *Bot) clock() time.Time { return b.now().In(msk) }

func minutes(t time.Time) int { return t.Hour()*60 + t.Minute() }

func (b *Bot) roleOf(id int64) string {
	switch {
	case id == b.cfg.AdminID:
		return RoleStudent
	case id != 0 && id == b.st.MentorID:
		return RoleMentor
	}
	return ""
}

func (b *Bot) chatOf(role string) int64 {
	if role == RoleStudent {
		return b.cfg.AdminID
	}
	return b.st.MentorID
}

func other(role string) string {
	if role == RoleStudent {
		return RoleMentor
	}
	return RoleStudent
}

func who(role string) string {
	if role == RoleStudent {
		return "Денис"
	}
	return "Наставник"
}

func (b *Bot) fileURL(path string) string {
	return fmt.Sprintf("https://github.com/%s/blob/%s/%s", b.cfg.Repo, b.cfg.Branch, path)
}

func (b *Bot) send(ctx context.Context, role, text string, kb Keyboard) int64 {
	chat := b.chatOf(role)
	if chat == 0 {
		return 0
	}
	id, err := b.tg.Send(ctx, chat, fitMessage(text), kb)
	if err != nil {
		log.Printf("send to %s: %v", role, err)
	}
	return id
}

func (b *Bot) save() {
	if err := b.st.Save(); err != nil {
		log.Printf("save state: %v", err)
	}
}

// Run — главный цикл: длинный опрос Telegram и планировщик между опросами.
func (b *Bot) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		b.Tick(ctx)
		started := time.Now()
		ups, err := b.tg.Updates(ctx, b.st.UpdateOffset, 20)
		if err != nil {
			log.Printf("getUpdates: %v", err)
			select {
			case <-ctx.Done():
			case <-time.After(backoff):
			}
			if backoff < time.Minute {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
		if len(ups) == 0 && time.Since(started) < time.Second {
			// Защита от холостого цикла, если сервер отвечает мгновенно.
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
		for _, u := range ups {
			b.Handle(ctx, u)
			b.st.UpdateOffset = u.UpdateID + 1
			b.save()
		}
	}
}

// ---------------------------------------------------------------- планировщик

// Tick выполняет все действия, время которых наступило. Безопасно вызывать сколько угодно раз:
// каждое действие помечается в состоянии и не повторяется (в том числе после перезапуска).
func (b *Bot) Tick(ctx context.Context) {
	now := b.clock()
	min := minutes(now)
	today := now.Format("2006-01-02")
	if now.Weekday() == time.Monday && min >= askFirst {
		b.mondayActions(ctx, b.st.Lesson(today), now, min)
	}
	if l, ok := b.st.Lessons[today]; ok {
		b.notifyChanges(ctx, l, now)
	}
	// Вторник 10:00: анкета так и не заполнена — критическое напоминание наставнику.
	// Анкету заполняет только наставник: ученик и ИИ её не заменяют.
	if now.Weekday() == time.Tuesday && min >= nextDayNotice {
		yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
		if l, ok := b.st.Lessons[yesterday]; ok && l.FormAsked && l.Record == RecNone && !l.MissingNoted {
			l.MissingNoted = true
			b.send(ctx, RoleMentor, fmt.Sprintf("‼️ КРИТИЧНО: анкета о занятии %s не заполнена.\n"+
				"Без неё Денис не получил ДЗ, а ИИ-преподаватель — ваши сложности и план устранения. "+
				"Заполнить — около 3 минут.", dmy(yesterday)),
				Keyboard{{{"📝 Заполнить анкету", "form:" + yesterday + ":start"}}})
			b.send(ctx, RoleStudent, fmt.Sprintf("‼️ Наставник не заполнил анкету о занятии %s, хотя получил напоминания в 18:55 "+
				"и 20:00. Сейчас ему отправлено критическое напоминание. Свяжись с ним и уточни, в чём дело.", dmy(yesterday)), nil)
		}
	}
	b.pollHomework(ctx, now)
	b.sendHWReports(ctx, now)
	b.flush(ctx)
	b.save()
}

func (b *Bot) mondayActions(ctx context.Context, l *Lesson, now time.Time, min int) {
	for _, role := range []string{RoleStudent, RoleMentor} {
		m := l.Mark(role)
		if m.Answer != AnsNone || b.chatOf(role) == 0 || min >= changeLimit {
			continue
		}
		if m.Asks == 0 || (m.Asks == 1 && min >= askRepeat && minutes(m.LastAsk.In(msk)) < askRepeat) {
			b.ask(ctx, l, role, now)
		}
	}
	if min >= changeLimit && !l.DeadlineDone {
		l.DeadlineDone = true
		for _, role := range []string{RoleStudent, RoleMentor} {
			m := l.Mark(role)
			if m.Answer == AnsNone {
				text := fmt.Sprintf("%s не ответил(а) о занятии сегодня до 16:00.", who(role))
				if role == RoleMentor && b.st.MentorID == 0 {
					text = "Наставник ещё не подключён к боту — отметки о его посещении нет."
				}
				b.send(ctx, other(role), text, nil)
			}
		}
		b.writeAttendance()
	}
	if min >= formAt && !l.FormAsked && !l.Cancelled() && b.st.MentorID != 0 && l.Record != RecSubmitted {
		l.FormAsked = true
		b.send(ctx, RoleMentor, fmt.Sprintf("Занятие %s закончилось? Заполните анкету: 6 коротких шагов, около 3 минут. "+
			"Ответы сразу попадут в репозиторий, Денису и ИИ-преподавателю.", dmy(l.Date)),
			Keyboard{{{"📝 Заполнить анкету", "form:" + l.Date + ":start"}}})
	}
	if min >= formRemind && l.FormAsked && !l.FormReminded && l.Record != RecSubmitted && !l.Cancelled() {
		l.FormReminded = true
		b.send(ctx, RoleMentor, "Напоминание: анкета о сегодняшнем занятии ещё не заполнена.",
			Keyboard{{{"📝 Заполнить анкету", "form:" + l.Date + ":start"}}})
	}
}

func attendanceKeyboard(date string, m *Mark, min int) Keyboard {
	switch {
	case m.Answer == AnsNone:
		return Keyboard{{{"✅ Буду", "att:" + date + ":yes"}, {"❌ Не буду", "att:" + date + ":no"}}}
	case min < changeLimit && m.Answer == AnsYes:
		return Keyboard{{{"❌ Не смогу", "att:" + date + ":no"}}}
	case min < changeLimit && m.Answer == AnsNo:
		return Keyboard{{{"✅ Всё-таки буду", "att:" + date + ":yes"}}}
	case m.Answer == AnsYes:
		return Keyboard{{{"⚠️ Форс-мажор: не смогу", "att:" + date + ":no"}}}
	}
	return nil
}

func (b *Bot) ask(ctx context.Context, l *Lesson, role string, now time.Time) {
	m := l.Mark(role)
	text := fmt.Sprintf("Занятие сегодня, пн %s, в 18:00 МСК. Будете?", now.Format("02.01"))
	if m.Asks > 0 {
		text = "Повторно: " + text + " Ответить и изменить ответ можно до 16:00."
	}
	if role == RoleStudent && b.st.MentorID == 0 {
		text += "\n(Наставник ещё не подключён к боту.)"
	}
	m.MsgID = b.send(ctx, role, text, attendanceKeyboard(l.Date, m, minutes(now)))
	m.Asks++
	m.LastAsk = now
}

// ---------------------------------------------------------------- обработка сообщений

func (b *Bot) Handle(ctx context.Context, u Update) {
	switch {
	case u.Callback != nil:
		cb := u.Callback
		role := b.roleOf(cb.From.ID)
		if role == "" {
			b.handleAccessCallback(ctx, cb)
			return
		}
		if !b.allow(cb.From.ID) {
			b.answer(ctx, cb, "Слишком много нажатий. Подождите минуту.")
			return
		}
		_ = b.tg.Answer(ctx, cb.ID, "")
		b.handleCallback(ctx, role, cb)
	case u.Message != nil && u.Message.From != nil:
		m := u.Message
		role := b.roleOf(m.From.ID)
		if role == "" {
			b.handleStranger(ctx, m)
			return
		}
		if !b.allow(m.From.ID) {
			return
		}
		b.handleText(ctx, role, m)
	}
	b.save()
}

// allow — не больше rateLimit действий пользователя в минуту (счётчик в памяти).
func (b *Bot) allow(id int64) bool {
	now := b.clock()
	if b.hits == nil {
		b.hits = map[int64][]time.Time{}
	}
	var recent []time.Time
	for _, t := range b.hits[id] {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	if len(recent) >= rateLimit {
		b.hits[id] = recent
		return false
	}
	b.hits[id] = append(recent, now)
	return true
}

func (b *Bot) handleStranger(ctx context.Context, m *tgMessage) {
	if b.st.MentorID != 0 || b.st.AccessAsked[m.From.ID] || len(b.st.AccessAsked) >= maxStrangers ||
		!strings.HasPrefix(m.Text, "/start") {
		return // посторонние игнорируются молча
	}
	b.st.AccessAsked[m.From.ID] = true
	name := strings.TrimSpace(m.From.FirstName + " @" + m.From.Username)
	id := strconv.FormatInt(m.From.ID, 10)
	b.send(ctx, RoleStudent, fmt.Sprintf("Запрос доступа к боту: %s (id %s). Какую роль дать?", name, id),
		Keyboard{
			{{"👨‍🏫 Преподаватель", "acc:" + id + ":mentor"}},
			// {{"👀 Наблюдатель", "acc:" + id + ":observer"}}, // заготовка роли «наблюдатель», пока выключена
			{{"Отклонить", "acc:" + id + ":no"}},
		})
	if _, err := b.tg.Send(ctx, m.Chat.ID, "Запрос отправлен владельцу бота. Дождитесь подтверждения.", nil); err != nil {
		log.Printf("stranger reply: %v", err)
	}
}

func (b *Bot) handleAccessCallback(ctx context.Context, cb *tgCallback) {
	_ = b.tg.Answer(ctx, cb.ID, "Нет доступа")
}

var reDue = regexp.MustCompile(`^(\d{1,2})\.(\d{1,2})(?:\.(\d{4}))?$`)

func (b *Bot) handleText(ctx context.Context, role string, m *tgMessage) {
	text := strings.TrimSpace(m.Text)
	if role == RoleStudent && b.st.StudentChat == 0 {
		b.st.StudentChat = m.Chat.ID
	}
	switch {
	case strings.HasPrefix(text, "/start"), strings.HasPrefix(text, "/help"):
		b.send(ctx, role, helpText(role), nil)
		return
	case strings.HasPrefix(text, "/status") && role == RoleStudent:
		b.send(ctx, role, b.statusText(), nil)
		return
	case strings.HasPrefix(text, "/copies") && role == RoleStudent:
		b.st.Copies = strings.Contains(text, "on")
		state := "выключены"
		if b.st.Copies {
			state = "включены: ты получаешь копии сводки и отчётов о ДЗ, которые уходят преподавателю"
		}
		b.send(ctx, role, "Копии "+state+".", nil)
		return
	case strings.HasPrefix(text, "/lesson") && role == RoleMentor:
		b.startForm(ctx, b.lastMonday())
		return
	case strings.HasPrefix(text, "/mentor_remove") && role == RoleStudent:
		b.st.MentorID, b.st.MentorName = 0, ""
		b.st.AccessAsked = map[int64]bool{}
		b.send(ctx, RoleStudent, "Наставник отключён от бота. Новый наставник подключается командой /start.", nil)
		return
	}
	d := b.st.Dialogs[m.From.ID]
	if d == nil {
		if strings.HasPrefix(text, "/") && role != RoleStudent {
			b.send(ctx, role, "Управление ботом доступно только владельцу. Ваши команды: /lesson, /help", nil)
			return
		}
		b.send(ctx, role, "Не понял сообщение. Команды: /help", nil)
		return
	}
	switch d.Kind {
	case "reason":
		b.setReason(ctx, role, d.Date, text)
		delete(b.st.Dialogs, m.From.ID)
	case "form", "hwonly":
		b.formText(ctx, m.From.ID, d, text)
	case "add":
		b.applyAddition(ctx, m.From.ID, d, text)
	case "review":
		b.applyReview(ctx, m.From.ID, d, text)
	case "name":
		delete(b.st.Dialogs, m.From.ID)
		id, _ := strconv.ParseInt(d.Step, 10, 64)
		if role != RoleStudent || id == 0 || b.st.MentorID != 0 {
			return
		}
		b.st.MentorID, b.st.MentorName = id, oneLine(text)
		b.send(ctx, RoleStudent, fmt.Sprintf("Готово: %s — преподаватель. Все уведомления по расписанию приходят вам обоим автоматически.",
			b.st.MentorName), nil)
		b.send(ctx, RoleMentor, "Доступ подтверждён: вы добавлены как преподаватель.\n\n"+helpText(RoleMentor), nil)
	}
}

func helpText(role string) string {
	if role == RoleMentor {
		return "Бот занятий Дениса.\n\n• По понедельникам в 10:00 — вопрос «Будете на занятии?». Изменить ответ можно до 16:00, " +
			"после 16:00 — только «Форс-мажор» с причиной.\n• Сразу после вашего «Буду» — сводка ИИ-преподавателя: что Денис делал за неделю и с чего начать.\n" +
			"• В 18:55 — анкета о занятии (около 3 минут); если не заполнена — напоминание в 20:00 и критическое во вторник в 10:00. " +
			"После отправки можно дополнить или отозвать.\n\n" +
			"• С 10:00 до 20:00 — отчёт, когда Денис решил ДЗ и ИИ-преподаватель принял все задания; решение — по кнопке, замечание — там же.\n\n" +
			"Команда: /lesson — заполнить анкету вручную."
	}
	return "Бот занятий. Ты — владелец: управление только у тебя.\n\n• По понедельникам в 10:00 — вопрос «Будешь на занятии?», " +
		"повтор в 14:00, если нет ответа. Изменить ответ — до 16:00, после — только «Форс-мажор» с причиной.\n" +
		"• Уведомления об отказах, о записи занятия и о незаполненной анкете.\n\n" +
		"Команды: /status — статус занятия; /copies on | off — копии сводки и отчётов о ДЗ, которые получает преподаватель; " +
		"/mentor_remove — отключить преподавателя."
}

func (b *Bot) lastMonday() string {
	now := b.clock()
	for now.Weekday() != time.Monday {
		now = now.AddDate(0, 0, -1)
	}
	return now.Format("2006-01-02")
}

func (b *Bot) statusText() string {
	l, ok := b.st.Lessons[b.lastMonday()]
	if !ok {
		return "Ближайшее занятие — в понедельник в 18:00 МСК. Вопрос о посещении придёт в 10:00."
	}
	return fmt.Sprintf("Занятие %s\nДенис: %s\nНаставник: %s\nИтог: %s", dmy(l.Date), markCell(l.Mark(RoleStudent)),
		markCell(l.Mark(RoleMentor)), Outcome(l))
}

// ---------------------------------------------------------------- кнопки

func (b *Bot) handleCallback(ctx context.Context, role string, cb *tgCallback) {
	parts := strings.Split(cb.Data, ":")
	uid := cb.From.ID
	switch parts[0] {
	case "acc":
		if role != RoleStudent || len(parts) != 3 {
			return
		}
		if id, _ := strconv.ParseInt(parts[1], 10, 64); id != 0 && parts[2] == "mentor" && b.st.MentorID == 0 {
			b.st.Dialogs[uid] = &Dialog{Kind: "name", Step: parts[1], Field: RoleMentor}
			b.edit(ctx, cb, "Роль: преподаватель. Как подписать участника? Напишите имя одним сообщением, например «Иван Петров».", nil)
		} else {
			b.edit(ctx, cb, "Запрос отклонён.", nil)
		}
	case "att":
		if len(parts) == 3 {
			b.attendance(ctx, role, uid, parts[1], parts[2], cb)
		}
	case "hw":
		if role == RoleMentor && len(parts) == 3 {
			if parts[2] == "fill" {
				b.st.Dialogs[uid] = &Dialog{Kind: "hwonly", Date: parts[1], Step: "hw_task", Draft: &Form{}}
				b.edit(ctx, cb, "ДЗ без занятия.", nil)
				b.prompt(ctx, uid, b.st.Dialogs[uid])
			} else {
				b.edit(ctx, cb, "Хорошо, без ДЗ.", nil)
			}
		}
	case "form":
		if role == RoleMentor && len(parts) == 3 {
			b.startForm(ctx, parts[1])
		}
	case "f":
		if d := b.st.Dialogs[uid]; d != nil && (d.Kind == "form" || d.Kind == "hwonly") && len(parts) >= 2 {
			b.formButton(ctx, uid, d, parts[1:], cb)
		}
	case "hwr":
		if len(parts) != 3 {
			return
		}
		switch parts[2] {
		case "show":
			b.showSolution(ctx, role, parts[1])
		case "review":
			if role == RoleMentor {
				b.st.Dialogs[uid] = &Dialog{Kind: "review", Date: parts[1]}
				b.send(ctx, role, "Напишите замечание к решению ДЗ от "+dmy(parts[1])+
					" одним сообщением: что не так и что проработать. Оно попадёт ИИ-преподавателю и Денису.", nil)
			}
		}
	case "res":
		if role == RoleMentor && len(parts) == 3 {
			b.resultAction(ctx, uid, parts[1], parts[2], cb)
		}
	}
}

func (b *Bot) edit(ctx context.Context, cb *tgCallback, text string, kb Keyboard) {
	if cb == nil || cb.Message == nil {
		return
	}
	if err := b.tg.Edit(ctx, cb.Message.Chat.ID, cb.Message.MessageID, text, kb); err != nil {
		log.Printf("edit: %v", err)
	}
}

// ---------------------------------------------------------------- посещаемость

func (b *Bot) attendance(ctx context.Context, role string, uid int64, date, ans string, cb *tgCallback) {
	now := b.clock()
	l, ok := b.st.Lessons[date]
	if !ok || now.Format("2006-01-02") != date {
		b.edit(ctx, cb, "Этот вопрос устарел.", nil)
		return
	}
	m := l.Mark(role)
	min := minutes(now)
	late := min >= changeLimit
	if late && m.Answer != AnsNone && !(m.Answer == AnsYes && ans == AnsNo) {
		b.edit(ctx, cb, "После 16:00 ответ можно изменить только на «не смогу» (форс-мажор).", nil)
		return
	}
	if m.Answer == ans {
		return
	}
	if !m.At.IsZero() && now.Sub(m.At) < changeCooldown {
		b.answer(ctx, cb, "Слишком часто. Подождите несколько секунд.")
		return
	}
	wasYes := m.Answer == AnsYes
	m.Answer, m.At = ans, now
	m.ForceMajor = late && wasYes && ans == AnsNo
	// Второму участнику сообщаем не сразу, а через notifyDelay — уже итоговое решение:
	// случайное или многократное переключение не превращается в поток сообщений.
	m.NotifyAt = now.Add(notifyDelay)
	if ans == AnsYes {
		m.Reason = ""
		b.edit(ctx, cb, fmt.Sprintf("Отмечено: буду (%s). До 16:00 можно изменить.", hm(now)), attendanceKeyboard(date, m, min))
		if role == RoleMentor {
			b.sendBrief(ctx, l) // сводка — сразу после «Буду» наставника
		}
	} else {
		label := "не буду"
		if m.ForceMajor {
			label = "форс-мажор, не смогу"
		}
		b.edit(ctx, cb, fmt.Sprintf("Отмечено: %s (%s).", label, hm(now)), attendanceKeyboard(date, m, min))
		if m.Reason == "" {
			b.st.Dialogs[uid] = &Dialog{Kind: "reason", Date: date}
			b.send(ctx, role, "Напишите причину одним сообщением — она сохранится в журнал посещений.", nil)
		}
	}
	b.writeAttendance()
}

// notifyChanges — отложенные уведомления второму участнику об итоговом решении.
func (b *Bot) notifyChanges(ctx context.Context, l *Lesson, now time.Time) {
	for _, role := range []string{RoleStudent, RoleMentor} {
		m := l.Mark(role)
		if m.NotifyAt.IsZero() || now.Before(m.NotifyAt) {
			continue
		}
		m.NotifyAt = time.Time{}
		switch {
		case m.Answer == AnsNo && m.NotifiedAnswer != AnsNo:
			text := fmt.Sprintf("%s не сможет на занятии %s.", who(role), dmy(l.Date))
			if m.ForceMajor {
				text = fmt.Sprintf("%s: форс-мажор, не сможет на занятии %s.", who(role), dmy(l.Date))
			}
			if m.Reason != "" {
				text += " Причина: " + m.Reason
			} else {
				text += " Причину пришлю, как только её напишут."
			}
			m.NotifiedAnswer = AnsNo
			b.send(ctx, other(role), text, nil)
			b.offerHW(ctx, l)
		case m.Answer == AnsYes && m.NotifiedAnswer == AnsNo:
			m.NotifiedAnswer = AnsYes
			b.send(ctx, other(role), fmt.Sprintf("%s всё-таки будет на занятии %s.", who(role), dmy(l.Date)), nil)
		}
	}
}

func (b *Bot) answer(ctx context.Context, cb *tgCallback, text string) {
	if cb != nil {
		_ = b.tg.Answer(ctx, cb.ID, text)
	}
}

func (b *Bot) setReason(ctx context.Context, role, date, reason string) {
	l := b.st.Lessons[date]
	if l == nil {
		return
	}
	m := l.Mark(role)
	if m.Answer != AnsNo {
		return
	}
	m.Reason = reason
	b.writeAttendance()
	b.send(ctx, role, "Причина сохранена.", nil)
	if m.NotifiedAnswer == AnsNo { // об отказе уже сообщили — досылаем причину
		b.send(ctx, other(role), fmt.Sprintf("%s: причина отказа от занятия %s — %s", who(role), dmy(date), reason), nil)
	}
}

// offerHW — занятие отменено: один раз предложить наставнику выдать ДЗ без занятия.
func (b *Bot) offerHW(ctx context.Context, l *Lesson) {
	if l.HWOffered || b.st.MentorID == 0 || l.Record == RecSubmitted || l.Record == RecHWOnly {
		return
	}
	l.HWOffered = true
	b.send(ctx, RoleMentor, fmt.Sprintf("Занятие %s не состоится. Выдать Денису ДЗ без занятия? Около 2 минут.", dmy(l.Date)),
		Keyboard{{{"📝 Выдать ДЗ", "hw:" + l.Date + ":fill"}, {"Без ДЗ", "hw:" + l.Date + ":skip"}}})
}

// ---------------------------------------------------------------- анкета

// presets — готовые ответы кнопками (в callback_data только короткий ключ: лимит Telegram 64 байта).
var presets = map[string]string{
	"nodiff": "Сложностей не было",
	"ai":     "Отработать с ИИ-преподавателем до следующего занятия",
	"asis":   "Выполнено всё, что указано в задании",
	"g1":     "Освоено",
	"g2":     "Частично",
	"g3":     "Не освоено",
}

var formSteps = []string{"topic", "done", "difficulties", "plan", "grade", "hw_task", "hw_criteria", "hw_more", "hw_due", "preview"}

func nextStep(cur string) string {
	for i, s := range formSteps {
		if s == cur && i+1 < len(formSteps) {
			return formSteps[i+1]
		}
	}
	return "preview"
}

func (b *Bot) startForm(ctx context.Context, date string) {
	l := b.st.Lesson(date)
	draft := &Form{}
	if l.Form.HW != nil { // ДЗ, выданное без занятия, подставляется в анкету
		hw := HW{Tasks: append([]HWTask(nil), l.Form.HW.Tasks...), Due: l.Form.HW.Due}
		draft.HW, draft.HWSet = &hw, true
	}
	if l.Record == RecSubmitted {
		b.send(ctx, RoleMentor, "Анкета за "+dmy(date)+" уже отправлена. Используйте «Дополнить» под ней.", nil)
		return
	}
	d := &Dialog{Kind: "form", Date: date, Step: "topic", Draft: draft}
	b.st.Dialogs[b.st.MentorID] = d
	b.prompt(ctx, b.st.MentorID, d)
}

func (b *Bot) dueDefault(date string) string {
	t, _ := time.Parse("2006-01-02", date)
	return t.AddDate(0, 0, 7).Format("2006-01-02")
}

// prompt — вопрос текущего шага с подсказкой: что и как заполнять.
func (b *Bot) prompt(ctx context.Context, uid int64, d *Dialog) {
	role := b.roleOf(uid)
	n := map[string]string{"topic": "1/6", "done": "2/6", "difficulties": "3/6", "plan": "4/6", "grade": "5/6",
		"hw_task": "6/6", "hw_criteria": "6/6", "hw_more": "6/6", "hw_due": "6/6"}[d.Step]
	if d.Kind == "hwonly" {
		n = "ДЗ без занятия."
	}
	taskNo := 1
	if d.Draft.HW != nil {
		taskNo = len(d.Draft.HW.Tasks)
		if d.Step == "hw_task" {
			taskNo++
		}
	}
	switch d.Step {
	case "topic":
		if d.Choices == nil {
			d.Choices = b.topicChoices(ctx)
		}
		var kb Keyboard
		for i, t := range d.Choices {
			kb = append(kb, []Button{{t, "f:t:" + strconv.Itoa(i)}})
		}
		kb = append(kb, []Button{{"Другое — напишу сам", "f:t:other"}})
		b.send(ctx, role, n+" Тема занятия.\nВыберите пункт программы или напишите свою тему.", kb)
	case "done":
		b.send(ctx, role, n+" Что прошли на занятии?\nНапишите 2–5 пунктов, каждый с новой строки.\nПример:\nразобрали копирование списков\nрешили 3 задачи на срезы", nil)
	case "difficulties":
		b.send(ctx, role, n+" Сложности у Дениса.\nЧто давалось тяжело, где ошибался, что не понял. Каждая сложность — с новой строки.",
			Keyboard{{{"Сложностей не было", "f:p:nodiff"}}})
	case "plan":
		b.send(ctx, role, n+" План устранения сложностей.\nЧто сделать до следующего занятия. ИИ-преподаватель отработает это с Денисом.",
			Keyboard{{{"Отработать с ИИ-преподавателем", "f:p:ai"}}})
	case "grade":
		b.send(ctx, role, n+" Ваша оценка: насколько Денис освоил тему занятия?",
			Keyboard{{{"Освоено", "f:p:g1"}, {"Частично", "f:p:g2"}, {"Не освоено", "f:p:g3"}}})
	case "hw_task":
		var kb Keyboard
		if d.Kind != "hwonly" && taskNo == 1 {
			kb = Keyboard{{{"Без ДЗ", "f:nohw"}}}
		}
		hint := ""
		if taskNo == 1 {
			hint = "\nЕсли заданий несколько — вводите по одному, после каждого бот спросит, есть ли ещё. Весь объём ДЗ — на 2–4 часа за неделю."
		}
		b.send(ctx, role, fmt.Sprintf("%s ДЗ, задание %d: текст задания.%s", n, taskNo, hint), kb)
	case "hw_criteria":
		b.send(ctx, role, fmt.Sprintf("%s ДЗ, задание %d: критерии приёмки.\nКак понять, что задание выполнено. Каждый критерий — с новой строки.", n, taskNo),
			Keyboard{{{"Как в задании", "f:p:asis"}}})
	case "hw_more":
		b.send(ctx, role, fmt.Sprintf("%s В ДЗ заданий: %d. Добавить ещё одно?", n, taskNo),
			Keyboard{{{"➕ Ещё задание", "f:more"}, {"Готово", "f:nomore"}}})
	case "hw_due":
		def := b.dueDefault(d.Date)
		b.send(ctx, role, n+" ДЗ: срок. Выберите или напишите дату в формате ДД.ММ.",
			Keyboard{{{"К следующему занятию (" + dmy(def) + ")", "f:v:" + def}}})
	case "preview":
		kb := Keyboard{{{"✅ Отправить", "f:send"}}, {{"✏️ Исправить поле", "f:fixmenu"}}, {{"Отменить", "f:cancel"}}}
		head := "Проверьте анкету:\n\n"
		if d.Kind == "hwonly" {
			kb = Keyboard{{{"✅ Отправить", "f:send"}}, {{"Отменить", "f:cancel"}}}
			head = "Проверьте ДЗ без занятия:\n\n"
		}
		b.send(ctx, role, fitMessage(head+FormPreview(d.Draft)), kb)
	}
}

func (b *Bot) setField(d *Dialog, val string) {
	f := d.Draft
	switch d.Step {
	case "topic":
		f.Topic = val
	case "done":
		f.Done = val
	case "difficulties":
		f.Difficulties = val
	case "plan":
		f.Plan = val
	case "grade":
		f.Grade = val
	case "hw_task":
		if f.HW == nil {
			f.HW = &HW{Due: b.dueDefault(d.Date)}
		}
		f.HW.Tasks = append(f.HW.Tasks, HWTask{Text: val})
		f.HWSet = true
	case "hw_criteria":
		if f.HW != nil && len(f.HW.Tasks) > 0 {
			f.HW.Tasks[len(f.HW.Tasks)-1].Criteria = val
		}
	case "hw_due":
		if f.HW != nil {
			f.HW.Due = val
		}
	}
}

// advance переводит диалог к следующему шагу (или в предпросмотр при правке одного поля).
func (b *Bot) advance(ctx context.Context, uid int64, d *Dialog) {
	next := nextStep(d.Step)
	if d.Fix && !strings.HasPrefix(d.Step, "hw_") {
		next = "preview" // правка одного поля — сразу назад к предпросмотру; ДЗ вводится заново целиком
	}
	if next == "preview" {
		d.Fix = false
	}
	d.Step = next
	b.prompt(ctx, uid, d)
}

func (b *Bot) formText(ctx context.Context, uid int64, d *Dialog, text string) {
	switch d.Step {
	case "grade", "preview", "hw_more":
		b.send(ctx, b.roleOf(uid), "Выберите вариант кнопкой.", nil)
		return
	case "hw_due":
		t, ok := parseDue(text, d.Date)
		if !ok {
			b.send(ctx, b.roleOf(uid), "Не понял дату. Напишите в формате ДД.ММ, например 07.02.", nil)
			return
		}
		text = t
	case "topic":
		if text == "" {
			return
		}
	}
	b.setField(d, text)
	b.advance(ctx, uid, d)
}

func parseDue(s, lessonDate string) (string, bool) {
	m := reDue.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", false
	}
	base, _ := time.Parse("2006-01-02", lessonDate)
	day, _ := strconv.Atoi(m[1])
	mon, _ := strconv.Atoi(m[2])
	year := base.Year()
	if m[3] != "" {
		year, _ = strconv.Atoi(m[3])
	}
	t := time.Date(year, time.Month(mon), day, 0, 0, 0, 0, time.UTC)
	if t.Day() != day || int(t.Month()) != mon {
		return "", false
	}
	if m[3] == "" && t.Before(base) {
		t = t.AddDate(1, 0, 0)
	}
	if t.Before(base) {
		return "", false
	}
	return t.Format("2006-01-02"), true
}

func (b *Bot) formButton(ctx context.Context, uid int64, d *Dialog, p []string, cb *tgCallback) {
	switch p[0] {
	case "t":
		if d.Step != "topic" || len(p) < 2 {
			return
		}
		if p[1] == "other" {
			b.edit(ctx, cb, "1/6 Тема занятия: напишите тему одним сообщением.", nil)
			return
		}
		i, _ := strconv.Atoi(p[1])
		ch := d.Choices
		if i < 0 || i >= len(ch) {
			return
		}
		b.edit(ctx, cb, "Тема: "+ch[i], nil)
		b.setField(d, ch[i])
		b.advance(ctx, uid, d)
	case "p", "v":
		val := strings.Join(p[1:], ":")
		if p[0] == "p" {
			v, ok := presets[val]
			if !ok {
				return
			}
			val = v
		}
		b.edit(ctx, cb, "Ответ: "+val, nil)
		b.setField(d, val)
		b.advance(ctx, uid, d)
	case "more", "nomore":
		if d.Step != "hw_more" {
			return
		}
		if p[0] == "more" {
			b.edit(ctx, cb, "Добавляем задание.", nil)
			d.Step = "hw_task"
		} else {
			b.edit(ctx, cb, fmt.Sprintf("Заданий в ДЗ: %d.", len(d.Draft.HW.Tasks)), nil)
			d.Step = "hw_due"
		}
		b.prompt(ctx, uid, d)
	case "nohw":
		if d.Step != "hw_task" {
			return
		}
		d.Draft.HW, d.Draft.HWSet = nil, true
		b.edit(ctx, cb, "ДЗ: без ДЗ", nil)
		d.Step, d.Fix = "preview", false
		b.prompt(ctx, uid, d)
	case "fixmenu":
		b.edit(ctx, cb, cb.Message.Text, Keyboard{
			{{"1 Тема", "f:fix:topic"}, {"2 Что прошли", "f:fix:done"}},
			{{"3 Сложности", "f:fix:difficulties"}, {"4 План", "f:fix:plan"}},
			{{"5 Оценка", "f:fix:grade"}, {"6 ДЗ", "f:fix:hw_task"}}})
	case "fix":
		if len(p) < 2 {
			return
		}
		d.Step, d.Fix = p[1], true
		if p[1] == "hw_task" {
			d.Draft.HW = nil // ДЗ вводится заново со всеми заданиями
			b.edit(ctx, cb, "Исправляем ДЗ: введите задания заново.", nil)
		} else {
			b.edit(ctx, cb, "Исправляем поле.", nil)
		}
		b.prompt(ctx, uid, d)
	case "cancel":
		delete(b.st.Dialogs, uid)
		b.edit(ctx, cb, "Отменено. Ничего не записано. Заполнить снова: /lesson", nil)
	case "send":
		if d.Step != "preview" {
			return
		}
		b.submit(ctx, uid, d, cb)
	}
}

func (b *Bot) submit(ctx context.Context, uid int64, d *Dialog, cb *tgCallback) {
	l := b.st.Lesson(d.Date)
	now := b.clock()
	f := *d.Draft
	f.SubmittedAt = now
	l.Form = f
	if d.Kind == "hwonly" {
		l.Record = RecHWOnly
	} else {
		l.Record = RecSubmitted
	}
	delete(b.st.Dialogs, uid)
	b.writeLesson(l, "записано")
	b.writeAttendance()
	path := "mentor/lessons/" + l.Date + ".md"
	b.edit(ctx, cb, fitMessage("Записано в репозиторий:\n"+b.fileURL(path)+"\n\n"+FormPreview(&l.Form)), resultKeyboard(l.Date))
	if cb != nil && cb.Message != nil {
		l.ResultMsgID = cb.Message.MessageID
	}
	hw := "без ДЗ"
	if l.Form.HW != nil {
		hw = fmt.Sprintf("заданий %d, срок %s\n%s", len(l.Form.HW.Tasks), dmy(l.Form.HW.Due), hwList(l.Form.HW))
	}
	what := "Наставник записал занятие " + dmy(l.Date) + ". Тема: " + l.Form.Topic
	if l.Record == RecHWOnly {
		what = "Наставник выдал ДЗ без занятия " + dmy(l.Date)
	}
	b.send(ctx, RoleStudent, fmt.Sprintf("%s.\nДЗ: %s\nФайл: %s", what, hw, b.fileURL(path)), nil)
}

// fitMessage укладывает текст в лимит Telegram (4096 символов); в файл всё попадает полностью.
func fitMessage(s string) string {
	r := []rune(s)
	if len(r) <= 4000 {
		return s
	}
	return string(r[:3900]) + "\n…\n(В предпросмотре сокращено — в репозиторий текст попадёт полностью.)"
}

func resultKeyboard(date string) Keyboard {
	return Keyboard{{{"➕ Дополнить", "res:" + date + ":add"}, {"↩️ Отозвать", "res:" + date + ":revoke"}}}
}

func (b *Bot) resultAction(ctx context.Context, uid int64, date, action string, cb *tgCallback) {
	l := b.st.Lessons[date]
	if l == nil {
		return
	}
	switch action {
	case "add":
		if l.Record != RecSubmitted && l.Record != RecHWOnly {
			b.edit(ctx, cb, "Запись отозвана — дополнять нечего.", nil)
			return
		}
		kb := Keyboard{{{"Что прошли", "res:" + date + ":add_done"}, {"Сложности", "res:" + date + ":add_difficulties"}},
			{{"План устранения", "res:" + date + ":add_plan"}, {"ДЗ", "res:" + date + ":add_hw"}},
			{{"Комментарий", "res:" + date + ":add_note"}}}
		if l.Record == RecHWOnly {
			kb = Keyboard{{{"ДЗ", "res:" + date + ":add_hw"}, {"Комментарий", "res:" + date + ":add_note"}}}
		}
		b.send(ctx, RoleMentor, "Что дополнить? Текст допишется в тот же файл с отметкой времени.", kb)
	case "revoke":
		b.send(ctx, RoleMentor, "Отозвать запись о занятии "+dmy(date)+"? Файл будет удалён из репозитория.",
			Keyboard{{{"Да, отозвать", "res:" + date + ":revoke_yes"}, {"Нет", "res:" + date + ":revoke_no"}}})
	case "revoke_yes":
		if l.Record == RecRevoked || l.Record == RecNone {
			return
		}
		hwOnly := l.Record == RecHWOnly
		l.Record = RecRevoked
		b.st.Enqueue(&WriteOp{Path: "mentor/lessons/" + date + ".md", Delete: true,
			Message: "Бот: занятие " + date + " — запись отозвана наставником"})
		b.writeAttendance()
		kb := Keyboard{{{"📝 Заполнить заново", "form:" + date + ":start"}}}
		if hwOnly {
			kb = Keyboard{{{"📝 Выдать ДЗ заново", "hw:" + date + ":fill"}}}
		}
		b.edit(ctx, cb, "Запись отозвана и удалена из репозитория.", kb)
		b.send(ctx, RoleStudent, "Наставник отозвал запись о занятии "+dmy(date)+". Новая запись придёт отдельно.", nil)
	case "revoke_no":
		b.edit(ctx, cb, "Запись оставлена без изменений.", nil)
	default:
		if strings.HasPrefix(action, "add_") {
			field := strings.TrimPrefix(action, "add_")
			b.st.Dialogs[uid] = &Dialog{Kind: "add", Date: date, Field: field}
			b.edit(ctx, cb, "Дополняем раздел «"+fieldTitles[field]+"». Напишите текст одним сообщением.", nil)
		}
	}
}

func (b *Bot) applyAddition(ctx context.Context, uid int64, d *Dialog, text string) {
	l := b.st.Lessons[d.Date]
	delete(b.st.Dialogs, uid)
	if l == nil || (l.Record != RecSubmitted && l.Record != RecHWOnly) {
		b.send(ctx, RoleMentor, "Запись не найдена — дополнять нечего.", nil)
		return
	}
	now := b.clock()
	l.Form.Additions = append(l.Form.Additions, Addition{Field: d.Field, Text: text, At: now})
	l.Form.EditedAt = now
	b.writeLesson(l, "дополнено")
	b.send(ctx, RoleMentor, "Дополнено в том же файле:\n"+b.fileURL("mentor/lessons/"+l.Date+".md"), resultKeyboard(l.Date))
	b.send(ctx, RoleStudent, fmt.Sprintf("Наставник дополнил запись о занятии %s (%s): %s", dmy(l.Date),
		fieldTitles[d.Field], text), nil)
}

// ---------------------------------------------------------------- репозиторий

func (b *Bot) writeLesson(l *Lesson, what string) {
	b.st.Enqueue(&WriteOp{Path: "mentor/lessons/" + l.Date + ".md", Content: RenderLesson(l),
		Message: "Бот: занятие " + l.Date + " — " + what})
}

func (b *Bot) writeAttendance() {
	b.st.Enqueue(&WriteOp{Path: "mentor/attendance.md", Content: RenderAttendance(b.st),
		Message: "Бот: посещаемость"})
}

// flush отправляет очередь записей; при сбое — повтор с нарастающей паузой (до 60 минут).
func (b *Bot) flush(ctx context.Context) {
	now := b.clock()
	var rest []*WriteOp
	if b.st.LastWrite == nil {
		b.st.LastWrite = map[string]time.Time{}
	}
	for _, op := range b.st.Outbox {
		if last, ok := b.st.LastWrite[op.Path]; ok && now.Sub(last) < writeInterval {
			rest = append(rest, op) // запись этого файла была только что — подождём и запишем итог одним коммитом
			continue
		}
		if now.Before(op.Next) {
			rest = append(rest, op)
			continue
		}
		var err error
		if op.Delete {
			err = b.gh.Delete(ctx, op.Path, op.Message)
		} else {
			err = b.gh.Put(ctx, op.Path, op.Content, op.Message)
		}
		if err == nil {
			b.st.LastWrite[op.Path] = now
			continue
		}
		log.Printf("github write %s: %v", op.Path, err)
		op.Tries++
		wait := time.Duration(1<<min(op.Tries, 6)) * time.Minute
		if wait > time.Hour {
			wait = time.Hour
		}
		op.Next = now.Add(wait)
		if op.Tries == 3 {
			b.send(ctx, RoleStudent, "Не получается записать в репозиторий "+op.Path+": "+truncate(err.Error(), 150)+
				". Бот продолжит попытки автоматически.", nil)
		}
		rest = append(rest, op)
	}
	b.st.Outbox = rest
}

// ---------------------------------------------------------------- темы из программы

var (
	reCurrent = regexp.MustCompile(`\|\s*Текущий пункт\s*\|\s*([A-Z]\d\d)`)
	reRow     = regexp.MustCompile(`(?m)^\|\s*([A-Z]\d\d)\s*\|\s*\[([^\]]+)\]`)
)

// topicChoices — предыдущий, текущий и следующий пункты программы по ai/STATE.md и PROGRESS.md.
func (b *Bot) topicChoices(ctx context.Context) []string {
	state, _, err1 := b.gh.Get(ctx, "ai/STATE.md")
	progress, _, err2 := b.gh.Get(ctx, "PROGRESS.md")
	if err1 != nil || err2 != nil {
		return nil
	}
	cur := reCurrent.FindStringSubmatch(state)
	rows := reRow.FindAllStringSubmatch(progress, -1)
	if cur == nil {
		return nil
	}
	for i, r := range rows {
		if r[1] != cur[1] {
			continue
		}
		var out []string
		for j := i - 1; j <= i+1; j++ {
			if j >= 0 && j < len(rows) {
				out = append(out, rows[j][1]+" "+rows[j][2])
			}
		}
		return out
	}
	return nil
}
