package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"runtime/debug"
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
	// FirstLesson — дата первого занятия по умолчанию (ГГГГ-ММ-ДД); Денис меняет командой /first_lesson.
	FirstLesson string
	// ApprovalDeadline — последний день утверждения программы (ГГГГ-ММ-ДД).
	ApprovalDeadline string
	// LocalRepo — папка вместо репозитория GitHub (локальная проверка бота).
	LocalRepo string
	// PollTimeout — сколько секунд Telegram держит запрос обновлений; в ускоренном времени — меньше.
	PollTimeout int
	// TestClock — ускоренное время для проверки: часы бота идут не по-настоящему.
	TestClock bool
}

// Расписание (МСК). Занятие — по понедельникам.
const (
	askFirst      = 10*60 + 0
	askRepeat     = 14*60 + 0
	changeLimit   = 16*60 + 0
	briefAutoAt   = 17*60 + 0  // наставник не нажал «Буду», а занятие не отменено — сводка уходит сама
	lockAt        = 18*60 + 30 // отметки фиксируются окончательно, кнопки исчезают
	formAt        = 18*60 + 55
	formRemind    = 20*60 + 0
	nextDayNotice = 10*60 + 0
	briefCheckSun = 21*60 + 0 // воскресенье: есть ли сводка к завтрашнему занятию
	briefCheckMon = 9*60 + 0  // понедельник: повторная проверка за час до вопроса «Будете?»
)

// Ограничения на ввод: всё, что пишет наставник, попадает в файлы репозитория.
const (
	maxInput     = 3500 // символов в одном ответе
	maxAdditions = 50   // дополнений к одной записи
	// splitPartsWindow — сколько после отказа в длинном ответе отбрасывать текст: Telegram присылает
	// части длинного сообщения подряд, в пределах нескольких секунд.
	splitPartsWindow = 10 * time.Second
	telegramSplitAt  = 4000 // ответ такой длины — почти наверняка первая часть разрезанного сообщения (лимит 4096)
)

// Защита от «закликивания».
const (
	changeCooldown = 5 * time.Second  // между изменениями своей отметки
	notifyDelay    = time.Minute      // уведомление второму — об итоговом решении
	writeInterval  = 30 * time.Second // не чаще одной записи файла в репозиторий за интервал
	rateLimit      = 30               // действий пользователя в минуту, остальное игнорируется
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
	tg   Messenger
	gh   Store
	st   *State
	now  func() time.Time
	hits map[int64][]time.Time
	// botName — имя бота в Telegram для ссылки t.me/…; узнаётся при первой надобности.
	botName string
	// ping — «пульс» для внешнего сторожа (HEALTHCHECK_URL); nil — сторож не настроен.
	ping     func(context.Context)
	lastPing time.Time
}

func NewBot(cfg Config, st *State) *Bot {
	registerSecret(cfg.BotToken)
	registerSecret(cfg.GitHubToken)
	if cfg.FirstLesson == "" {
		cfg.FirstLesson = "2027-02-01"
	}
	if cfg.ApprovalDeadline == "" {
		cfg.ApprovalDeadline = "2027-02-10"
	}
	return &Bot{cfg: cfg, st: st, now: time.Now,
		tg: newMessenger(cfg),
		gh: newStore(cfg)}
}

func (b *Bot) firstLesson() string {
	if b.st.FirstLesson != "" {
		return b.st.FirstLesson
	}
	return b.cfg.FirstLesson
}

// lessonDay — в этот понедельник занятие по расписанию: не раньше первого занятия и не пропуск по плану.
func (b *Bot) lessonDay(date string) bool {
	if date < b.firstLesson() {
		return false
	}
	l := b.st.Lessons[date]
	return l == nil || l.Skip == ""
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

// chatOf — куда писать участнику. Преподавателю — только после того, как он сам нажал «Старт»:
// Telegram не даёт боту писать первым.
func (b *Bot) chatOf(role string) int64 {
	if role == RoleStudent {
		return b.cfg.AdminID
	}
	if !b.st.MentorStarted {
		return 0
	}
	return b.st.MentorID
}

// mentorReady — преподаватель добавлен Денисом и нажал «Старт».
func (b *Bot) mentorReady() bool { return b.st.MentorID != 0 && b.st.MentorStarted }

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
	return "Преподаватель"
}

func (b *Bot) fileURL(path string) string {
	return fmt.Sprintf("https://github.com/%s/blob/%s/%s", b.cfg.Repo, b.cfg.Branch, path)
}

// send отправляет сообщение участнику. Возвращает ID сообщения; 0 — не доставлено (сбой сети или Telegram,
// стоит повторить позже); -1 — повторять бессмысленно (бот заблокирован получателем).
func (b *Bot) send(ctx context.Context, role, text string, kb Keyboard) int64 {
	chat := b.chatOf(role)
	if chat == 0 {
		return 0
	}
	id, err := b.tg.Send(ctx, chat, fitMessage(redact(text)), kb)
	if err != nil {
		log.Printf("send to %s: %v", role, err)
		if strings.Contains(err.Error(), "Forbidden") {
			b.markBlocked(ctx, role)
			return -1
		}
		return 0
	}
	if role == RoleMentor {
		b.st.MentorBlocked = false
	}
	return id
}

// markBlocked — получатель заблокировал бота: сообщить Денису один раз.
func (b *Bot) markBlocked(ctx context.Context, role string) {
	if role != RoleMentor || b.st.MentorBlocked {
		return
	}
	b.st.MentorBlocked = true
	b.send(ctx, RoleStudent, "⚠️ Сообщения преподавателю не доходят: он заблокировал бота или удалил чат с ним. "+
		"Свяжись с ним: пусть откроет бота и отправит /start. До этого напоминания и сводки ему не приходят.", nil)
}

// alert — служебное предупреждение Денису не чаще одного раза за every по одному ключу.
func (b *Bot) alert(ctx context.Context, key string, every time.Duration, text string) {
	now := b.clock()
	if last, ok := b.st.AlertAt[key]; ok && now.Sub(last) < every {
		return
	}
	if b.send(ctx, RoleStudent, text, nil) != 0 {
		b.st.AlertAt[key] = now
	}
}

// recoverPanic — ошибка в коде не роняет бота: событие пропускается, Денис получает предупреждение.
func (b *Bot) recoverPanic(ctx context.Context, where string) {
	if p := recover(); p != nil {
		log.Printf("panic в %s: %v\n%s", where, p, debug.Stack())
		b.alert(ctx, "panic", time.Hour, fmt.Sprintf("⚠️ Внутренняя ошибка бота (%s): %v. Событие пропущено, бот работает дальше. "+
			"Пришли этот текст ИИ-преподавателю, чтобы исправить код.", where, p))
	}
}

func (b *Bot) save() {
	if err := b.st.Save(); err != nil {
		log.Printf("save state: %v", err)
		b.alert(context.Background(), "save", 6*time.Hour, "⚠️ Бот не может сохранить состояние на сервере ("+
			truncate(err.Error(), 120)+"). Скорее всего, закончилось место на диске: df -h. Пока не исправлено, "+
			"после перезапуска бот забудет последние действия.")
	}
}

// Run — главный цикл: длинный опрос Telegram и планировщик между опросами.
func (b *Bot) Run(ctx context.Context) {
	b.startup()
	b.setCommands(ctx)
	backoff := time.Second
	defer b.shutdown()
	for ctx.Err() == nil {
		b.heartbeat(ctx)
		b.Tick(ctx)
		started := time.Now()
		ups, err := b.tg.Updates(ctx, b.st.UpdateOffset, pollTimeout(b.clock(), b.cfg.PollTimeout))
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
			// Сначала запоминаем, что событие получено, потом обрабатываем: событие, на котором бот упал,
			// не будет обрабатываться по кругу после перезапуска, а повтор не применит текст дважды.
			b.st.UpdateOffset = u.UpdateID + 1
			b.save()
			b.Handle(ctx, u)
		}
	}
}

// startup отмечает, что бот работает. Если отметка осталась от прошлого запуска — он завершился аварийно:
// процесс упал или сервер перезагрузился. Тогда Денис получает одно сообщение (в первом такте).
func (b *Bot) startup() {
	if b.st.Running {
		when := "время неизвестно"
		if !b.st.savedAt.IsZero() {
			when = "последнее сохранение — " + b.st.savedAt.In(msk).Format("02.01 15:04") + " МСК"
		}
		note := "🔄 Бот перезапущен после сбоя (" + when + "). Записи, анкеты и расписание сохранены; " +
			"пропущенное по расписанию бот выполнит сам. Если около этого времени ты или преподаватель нажимали кнопку " +
			"и не получили ответа — нажмите ещё раз."
		if b.st.LoadNote != "" {
			note = b.st.LoadNote + "\n\n" + note
		}
		b.st.LoadNote = note
		log.Print("предыдущий запуск завершился аварийно")
	}
	b.st.Running = true
	b.save()
}

// shutdown — штатная остановка: отметка «работает» снимается, следующий запуск не считается аварийным.
func (b *Bot) shutdown() {
	b.st.Running = false
	b.save()
}

// heartbeat раз в минуту отмечается у внешнего сторожа. Отметка идёт из главного цикла:
// если цикл завис или сервер упал, отметок нет — и сторож пишет Денису.
func (b *Bot) heartbeat(ctx context.Context) {
	if b.ping == nil {
		return
	}
	now := time.Now()
	if now.Sub(b.lastPing) < time.Minute {
		return
	}
	b.lastPing = now
	go b.ping(ctx)
}

// ---------------------------------------------------------------- планировщик

// Tick выполняет все действия, время которых наступило. Безопасно вызывать сколько угодно раз:
// каждое действие помечается в состоянии и не повторяется (в том числе после перезапуска).
func (b *Bot) Tick(ctx context.Context) {
	defer b.save()
	defer b.recoverPanic(ctx, "планировщик")
	now := b.clock()
	min := minutes(now)
	today := now.Format("2006-01-02")
	if b.st.Since.IsZero() {
		b.st.Since = now
	}
	if b.st.LoadNote != "" {
		if b.send(ctx, RoleStudent, "⚠️ "+b.st.LoadNote, nil) != 0 {
			b.st.LoadNote = ""
		}
	}
	b.briefChecks(ctx, now)
	b.closeRecords(ctx, now)
	if now.Weekday() == time.Monday && min >= askFirst && b.lessonDay(today) {
		b.mondayActions(ctx, b.st.Lesson(today), now, min)
	}
	if l, ok := b.st.Lessons[today]; ok {
		b.notifyChanges(ctx, l, now)
		b.retryBrief(ctx, l, now)
		b.autoBrief(ctx, l, now)
	}
	b.catchUp(ctx, now)
	b.approvalTick(ctx, now)
	b.tokenTick(ctx, now)
	b.pollHomework(ctx, now)
	b.sendHWReports(ctx, now)
	b.flush(ctx)
}

// catchUp — прошлый понедельник глазами остальной недели: бот мог не работать в день занятия,
// а анкета — остаться незаполненной.
func (b *Bot) catchUp(ctx context.Context, now time.Time) {
	if now.Weekday() == time.Monday {
		return
	}
	date := b.lastMonday()
	if !b.lessonDay(date) || date < b.st.Since.In(msk).Format("2006-01-02") {
		return
	}
	if old := b.st.Lessons[date]; old != nil && old.Record == RecRevoked && !old.Form.SubmittedAt.IsZero() &&
		!b.clock().Before(old.Form.SubmittedAt.Add(closeAfter)) {
		b.send(ctx, RoleMentor, "Прошло больше 8 дней с первой анкеты о занятии "+dmy(date)+" — записи о нём больше не меняются.", nil)
		return
	}
	l := b.st.Lesson(date)
	if l.Asked() && !l.Locked {
		b.lockAttendance(ctx, l) // бот не работал в 18:30 — фиксируем после запуска
	}
	switch {
	case !l.Asked() && !l.MissedNoted && !l.FormAsked:
		// Бот не работал весь понедельник: опроса не было.
		l.MissedNoted = true
		b.send(ctx, RoleStudent, fmt.Sprintf("⚠️ Бот не работал в понедельник %s (сервер был недоступен) — "+
			"вопроса о посещении и анкеты не было. Проверь сервер: systemctl status lessonbot.", dmy(date)), nil)
		if b.mentorReady() && l.Record == RecNone {
			if b.send(ctx, RoleMentor, fmt.Sprintf("Бот не работал в понедельник %s. Занятие состоялось?", dmy(date)),
				Keyboard{{{"Было — заполнить анкету", "form:" + date + ":start"}}, {{"Занятия не было", "miss:" + date + ":no"}}}) > 0 {
				l.FormAsked, l.FormAskedAt = true, now
			}
		}
	case l.Asked() && !l.FormAsked && !l.NotHappened() && l.Record == RecNone && b.mentorReady():
		// Бот не работал в 18:55: анкета уходит с опозданием.
		if b.send(ctx, RoleMentor, fmt.Sprintf("Бот был недоступен в 18:55, поэтому анкета приходит с опозданием. "+
			"Заполните анкету о занятии %s: 6 коротких шагов, около 3 минут.", dmy(date)),
			Keyboard{{{"📝 Заполнить анкету", "form:" + date + ":start"}}}) > 0 {
			l.FormAsked, l.FormAskedAt = true, now
		}
	}
	// Критическое напоминание — в 10:00 следующего дня после того, как анкета была запрошена.
	if !l.FormAsked || l.Record != RecNone || l.NotHappened() || l.MissingNoted || !b.mentorReady() {
		return
	}
	asked := l.FormAskedAt
	if asked.IsZero() {
		asked, _ = time.ParseInLocation("2006-01-02 15:04", date+" 18:55", msk)
	}
	asked = asked.In(msk)
	critical := time.Date(asked.Year(), asked.Month(), asked.Day()+1, 10, 0, 0, 0, msk)
	if now.Before(critical) {
		return
	}
	if b.send(ctx, RoleMentor, fmt.Sprintf("‼️ КРИТИЧНО: анкета о занятии %s не заполнена.\n"+
		"Без неё Денис не получил ДЗ, а ИИ-преподаватель — ваши сложности и план устранения. "+
		"Заполнить — около 3 минут.", dmy(date)),
		Keyboard{{{"📝 Заполнить анкету", "form:" + date + ":start"}}}) == 0 {
		return // не доставлено — повторим на следующем тике
	}
	l.MissingNoted = true
	b.send(ctx, RoleStudent, fmt.Sprintf("‼️ Преподаватель не заполнил анкету о занятии %s, хотя получил напоминания. "+
		"Сейчас ему отправлено критическое напоминание. Свяжись с ним и уточни, в чём дело.", dmy(date)), nil)
}

func (b *Bot) mondayActions(ctx context.Context, l *Lesson, now time.Time, min int) {
	for _, role := range []string{RoleStudent, RoleMentor} {
		m := l.Mark(role)
		if m.Answer != AnsNone || b.chatOf(role) == 0 {
			continue
		}
		switch {
		case m.Asks == 0 && min < lockAt:
			// Обычно 10:00; если бот был недоступен — сразу после запуска, но не позже 18:30.
			b.ask(ctx, l, role, now)
		case m.Asks == 1 && min >= askRepeat && min < changeLimit && minutes(m.LastAsk.In(msk)) < askRepeat:
			b.ask(ctx, l, role, now)
		}
		// Молчание: второму — в 16:00, а если вопрос ушёл поздно (сбой) — через час после него.
		if m.Asks > 0 && !m.SilenceNoted {
			due, _ := time.ParseInLocation("2006-01-02 15:04", l.Date+" 16:00", msk)
			if first := m.FirstAsk.Add(time.Hour); first.After(due) {
				due = first
			}
			if lock, _ := time.ParseInLocation("2006-01-02 15:04", l.Date+" 18:30", msk); due.After(lock) {
				due = lock
			}
			if !now.Before(due) {
				m.SilenceNoted = true
				b.send(ctx, other(role), fmt.Sprintf("%s не ответил(а) о занятии сегодня до %s.", who(role), hm(due.In(msk))), nil)
				b.writeAttendance()
			}
		}
	}
	if min >= changeLimit && !l.DeadlineDone {
		l.DeadlineDone = true
		if !b.mentorReady() {
			b.send(ctx, RoleStudent, "Преподаватель ещё не подключён к боту — отметки о его посещении нет.", nil)
		}
		b.writeAttendance()
	}
	if min >= lockAt && !l.Locked {
		b.lockAttendance(ctx, l)
	}
	if b.mentorReady() && !l.ApprovalAsked && b.st.Approval.Status == "" {
		l.ApprovalAsked = true
		b.askApproval(ctx)
	}
	if min >= formAt && !l.FormAsked && !l.Cancelled() && b.mentorReady() && l.Record != RecSubmitted {
		if b.send(ctx, RoleMentor, fmt.Sprintf("Занятие %s закончилось? Заполните анкету: 6 коротких шагов, около 3 минут. "+
			"Ответы сразу попадут в репозиторий, Денису и ИИ-преподавателю.", dmy(l.Date)),
			Keyboard{{{"📝 Заполнить анкету", "form:" + l.Date + ":start"}}}) != 0 {
			l.FormAsked, l.FormAskedAt = true, now
		}
	}
	if min >= formRemind && l.FormAsked && !l.FormReminded && l.Record == RecNone && !l.Cancelled() {
		text := "Напоминание: анкета о сегодняшнем занятии ещё не заполнена."
		if d := b.st.Dialogs[b.st.MentorID]; d != nil && d.Kind == "form" && d.Date == l.Date {
			text = "Напоминание: вы начали заполнять анкету о сегодняшнем занятии — продолжите с того же шага."
		}
		if b.send(ctx, RoleMentor, text, Keyboard{{{"📝 Заполнить анкету", "form:" + l.Date + ":start"}}}) != 0 {
			l.FormReminded = true
		}
	}
}

// lockAttendance — 18:30: отметки фиксируются окончательно. Кнопки убираются из всех сообщений с вопросом,
// незаписанная причина отказа считается неуказанной, журнал пишется в итоговом виде.
func (b *Bot) lockAttendance(ctx context.Context, l *Lesson) {
	l.Locked = true
	for _, role := range []string{RoleStudent, RoleMentor} {
		m := l.Mark(role)
		chat := b.chatOf(role)
		if d := b.st.Dialogs[chatUser(b, role)]; d != nil && d.Kind == "reason" && d.Date == l.Date {
			delete(b.st.Dialogs, chatUser(b, role))
		}
		if m.Answer == AnsNo && m.Reason == "" {
			m.Reason = "не указана до 18:30"
		}
		if chat == 0 {
			continue
		}
		text := fmt.Sprintf("Отметка о занятии %s зафиксирована в 18:30: %s. Изменить её больше нельзя.", dmy(l.Date), markCell(m))
		for _, id := range m.MsgIDs {
			if id > 0 {
				if err := b.tg.Edit(ctx, chat, id, text, nil); err != nil {
					log.Printf("lock edit: %v", err)
				}
			}
		}
	}
	b.writeAttendance()
}

// chatUser — ID пользователя по роли (личный чат совпадает с ID пользователя).
func chatUser(b *Bot, role string) int64 {
	if role == RoleMentor {
		return b.st.MentorID
	}
	return b.cfg.AdminID
}

func attendanceKeyboard(date string, m *Mark, min int) Keyboard {
	if min >= lockAt {
		return nil
	}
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
	} else if minutes(now) >= askFirst+30 {
		text += "\n(Бот был недоступен утром, поэтому вопрос приходит с опозданием.)"
	}
	if role == RoleStudent && !b.mentorReady() {
		text += "\n(Преподаватель ещё не подключён к боту.)"
	}
	id := b.send(ctx, role, text, attendanceKeyboard(l.Date, m, minutes(now)))
	if id == 0 {
		return // не доставлено: повторим на следующем тике
	}
	m.MsgID = id
	m.MsgIDs = append(m.MsgIDs, id)
	if m.Asks == 0 {
		m.FirstAsk = now
	}
	m.Asks++
	m.LastAsk = now
}

// ---------------------------------------------------------------- обработка сообщений

func (b *Bot) Handle(ctx context.Context, u Update) {
	defer b.save()
	defer func() {
		if p := recover(); p != nil {
			// Сброс диалога: иначе каждое следующее сообщение упиралось бы в ту же ошибку.
			var uid int64
			if u.Callback != nil {
				uid = u.Callback.From.ID
			} else if u.Message != nil && u.Message.From != nil {
				uid = u.Message.From.ID
			}
			delete(b.st.Dialogs, uid)
			if role := b.roleOf(uid); role != "" {
				b.send(ctx, role, "Произошла ошибка, ввод сброшен. Повторите действие кнопкой или командой /help.", nil)
			}
			func() { defer b.recoverPanic(ctx, "обработка сообщения"); panic(p) }()
		}
	}()
	// Бот работает только в личных чатах: в группе любой участник видел бы сводки и решения.
	if u.Message != nil && u.Message.Chat.Type != "" && u.Message.Chat.Type != "private" {
		return
	}
	if u.Callback != nil && u.Callback.Message != nil && u.Callback.Message.Chat.Type != "" && u.Callback.Message.Chat.Type != "private" {
		return
	}
	if u.Message != nil && u.Message.Date > 0 {
		b.checkClock(ctx, time.Unix(u.Message.Date, 0))
	}
	switch {
	case u.Callback != nil:
		cb := u.Callback
		role := b.roleOf(cb.From.ID)
		if role == "" {
			return // посторонние: ни ответа, ни реакции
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
			return // бот отвечает только тем, кого добавил Денис; остальным — ничего
		}
		if !b.allow(m.From.ID) {
			return
		}
		if role == RoleMentor && !b.st.MentorStarted {
			b.mentorStarted(ctx)
			return
		}
		b.handleText(ctx, role, m)
	}
}

// checkClock — часы сервера должны совпадать с часами Telegram, иначе всё расписание сдвинется.
func (b *Bot) checkClock(ctx context.Context, tgTime time.Time) {
	if b.cfg.TestClock {
		return // ускоренное время расходится с Telegram намеренно
	}
	drift := b.now().Sub(tgTime)
	if drift < 0 {
		drift = -drift
	}
	if drift > 3*time.Minute {
		b.alert(ctx, "clock", 24*time.Hour, fmt.Sprintf("⚠️ Часы сервера расходятся с часами Telegram на %d мин — "+
			"напоминания придут не вовремя. На сервере выполни: sudo timedatectl set-ntp true", int(drift.Minutes())))
	}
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

// mentorStarted — добавленный преподаватель впервые написал боту (нажал «Старт»).
func (b *Bot) mentorStarted(ctx context.Context) {
	b.st.MentorStarted = true
	b.setCommands(ctx)
	b.send(ctx, RoleMentor, helpText(RoleMentor), nil)
	if b.st.Approval.Status == "" {
		b.askApproval(ctx)
	}
	b.send(ctx, RoleStudent, fmt.Sprintf("%s нажал «Старт» — подключение преподавателя завершено. "+
		"Дальше уведомления приходят вам обоим по расписанию.", b.st.MentorName), nil)
}

var reDue = regexp.MustCompile(`^(\d{1,2})\.(\d{1,2})(?:\.(\d{4}))?$`)

func (b *Bot) handleText(ctx context.Context, role string, m *tgMessage) {
	text := strings.TrimSpace(m.Text)
	if role == RoleStudent && b.st.StudentChat == 0 {
		b.st.StudentChat = m.Chat.ID
	}
	cmd, arg := command(text)
	switch {
	case cmd == "/start", cmd == "/help":
		b.send(ctx, role, helpText(role), nil)
		return
	case cmd == "/forms":
		b.showForms(ctx, role, 0, nil)
		return
	case cmd == "/lesson" && role == RoleMentor:
		b.startForm(ctx, b.lastMonday())
		return
	case cmd != "" && role == RoleStudent:
		if b.adminCommand(ctx, cmd, arg) {
			return
		}
	}
	d := b.st.Dialogs[m.From.ID]
	if d == nil {
		switch {
		case strings.HasPrefix(text, "/") && role != RoleStudent:
			b.send(ctx, role, "Управление ботом доступно только владельцу. Ваши команды: /lesson, /help", nil)
		case text == "":
			b.send(ctx, role, "Бот понимает только текст и кнопки.", nil)
		default:
			b.send(ctx, role, "Не понял сообщение. Команды: /help", nil)
		}
		return
	}
	if text == "" && !(d.Kind == "mentor_add" && (m.Contact != nil || m.UsersShared != nil)) {
		b.send(ctx, role, "Пришлите ответ текстом — фото, файлы и стикеры бот не сохраняет.", nil)
		return
	}
	if strings.HasPrefix(text, "/") {
		b.send(ctx, role, "Это похоже на команду — в ответ не записано. Ответьте обычным текстом или кнопкой.", nil)
		return
	}
	if now := b.clock(); now.Before(d.SkipUntil) {
		return // продолжение длинного сообщения, которое Telegram разрезал на части: оно уже отклонено целиком
	}
	if n := len([]rune(text)); n > maxInput {
		msg := fmt.Sprintf("Слишком длинный ответ: %d символов, максимум %d. Сократите или разбейте: "+
			"остальное можно добавить кнопкой «Дополнить» после отправки.", n, maxInput)
		if n >= telegramSplitAt {
			// Telegram режет сообщения длиннее 4096 символов: хвост придёт следом и не должен стать ответом.
			d.SkipUntil = b.clock().Add(splitPartsWindow)
			msg += " Части, на которые Telegram разрезал это сообщение, тоже не записаны."
		}
		b.send(ctx, role, msg, nil)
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
	case "approval_edit":
		b.applyApprovalEdit(ctx, m.From.ID, text)
	case "mentor_add":
		b.mentorAddInput(ctx, m.From.ID, d, m)
	}
}

// command разбирает «/cmd аргументы» и «/cmd@имя_бота аргументы».
func command(text string) (string, string) {
	if !strings.HasPrefix(text, "/") {
		return "", ""
	}
	cmd, arg, _ := strings.Cut(text, " ")
	cmd, _, _ = strings.Cut(cmd, "@")
	return strings.ToLower(cmd), strings.TrimSpace(arg)
}

func helpText(role string) string {
	if role == RoleMentor {
		return "Бот занятий Дениса. Вы — преподаватель: получаете уведомления и отправляете данные о занятиях. " +
			"Настройки и расписание бота меняет только Денис.\n\n" +
			"• Понедельник 10:00 — «Будете на занятии?», повтор в 14:00, если нет ответа. Изменить ответ можно до 16:00, с 16:00 до 18:30 — только «Форс-мажор» с причиной. В 18:30 отметка фиксируется окончательно, кнопки исчезают.\n" +
			"• Сразу после вашего «Буду» — сводка ИИ-преподавателя: что Денис делал за неделю и с чего начать. " +
			"Не ответили к 17:00, а занятие не отменено — сводка придёт сама.\n" +
			"• 18:55 — анкета о занятии (около 3 минут). Не заполнена — напоминание в 20:00 и критическое на следующий день в 10:00. " +
			"Дополнить анкету — с 10:00 до 22:00 до начала следующего занятия (не дольше 8 дней), отозвать — с 10:00 до 22:00 в течение суток. Потом запись окончательная.\n" +
			"• С 10:00 до 20:00 — отчёт, когда ИИ-преподаватель принял все задания ДЗ; решение — по кнопке, замечание — там же.\n" +
			"• До утверждения — запрос утвердить программу обучения.\n\n" +
			"Команды: /forms — ваши анкеты о прошлых занятиях; /lesson — заполнить анкету о последнем занятии вручную; /help — эта памятка."
	}
	return "Бот занятий. Ты — владелец: управление только у тебя.\n\n" +
		"• Понедельник 10:00 — «Будешь на занятии?», повтор в 14:00, если нет ответа. Изменить ответ — до 16:00, с 16:00 до 18:30 — только «Форс-мажор» с причиной. В 18:30 отметка фиксируется окончательно.\n" +
		"• Уведомления об отказах, о записи занятия, о незаполненной анкете, о сбоях бота.\n\n" +
		"Команды:\n/status — занятие, преподаватель, утверждение программы, очередь записей\n" +
		"/copies on | off — копии сводки и отчётов о ДЗ, которые получает преподаватель\n" +
		"/skip ДД.ММ причина — занятие в этот понедельник не планируется (отпуск, праздник)\n" +
		"/unskip ДД.ММ — вернуть занятие\n" +
		"/first_lesson ДД.ММ.ГГГГ — дата первого занятия: до неё бот по понедельникам молчит\n" +
		"/users — участники бота и их роли\n" +
		"/forms — анкеты преподавателя о прошлых занятиях (только просмотр)\n" +
		"/mentor_add — добавить преподавателя (контактом или /mentor_add ID Имя); кроме добавленных, бот никому не отвечает\n" +
		"/mentor_remove — отключить преподавателя"
}

func (b *Bot) lastMonday() string {
	now := b.clock()
	for now.Weekday() != time.Monday {
		now = now.AddDate(0, 0, -1)
	}
	return now.Format("2006-01-02")
}

func (b *Bot) statusText() string {
	var out []string
	if l, ok := b.st.Lessons[b.lastMonday()]; ok {
		out = append(out, fmt.Sprintf("Занятие %s\nДенис: %s\nПреподаватель: %s\nИтог: %s", dmy(l.Date),
			markCell(l.Mark(RoleStudent)), markCell(l.Mark(RoleMentor)), Outcome(l)))
	} else {
		out = append(out, "Ближайшее занятие — в понедельник в 18:00 МСК. Вопрос о посещении придёт в 10:00.")
	}
	mentor := "не добавлен"
	if b.st.MentorID != 0 {
		mentor = b.st.MentorName + " — Преподаватель"
		if !b.st.MentorStarted {
			mentor += " (ещё не нажал «Старт»)"
		}
		if b.st.MentorBlocked {
			mentor += " (заблокировал бота!)"
		}
	}
	out = append(out, "Преподаватель: "+mentor, "Программа: "+b.approvalLine(), "Первое занятие: "+dmy(b.firstLesson()))
	if n := len(b.st.Outbox); n > 0 {
		out = append(out, fmt.Sprintf("Ждут записи в репозиторий: %d", n))
	}
	if exp := b.gh.ExpiresAt(); !exp.IsZero() {
		out = append(out, "Токен GitHub действует до "+exp.In(msk).Format("02.01.2006"))
	}
	return strings.Join(out, "\n")
}

// ---------------------------------------------------------------- кнопки

// handleCallback — нажатие кнопки. Данным кнопки бот не доверяет: каждое значение проверяется,
// как если бы его подделали модифицированным клиентом Telegram.
func (b *Bot) handleCallback(ctx context.Context, role string, cb *tgCallback) {
	parts := strings.Split(cb.Data, ":")
	uid := cb.From.ID
	stale := func() { b.edit(ctx, cb, "Эта кнопка устарела.", nil) }
	switch parts[0] {
	case "madd":
		if d := b.st.Dialogs[uid]; role == RoleStudent && d != nil && d.Kind == "mentor_add" && d.Step == "name" && len(parts) == 2 && parts[1] == "ok" && d.Note != "" {
			b.edit(ctx, cb, "Подпись: "+d.Note, nil)
			b.finishMentorAdd(ctx, uid, d, d.Note)
		}
	case "att":
		if len(parts) == 3 && validDate(parts[1]) && (parts[2] == AnsYes || parts[2] == AnsNo) {
			b.attendance(ctx, role, uid, parts[1], parts[2], cb)
		}
	case "hw":
		if role != RoleMentor || len(parts) != 3 {
			return
		}
		l := b.st.Lessons[parts[1]]
		if l == nil || !l.NotHappened() || l.Record == RecSubmitted || l.Record == RecHWOnly {
			stale()
			return
		}
		switch parts[2] {
		case "fill":
			b.st.Dialogs[uid] = &Dialog{Kind: "hwonly", Date: parts[1], Step: "hw_task", Draft: &Form{}}
			b.edit(ctx, cb, "ДЗ без занятия.", nil)
			b.prompt(ctx, uid, b.st.Dialogs[uid])
		case "skip":
			b.edit(ctx, cb, "Хорошо, без ДЗ.", nil)
		}
	case "miss":
		if role != RoleMentor || len(parts) != 3 || parts[2] != "no" {
			return
		}
		l := b.st.Lessons[parts[1]]
		if l == nil || !l.MissedNoted || l.Record == RecSubmitted {
			stale()
			return
		}
		l.NotHeld = true
		b.edit(ctx, cb, "Отмечено: занятия "+dmy(l.Date)+" не было.", nil)
		b.send(ctx, RoleStudent, "Преподаватель подтвердил: занятия "+dmy(l.Date)+" не было.", nil)
		b.writeAttendance()
		b.offerHW(ctx, l)
	case "form":
		if role != RoleMentor || len(parts) != 3 || parts[2] != "start" {
			return
		}
		if !b.formDateAllowed(parts[1]) {
			stale()
			return
		}
		b.startForm(ctx, parts[1])
	case "f":
		if d := b.st.Dialogs[uid]; d != nil && (d.Kind == "form" || d.Kind == "hwonly") && len(parts) >= 2 {
			b.formButton(ctx, uid, d, parts[1:], cb)
		}
	case "hwr":
		if len(parts) != 3 || b.st.HWReports[parts[1]] == nil {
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
	case "fv":
		if len(parts) == 2 && validDate(parts[1]) {
			b.showForm(ctx, role, parts[1])
		}
	case "fl":
		if n, err := strconv.Atoi(strings.Join(parts[1:], "")); err == nil && len(parts) == 2 {
			b.showForms(ctx, role, n, cb)
		}
	case "res":
		if role == RoleMentor && len(parts) == 3 {
			b.resultAction(ctx, uid, parts[1], parts[2], cb)
		}
	case "appr":
		if role == RoleMentor && len(parts) == 2 {
			b.approvalButton(ctx, uid, parts[1], cb)
		}
	}
}

func validDate(s string) bool {
	t, err := time.Parse("2006-01-02", s)
	return err == nil && t.Format("2006-01-02") == s
}

// formDateAllowed — анкету можно заполнить только за понедельник с занятием не старше 5 недель.
func (b *Bot) formDateAllowed(date string) bool {
	t, err := time.ParseInLocation("2006-01-02", date, msk)
	if err != nil || t.Format("2006-01-02") != date || t.Weekday() != time.Monday {
		return false
	}
	today := b.clock().Format("2006-01-02")
	oldest := b.clock().AddDate(0, 0, -35).Format("2006-01-02")
	return date <= today && date >= oldest && date >= b.firstLesson()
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
	if !ok || now.Format("2006-01-02") != date || l.Skip != "" {
		b.edit(ctx, cb, "Этот вопрос устарел.", nil)
		return
	}
	m := l.Mark(role)
	min := minutes(now)
	if l.Locked || min >= lockAt {
		b.edit(ctx, cb, fmt.Sprintf("Отметка о занятии %s зафиксирована в 18:30: %s. Изменить её больше нельзя.", dmy(date), markCell(m)), nil)
		return
	}
	late := min >= changeLimit
	if late && m.Answer != AnsNone && !(m.Answer == AnsYes && ans == AnsNo) {
		b.edit(ctx, cb, "После 16:00 ответ можно изменить только на «не смогу» (форс-мажор), и только до 18:30.", attendanceKeyboard(date, m, min))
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
		hint := "До 16:00 можно изменить, с 16:00 до 18:30 — только форс-мажор."
		if late {
			hint = "До 18:30 — только форс-мажор, в 18:30 отметка фиксируется окончательно."
		}
		b.edit(ctx, cb, fmt.Sprintf("Отмечено: буду (%s). %s", hm(now), hint), attendanceKeyboard(date, m, min))
		if role == RoleMentor {
			b.sendBrief(ctx, l) // сводка — сразу после «Буду» наставника
		}
	} else {
		label := "не буду"
		if m.ForceMajor {
			label = "форс-мажор, не смогу"
		}
		b.edit(ctx, cb, fmt.Sprintf("Отмечено: %s (%s). В 18:30 отметка фиксируется окончательно.", label, hm(now)), attendanceKeyboard(date, m, min))
		if m.Reason == "" {
			b.st.Dialogs[uid] = &Dialog{Kind: "reason", Date: date}
			b.send(ctx, role, "Напишите причину одним сообщением до 18:30 — она сохранится в журнал посещений.", nil)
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
			if b.chatOf(other(role)) != 0 && b.send(ctx, other(role), text, nil) == 0 {
				m.NotifyAt = now.Add(time.Minute) // не доставлено — повторим
				continue
			}
			m.NotifiedAnswer = AnsNo
			b.offerHW(ctx, l)
		case role == RoleMentor && m.Answer == AnsYes && m.NotifiedAnswer == AnsNone && minutes(m.At) >= changeLimit:
			// Позднее «Буду»: в 16:00 Денис уже узнал, что наставник не ответил, — сообщаем, что всё в силе.
			if b.send(ctx, other(role), fmt.Sprintf("%s подтвердил(а) участие в занятии %s в %s.", who(role), dmy(l.Date),
				hm(m.At)), nil) == 0 && b.chatOf(other(role)) != 0 {
				m.NotifyAt = now.Add(time.Minute)
				continue
			}
			m.NotifiedAnswer = AnsYes
		case m.Answer == AnsYes && m.NotifiedAnswer == AnsNo:
			if b.send(ctx, other(role), fmt.Sprintf("%s всё-таки будет на занятии %s.", who(role), dmy(l.Date)), nil) == 0 &&
				b.chatOf(other(role)) != 0 {
				m.NotifyAt = now.Add(time.Minute)
				continue
			}
			m.NotifiedAnswer = AnsYes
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
	if l.Locked {
		b.send(ctx, role, "Отметка о занятии "+dmy(date)+" зафиксирована в 18:30 — причину изменить уже нельзя.", nil)
		return
	}
	m.Reason = oneLine(reason)
	b.writeAttendance()
	b.send(ctx, role, "Причина сохранена.", nil)
	if m.NotifiedAnswer == AnsNo { // об отказе уже сообщили — досылаем причину
		b.send(ctx, other(role), fmt.Sprintf("%s: причина отказа от занятия %s — %s", who(role), dmy(date), reason), nil)
	}
}

// offerHW — занятие отменено: один раз предложить наставнику выдать ДЗ без занятия.
func (b *Bot) offerHW(ctx context.Context, l *Lesson) {
	if l.HWOffered || !b.mentorReady() || l.Record == RecSubmitted || l.Record == RecHWOnly {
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

var fixable = map[string]bool{"topic": true, "done": true, "difficulties": true, "plan": true, "grade": true, "hw_task": true}

// presetFits — готовый ответ подходит только к своему шагу анкеты.
func presetFits(key, step string) bool {
	switch key {
	case "nodiff":
		return step == "difficulties"
	case "ai":
		return step == "plan"
	case "asis":
		return step == "hw_criteria"
	case "g1", "g2", "g3":
		return step == "grade"
	}
	return false
}

func nextStep(cur string) string {
	for i, s := range formSteps {
		if s == cur && i+1 < len(formSteps) {
			return formSteps[i+1]
		}
	}
	return "preview"
}

func (b *Bot) startForm(ctx context.Context, date string) {
	if d := b.st.Dialogs[b.st.MentorID]; d != nil && d.Kind == "form" && d.Date == date {
		// Повторное нажатие «Заполнить анкету» (из напоминания) не стирает уже введённое.
		b.send(ctx, RoleMentor, "Продолжаем анкету с того места, где вы остановились.", nil)
		b.prompt(ctx, b.st.MentorID, d)
		return
	}
	l := b.st.Lesson(date)
	draft := &Form{}
	if l.Record == RecHWOnly && l.Form.HW != nil { // ДЗ, выданное без занятия, подставляется в анкету; ДЗ отозванной анкеты — нет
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
	hwLabel := "ДЗ"
	if d.Kind == "hwonly" {
		n, hwLabel = "", "ДЗ без занятия"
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
		b.send(ctx, role, strings.TrimSpace(fmt.Sprintf("%s %s, задание %d: текст задания.%s", n, hwLabel, taskNo, hint)), kb)
	case "hw_criteria":
		b.send(ctx, role, strings.TrimSpace(fmt.Sprintf("%s %s, задание %d: критерии приёмки.\nКак понять, что задание выполнено. Каждый критерий — с новой строки.", n, hwLabel, taskNo)),
			Keyboard{{{"Как в задании", "f:p:asis"}}})
	case "hw_more":
		b.send(ctx, role, strings.TrimSpace(fmt.Sprintf("%s В ДЗ заданий: %d. Добавить ещё одно?", n, taskNo)),
			Keyboard{{{"➕ Ещё задание", "f:more"}, {"Готово", "f:nomore"}}})
	case "hw_due":
		def := b.dueDefault(d.Date)
		b.send(ctx, role, strings.TrimSpace(n+" "+hwLabel+": срок. Выберите или напишите дату в формате ДД.ММ."),
			Keyboard{{{"К следующему занятию (" + dmy(def) + ")", "f:v:" + def}}})
	case "preview":
		kb := Keyboard{{{"✅ Отправить", "f:send"}}, {{"✏️ Исправить поле", "f:fixmenu"}}, {{"Отменить", "f:cancel"}}}
		head := "Проверьте анкету:\n\n"
		if d.Kind == "hwonly" {
			kb = Keyboard{{{"✅ Отправить", "f:send"}}, {{"Отменить", "f:cancel"}}}
			head = "Проверьте ДЗ без занятия:\n\n"
		}
		b.send(ctx, role, fitMessage(head+previewOf(d.Kind == "hwonly", d.Draft)), kb)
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
			if !ok || !presetFits(val, d.Step) {
				return
			}
			val = v
		} else if d.Step != "hw_due" || !validDate(val) || val < d.Date {
			return
		}
		shown := val
		if p[0] == "v" {
			shown = dmy(val)
		}
		b.edit(ctx, cb, "Ответ: "+shown, nil)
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
		if d.Step != "hw_task" || d.Kind != "form" {
			return
		}
		d.Draft.HW, d.Draft.HWSet = nil, true
		b.edit(ctx, cb, "ДЗ: без ДЗ", nil)
		d.Step, d.Fix = "preview", false
		b.prompt(ctx, uid, d)
	case "fixmenu":
		if d.Step != "preview" || d.Kind != "form" || cb == nil || cb.Message == nil {
			return
		}
		b.edit(ctx, cb, cb.Message.Text, Keyboard{
			{{"1 Тема", "f:fix:topic"}, {"2 Что прошли", "f:fix:done"}},
			{{"3 Сложности", "f:fix:difficulties"}, {"4 План", "f:fix:plan"}},
			{{"5 Оценка", "f:fix:grade"}, {"6 ДЗ", "f:fix:hw_task"}}})
	case "fix":
		if len(p) < 2 || d.Step != "preview" || d.Kind != "form" || !fixable[p[1]] {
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
	b.edit(ctx, cb, fitMessage("Записано в репозиторий:\n"+b.fileURL(path)+"\n\n"+previewOf(l.Record == RecHWOnly, &l.Form)+
		"\n\n"+b.editHint(l)), b.resultKeyboardFor(l))
	if cb != nil && cb.Message != nil {
		l.ResultMsgID = cb.Message.MessageID
		l.trackResult(cb.Message.MessageID)
	}
	hw := "без ДЗ"
	if l.Form.HW != nil {
		hw = fmt.Sprintf("заданий %d, срок %s\n%s", len(l.Form.HW.Tasks), dmy(l.Form.HW.Due), hwList(l.Form.HW))
	}
	what := "Преподаватель записал занятие " + dmy(l.Date) + ". Тема: " + l.Form.Topic
	if l.Record == RecHWOnly {
		what = "Преподаватель выдал ДЗ без занятия " + dmy(l.Date)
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

func (b *Bot) resultAction(ctx context.Context, uid int64, date, action string, cb *tgCallback) {
	l := b.st.Lessons[date]
	if l == nil {
		return
	}
	if l.Record == RecSubmitted || l.Record == RecHWOnly {
		revoke := strings.HasPrefix(action, "revoke")
		if ok, why := b.editCheck(l, revoke); !ok && action != "revoke_no" {
			b.send(ctx, RoleMentor, why, nil)
			return
		}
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
		b.send(ctx, RoleStudent, "Преподаватель отозвал запись о занятии "+dmy(date)+". Новая запись придёт отдельно.", nil)
	case "revoke_no":
		b.edit(ctx, cb, "Запись оставлена без изменений.", nil)
	default:
		if strings.HasPrefix(action, "add_") {
			field := strings.TrimPrefix(action, "add_")
			allowed := map[string]bool{"done": true, "difficulties": true, "plan": true, "hw": true, "note": true}
			if l.Record == RecHWOnly {
				allowed = map[string]bool{"hw": true, "note": true}
			}
			if !allowed[field] || (l.Record != RecSubmitted && l.Record != RecHWOnly) {
				return
			}
			if len(l.Form.Additions) >= maxAdditions {
				b.send(ctx, RoleMentor, "У этой записи уже 50 дополнений — больше нельзя. Напишите Денису.", nil)
				return
			}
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
	if add, _ := editDeadlines(l); l.Closed || !b.clock().Before(add) {
		b.send(ctx, RoleMentor, "Срок правок истёк "+stamp(add)+": запись о занятии "+dmy(l.Date)+" окончательная, дополнение не сохранено.", nil)
		return
	}
	now := b.clock()
	l.Form.Additions = append(l.Form.Additions, Addition{Field: d.Field, Text: text, At: now})
	l.Form.EditedAt = now
	b.writeLesson(l, "дополнено")
	kb := b.resultKeyboardFor(l)
	l.trackResult(b.send(ctx, RoleMentor, "Дополнено в том же файле:\n"+b.fileURL("mentor/lessons/"+l.Date+".md")+"\n"+b.editHint(l), kb))
	b.send(ctx, RoleStudent, fmt.Sprintf("Преподаватель дополнил запись о занятии %s (%s): %s", dmy(l.Date),
		fieldTitles[d.Field], text), nil)
}

// ---------------------------------------------------------------- репозиторий

func (b *Bot) writeLesson(l *Lesson, what string) {
	b.st.Enqueue(&WriteOp{Path: "mentor/lessons/" + l.Date + ".md", Content: RenderLesson(l),
		Message: "Бот: занятие " + l.Date + " — " + what})
}

func (b *Bot) writeAttendance() {
	if b.st.JournalLocked {
		return // состояние потеряно: не затирать журнал в репозитории неполными данными
	}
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
		if errors.Is(err, errAuth) {
			b.alert(ctx, "gh-auth", 6*time.Hour, "‼️ GitHub отклоняет токен бота: он истёк или отозван. Записи в репозиторий "+
				"копятся в очереди и не потеряются. Выпусти новый fine-grained токен (Contents: Read and write, только этот репозиторий), "+
				"замени GITHUB_TOKEN в /etc/lessonbot/lessonbot.env и выполни: sudo systemctl restart lessonbot")
		}
		op.Tries++
		wait := time.Duration(1<<min(op.Tries, 6)) * time.Minute
		if wait > time.Hour {
			wait = time.Hour
		}
		op.Next = now.Add(wait)
		if op.Tries == 3 && !errors.Is(err, errAuth) {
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
