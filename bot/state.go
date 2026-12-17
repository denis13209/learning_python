package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Роли участников. Управляет ботом только ученик (администратор).
const (
	RoleStudent = "student"
	RoleMentor  = "mentor"
	// RoleObserver = "observer" // наблюдатель: только просмотр сводок и отчётов. Заготовка, пока выключена.
)

// Ответ о посещении.
const (
	AnsNone = ""
	AnsYes  = "yes"
	AnsNo   = "no"
)

// Mark — отметка одного участника о посещении занятия.
type Mark struct {
	Answer     string    `json:"answer"`
	At         time.Time `json:"at"`
	Reason     string    `json:"reason,omitempty"`
	ForceMajor bool      `json:"force_major,omitempty"` // изменено после 16:00
	Asks       int       `json:"asks"`                  // сколько раз отправлен вопрос
	LastAsk    time.Time `json:"last_ask"`
	FirstAsk   time.Time `json:"first_ask"`
	// SilenceNoted — второму участнику сообщено, что этот не ответил.
	SilenceNoted bool  `json:"silence_noted,omitempty"`
	MsgID        int64 `json:"msg_id,omitempty"` // сообщение с кнопками
	// MsgIDs — все сообщения с кнопками отметки (10:00 и повтор в 14:00): в 18:30 кнопки убираются из каждого.
	MsgIDs []int64 `json:"msg_ids,omitempty"`
	// Отложенное уведомление второму участнику об итоговом решении.
	NotifyAt       time.Time `json:"notify_at"`
	NotifiedAnswer string    `json:"notified_answer,omitempty"`
}

// HWTask — одно задание из ДЗ.
type HWTask struct {
	Text     string `json:"text"`
	Criteria string `json:"criteria"`
}

// HW — домашнее задание: одно или несколько заданий и общий срок.
type HW struct {
	Tasks []HWTask `json:"tasks"`
	Due   string   `json:"due"` // ГГГГ-ММ-ДД
}

// Addition — дополнение наставника к полю анкеты.
type Addition struct {
	Field string    `json:"field"`
	Text  string    `json:"text"`
	At    time.Time `json:"at"`
}

// Form — анкета о занятии.
type Form struct {
	Topic        string     `json:"topic"`
	Done         string     `json:"done"`
	Difficulties string     `json:"difficulties"`
	Plan         string     `json:"plan"`
	Grade        string     `json:"grade"`
	HW           *HW        `json:"hw,omitempty"` // nil — без ДЗ
	HWSet        bool       `json:"hw_set"`       // шаг ДЗ пройден
	Additions    []Addition `json:"additions,omitempty"`
	SubmittedAt  time.Time  `json:"submitted_at"`
	EditedAt     time.Time  `json:"edited_at"`
}

// Статус записи о занятии в репозитории.
const (
	RecNone      = ""
	RecSubmitted = "submitted" // анкета занятия отправлена
	RecHWOnly    = "hw_only"   // занятие отменено, ДЗ выдано
	RecRevoked   = "revoked"   // отозвано наставником
)

// Lesson — всё о занятии в один понедельник.
type Lesson struct {
	Date         string           `json:"date"` // ГГГГ-ММ-ДД
	Marks        map[string]*Mark `json:"marks"`
	DeadlineDone bool             `json:"deadline_done"`
	BriefSent    bool             `json:"brief_sent"`
	BriefAuto    bool             `json:"brief_auto,omitempty"` // сводка ушла в 17:00 без «Буду» наставника
	HWOffered    bool             `json:"hw_offered"`
	// Locked — 18:30: отметки о посещении зафиксированы окончательно и больше не меняются.
	Locked       bool      `json:"locked,omitempty"`
	FormAsked    bool      `json:"form_asked"`
	FormAskedAt  time.Time `json:"form_asked_at"`
	FormReminded bool      `json:"form_reminded"`
	MissingNoted bool      `json:"missing_noted"`
	// MissedNoted — бот не работал в этот понедельник; Денису и наставнику сообщено.
	MissedNoted bool `json:"missed_noted,omitempty"`
	// NotHeld — бот не работал, наставник подтвердил, что занятия не было.
	NotHeld bool `json:"not_held,omitempty"`
	// Skip — занятие пропущено по плану (команда Дениса /skip), причина.
	Skip          string    `json:"skip,omitempty"`
	BriefRetryAt  time.Time `json:"brief_retry_at"`
	BriefChecked  []string  `json:"brief_checked,omitempty"`
	ApprovalAsked bool      `json:"approval_asked,omitempty"`
	Record        string    `json:"record"`
	Form          Form      `json:"form"`
	ResultMsgID   int64     `json:"result_msg_id,omitempty"`
	// ResultMsgIDs — сообщения с кнопками «Дополнить / Отозвать»: когда срок правок истекает, кнопки убираются.
	ResultMsgIDs []int64 `json:"result_msg_ids,omitempty"`
	// Closed — срок правок истёк: запись окончательная, кнопки убраны.
	Closed bool `json:"closed,omitempty"`
}

func (l *Lesson) Mark(role string) *Mark {
	if l.Marks == nil {
		l.Marks = map[string]*Mark{}
	}
	m, ok := l.Marks[role]
	if !ok {
		m = &Mark{}
		l.Marks[role] = m
	}
	return m
}

// Cancelled — кто-то отказался.
func (l *Lesson) Cancelled() bool {
	return l.Mark(RoleStudent).Answer == AnsNo || l.Mark(RoleMentor).Answer == AnsNo
}

// NotHappened — занятия не было по любой причине: отказ, пропуск по плану, сбой бота.
func (l *Lesson) NotHappened() bool { return l.Cancelled() || l.NotHeld || l.Skip != "" }

// Asked — вопрос о посещении хотя бы раз ушёл хотя бы одному.
func (l *Lesson) Asked() bool {
	for _, m := range l.Marks {
		if m.Asks > 0 {
			return true
		}
	}
	return false
}

// Dialog — что бот ждёт от пользователя текстом или кнопкой.
type Dialog struct {
	Kind  string `json:"kind"` // reason, form, hwonly, add, revoke
	Date  string `json:"date"`
	Step  string `json:"step"`
	Field string `json:"field,omitempty"`
	Fix   bool   `json:"fix,omitempty"`  // правка одного поля из предпросмотра
	Note  string `json:"note,omitempty"` // имя из контакта при добавлении преподавателя
	Draft *Form  `json:"draft,omitempty"`
	// Choices — варианты темы, полученные при показе шага (чтобы кнопки не разошлись с текстом).
	Choices []string `json:"choices,omitempty"`
	// SkipUntil — после отказа в слишком длинном ответе: Telegram режет длинное сообщение на части,
	// и хвост приходит следом. Части до этого времени отбрасываются, чтобы хвост не стал ответом.
	SkipUntil time.Time `json:"skip_until,omitempty"`
}

// WriteOp — отложенная запись в репозиторий (последняя версия для пути побеждает).
type WriteOp struct {
	Path    string    `json:"path"`
	Content string    `json:"content"`
	Delete  bool      `json:"delete"`
	Message string    `json:"message"`
	Tries   int       `json:"tries"`
	Next    time.Time `json:"next"`
}

// State — всё состояние бота, хранится в одном JSON-файле.
type State struct {
	StudentChat int64  `json:"student_chat"`
	MentorID    int64  `json:"mentor_id"`
	MentorName  string `json:"mentor_name"`
	// MentorStarted — добавленный Денисом преподаватель нажал «Старт»: только после этого ему можно писать.
	MentorStarted bool                 `json:"mentor_started"`
	Lessons       map[string]*Lesson   `json:"lessons"`
	Dialogs       map[int64]*Dialog    `json:"dialogs"`
	Outbox        []*WriteOp           `json:"outbox"`
	UpdateOffset  int64                `json:"update_offset"`
	LastWrite     map[string]time.Time `json:"last_write"`
	Copies        bool                 `json:"copies"` // копии сводки и отчётов о ДЗ Денису
	HWReports     map[string]*HWReport `json:"hw_reports"`
	LastHWPoll    time.Time            `json:"last_hw_poll"`
	// Since — когда бот запущен впервые: пропущенные понедельники считаются только после этой даты.
	Since time.Time `json:"since"`
	// FirstLesson — дата первого занятия (ГГГГ-ММ-ДД): до неё бот по понедельникам молчит.
	FirstLesson   string               `json:"first_lesson"`
	MentorBlocked bool                 `json:"mentor_blocked,omitempty"`
	Approval      Approval             `json:"approval"`
	AlertAt       map[string]time.Time `json:"alert_at,omitempty"` // когда последний раз отправлено служебное предупреждение
	// JournalLocked — состояние восстановить не удалось: журнал посещений в репозитории не перезаписывается,
	// пока Денис не подтвердит командой /journal_ok.
	JournalLocked bool `json:"journal_locked,omitempty"`
	// LoadNote — что случилось при загрузке состояния (сообщается Денису при первом тике, не сохраняется).
	LoadNote string `json:"-"`
	// Running — бот работает; штатная остановка снимает отметку. Если при запуске она стоит — прошлый запуск
	// завершился аварийно (падение процесса, перезагрузка сервера), и Денис получает одно сообщение об этом.
	Running bool `json:"running,omitempty"`
	// savedAt — когда файл состояния последний раз записан на диск (время модификации при загрузке).
	savedAt time.Time
	path    string
	last    []byte
}

// Approval — утверждение программы наставником.
type Approval struct {
	Status string     `json:"status"` // "" — ждёт; approved — утверждена наставником; auto — по истечении срока
	At     time.Time  `json:"at"`
	By     string     `json:"by"`
	Edits  []Addition `json:"edits,omitempty"` // предложенные правки
}

// LoadState читает состояние. Повреждённый файл не останавливает бота: берётся резервная копия
// (предыдущее сохранение), а если и она испорчена — бот стартует с чистого листа и сообщает Денису.
func LoadState(path string) (*State, error) {
	s := &State{path: path}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		raw, err = os.ReadFile(path + ".bak") // сбой между двумя переименованиями при сохранении
		if err == nil {
			s.LoadNote = "Файл состояния отсутствовал — загружена резервная копия."
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if jerr := json.Unmarshal(raw, s); jerr != nil {
			broken := fmt.Sprintf("%s.broken-%d", path, time.Now().Unix())
			_ = os.WriteFile(broken, raw, 0o600)
			*s = State{path: path}
			if bak, berr := os.ReadFile(path + ".bak"); berr == nil && json.Unmarshal(bak, s) == nil {
				s.path = path
				s.LoadNote = "Файл состояния был повреждён — загружена резервная копия (последнее сохранение перед сбоем). " +
					"Повреждённый файл сохранён: " + broken
			} else {
				*s = State{path: path, JournalLocked: true}
				s.LoadNote = "Файл состояния и резервная копия повреждены — бот начал с чистого листа. Повреждённый файл: " + broken +
					". Добавь преподавателя заново: /mentor_add. Журнал посещений в репозитории не перезаписывается, " +
					"пока ты не отправишь /journal_ok."
			}
		}
	}
	s.path = path
	if fi, err := os.Stat(path); err == nil {
		s.savedAt = fi.ModTime()
	}
	if s.Lessons == nil {
		s.Lessons = map[string]*Lesson{}
	}
	if s.Dialogs == nil {
		s.Dialogs = map[int64]*Dialog{}
	}
	if s.AlertAt == nil {
		s.AlertAt = map[string]time.Time{}
	}
	return s, nil
}

// NewMemState — состояние без файла (браузерный эмулятор): ничего не сохраняется на диск.
func NewMemState() *State {
	return &State{Lessons: map[string]*Lesson{}, Dialogs: map[int64]*Dialog{}, AlertAt: map[string]time.Time{},
		HWReports: map[string]*HWReport{}}
}

// Save атомарно записывает состояние: временный файл + rename.
func (s *State) Save() error {
	if s.path == "" {
		return nil // состояние в памяти (эмулятор)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if string(raw) == string(s.last) {
		return nil // ничего не изменилось — диск не трогаем
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	// Предыдущее сохранение становится резервной копией.
	if err := os.Rename(s.path, s.path+".bak"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.last = raw
	return nil
}

func (s *State) Lesson(date string) *Lesson {
	l, ok := s.Lessons[date]
	if !ok {
		l = &Lesson{Date: date, Marks: map[string]*Mark{}}
		s.Lessons[date] = l
	}
	return l
}

// SortedDates — даты занятий по возрастанию.
func (s *State) SortedDates() []string {
	d := make([]string, 0, len(s.Lessons))
	for k := range s.Lessons {
		d = append(d, k)
	}
	sort.Strings(d)
	return d
}

// Enqueue ставит запись в очередь, заменяя старую запись того же пути.
func (s *State) Enqueue(op *WriteOp) {
	for i, o := range s.Outbox {
		if o.Path == op.Path {
			s.Outbox[i] = op
			return
		}
	}
	s.Outbox = append(s.Outbox, op)
}
