package main

import (
	"context"
	"sync"
	"time"
)

// MemChat — Telegram в памяти: для браузерного эмулятора и замеров скорости без сети.
// Все сообщения бота складываются в Log; действия людей подаются через Push*.
type MemChat struct {
	mu     sync.Mutex
	next   int64
	upd    int64
	queue  []Update
	Log    []ChatEvent
	Blocks map[int64]bool // чаты, заблокировавшие бота
}

// ChatEvent — что видно в чате: сообщение бота, его правка, файл, действие человека.
type ChatEvent struct {
	Chat    int64      `json:"chat"`
	ID      int64      `json:"id"`
	Kind    string     `json:"kind"` // bot, edit, markup_removed, doc, user_text, user_button, user_pick, answer
	Text    string     `json:"text"`
	HTML    bool       `json:"html,omitempty"`
	Buttons [][]Button `json:"buttons,omitempty"`
	Reply   []string   `json:"reply,omitempty"`
	File    string     `json:"file,omitempty"`
	Data    string     `json:"data,omitempty"`
}

func (m *MemChat) add(e ChatEvent) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Blocks[e.Chat] && (e.Kind == "bot" || e.Kind == "doc") {
		return -1
	}
	m.next++
	if e.ID == 0 {
		e.ID = m.next
	}
	m.Log = append(m.Log, e)
	return e.ID
}

type forbidden struct{}

func (forbidden) Error() string { return "Forbidden: bot was blocked by the user" }

func (m *MemChat) Send(_ context.Context, chat int64, text string, kb Keyboard) (int64, error) {
	if id := m.add(ChatEvent{Chat: chat, Kind: "bot", Text: text, Buttons: kb}); id > 0 {
		return id, nil
	}
	return 0, forbidden{}
}

func (m *MemChat) SendHTML(_ context.Context, chat int64, html string, kb Keyboard) (int64, error) {
	if id := m.add(ChatEvent{Chat: chat, Kind: "bot", Text: html, HTML: true, Buttons: kb}); id > 0 {
		return id, nil
	}
	return 0, forbidden{}
}

func (m *MemChat) SendReply(_ context.Context, chat int64, text string, rm map[string]any) (int64, error) {
	var reply []string
	if kb, ok := rm["keyboard"].([][]map[string]any); ok {
		for _, row := range kb {
			for _, k := range row {
				if t, ok := k["text"].(string); ok {
					reply = append(reply, t)
				}
			}
		}
	}
	data := ""
	if rm["remove_keyboard"] == true {
		data = "remove_keyboard"
	}
	return m.add(ChatEvent{Chat: chat, Kind: "bot", Text: text, Reply: reply, Data: data}), nil
}

func (m *MemChat) SendDocument(_ context.Context, chat int64, name string, data []byte, caption string) error {
	m.add(ChatEvent{Chat: chat, Kind: "doc", Text: caption + "\n\n" + string(data), File: name})
	return nil
}

func (m *MemChat) Edit(_ context.Context, chat, msg int64, text string, kb Keyboard) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Log = append(m.Log, ChatEvent{Chat: chat, ID: msg, Kind: "edit", Text: text, Buttons: kb})
	return nil
}

func (m *MemChat) EditMarkup(_ context.Context, chat, msg int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Log = append(m.Log, ChatEvent{Chat: chat, ID: msg, Kind: "markup_removed"})
	return nil
}

func (m *MemChat) Answer(context.Context, string, string) error          { return nil }
func (m *MemChat) SetCommands(context.Context, int64, [][2]string) error { return nil }
func (m *MemChat) Username(context.Context) string                       { return "lessons_denis_bot" }
func (m *MemChat) Updates(context.Context, int64, int) ([]Update, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.queue
	m.queue = nil
	return u, nil
}

// NextUpdate — номер для нового события от человека.
func (m *MemChat) NextUpdate() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.upd++
	return m.upd
}

// Text — человек написал боту (событие сразу попадает в журнал чата).
func (m *MemChat) Text(from int64, text string, unix int64) Update {
	m.add(ChatEvent{Chat: from, Kind: "user_text", Text: text})
	msg := &tgMessage{From: &tgUser{ID: from, FirstName: "Пользователь"}, Text: text, Date: unix}
	msg.Chat = tgChat{ID: from, Type: "private"}
	return Update{UpdateID: m.NextUpdate(), Message: msg}
}

// Click — человек нажал кнопку с данными data под сообщением msgID.
func (m *MemChat) Click(from, msgID int64, data, label string) Update {
	m.add(ChatEvent{Chat: from, Kind: "user_button", Text: label, Data: data})
	return Update{UpdateID: m.NextUpdate(), Callback: &tgCallback{ID: "cb", From: tgUser{ID: from}, Data: data,
		Message: &tgMessage{MessageID: msgID, Chat: tgChat{ID: from, Type: "private"}}}}
}

// Pick — Денис выбрал пользователя кнопкой «Выбрать преподавателя».
func (m *MemChat) Pick(from, user int64, first, last, username string) Update {
	m.add(ChatEvent{Chat: from, Kind: "user_pick", Text: first + " " + last})
	msg := &tgMessage{From: &tgUser{ID: from}, UsersShared: &tgUsersShared{RequestID: 1,
		Users: []tgUser{{ID: user, FirstName: first, LastName: last, Username: username}}}}
	msg.Chat = tgChat{ID: from, Type: "private"}
	return Update{UpdateID: m.NextUpdate(), Message: msg}
}

// MemStore — репозиторий в памяти.
type MemStore struct {
	mu    sync.Mutex
	Files map[string]string
}

func (s *MemStore) Get(_ context.Context, p string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.Files[p]
	if !ok {
		return "", "", errNotFound
	}
	return c, "", nil
}

func (s *MemStore) List(_ context.Context, p string) ([]ghEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]string{}
	prefix := p + "/"
	for f := range s.Files {
		if len(f) > len(prefix) && f[:len(prefix)] == prefix {
			rest := f[len(prefix):]
			name, sub := rest, "file"
			for i := 0; i < len(rest); i++ {
				if rest[i] == '/' {
					name, sub = rest[:i], "dir"
					break
				}
			}
			seen[name] = sub
		}
	}
	if len(seen) == 0 {
		return nil, errNotFound
	}
	var out []ghEntry
	for n, t := range seen {
		out = append(out, ghEntry{Name: n, Type: t})
	}
	return out, nil
}

func (s *MemStore) Put(_ context.Context, p, content, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Files[p] = content
	return nil
}

func (s *MemStore) Delete(_ context.Context, p, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.Files, p)
	return nil
}

func (s *MemStore) ExpiresAt() time.Time { return time.Time{} }
