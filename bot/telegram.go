package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"strconv"
	"time"
)

// Telegram — минимальный клиент Bot API: только то, что нужно боту.
type Telegram struct {
	base   string // https://api.telegram.org/bot<token>
	client *http.Client
}

func NewTelegram(apiURL, token string) *Telegram {
	return &Telegram{base: apiURL + "/bot" + token, client: &http.Client{Timeout: 70 * time.Second}}
}

type Button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}

type Keyboard [][]Button

type tgUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

type tgUsersShared struct {
	RequestID int64    `json:"request_id"`
	Users     []tgUser `json:"users"`
}

// tgContact — контакт, который Денис отправил боту (скрепка → Контакт). user_id есть, если у контакта есть Telegram.
type tgContact struct {
	UserID    int64  `json:"user_id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type tgChat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // private, group, supergroup, channel
}

type tgMessage struct {
	MessageID int64      `json:"message_id"`
	From      *tgUser    `json:"from"`
	Chat      tgChat     `json:"chat"`
	Date      int64      `json:"date"` // время отправки по часам Telegram (Unix)
	Text      string     `json:"text"`
	Contact   *tgContact `json:"contact"`
	// UsersShared — пользователь, выбранный кнопкой «Выбрать преподавателя» (список чатов и контактов Telegram).
	UsersShared *tgUsersShared `json:"users_shared"`
}

type tgCallback struct {
	ID      string     `json:"id"`
	From    tgUser     `json:"from"`
	Message *tgMessage `json:"message"`
	Data    string     `json:"data"`
}

type Update struct {
	UpdateID int64       `json:"update_id"`
	Message  *tgMessage  `json:"message"`
	Callback *tgCallback `json:"callback_query"`
}

type apiResp struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Description string          `json:"description"`
}

func (t *Telegram) call(ctx context.Context, method string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+"/"+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		// Ошибка сети содержит URL, а в URL — токен бота: наружу уходит только текст без токена.
		return fmt.Errorf("telegram %s: %s", method, redact(err.Error()))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	var r apiResp
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("telegram %s: HTTP %d: %w", method, resp.StatusCode, err)
	}
	if !r.OK {
		return fmt.Errorf("telegram %s: %s", method, r.Description)
	}
	if out != nil {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

func markup(kb Keyboard) any {
	if kb == nil {
		return map[string]any{"inline_keyboard": [][]Button{}}
	}
	return map[string]any{"inline_keyboard": kb}
}

// Send отправляет сообщение и возвращает его ID.
func (t *Telegram) Send(ctx context.Context, chat int64, text string, kb Keyboard) (int64, error) {
	p := map[string]any{"chat_id": chat, "text": text, "disable_web_page_preview": true}
	if kb != nil {
		p["reply_markup"] = markup(kb)
	}
	var m tgMessage
	err := t.call(ctx, "sendMessage", p, &m)
	return m.MessageID, err
}

// SendReply — сообщение с клавиатурой под полем ввода (reply keyboard) или командой убрать её.
func (t *Telegram) SendReply(ctx context.Context, chat int64, text string, replyMarkup map[string]any) (int64, error) {
	var m tgMessage
	err := t.call(ctx, "sendMessage", map[string]any{"chat_id": chat, "text": text, "reply_markup": replyMarkup}, &m)
	return m.MessageID, err
}

// EditMarkup — убрать кнопки под сообщением, не трогая текст.
func (t *Telegram) EditMarkup(ctx context.Context, chat, msg int64) error {
	return t.call(ctx, "editMessageReplyMarkup", map[string]any{"chat_id": chat, "message_id": msg,
		"reply_markup": map[string]any{"inline_keyboard": [][]any{}}}, nil)
}

// SetCommands — меню команд для одного чата (посторонним меню не показывается).
func (t *Telegram) SetCommands(ctx context.Context, chat int64, cmds [][2]string) error {
	var list []map[string]string
	for _, c := range cmds {
		list = append(list, map[string]string{"command": c[0], "description": c[1]})
	}
	return t.call(ctx, "setMyCommands", map[string]any{"commands": list,
		"scope": map[string]any{"type": "chat", "chat_id": chat}}, nil)
}

// SendHTML — сообщение с разметкой HTML (жирный, код). Текст должен быть уже экранирован.
func (t *Telegram) SendHTML(ctx context.Context, chat int64, html string, kb Keyboard) (int64, error) {
	p := map[string]any{"chat_id": chat, "text": html, "parse_mode": "HTML", "disable_web_page_preview": true}
	if kb != nil {
		p["reply_markup"] = markup(kb)
	}
	var m tgMessage
	err := t.call(ctx, "sendMessage", p, &m)
	return m.MessageID, err
}

// SendDocument отправляет файл (например, длинный код, который не помещается в сообщение).
func (t *Telegram) SendDocument(ctx context.Context, chat int64, name string, data []byte, caption string) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("chat_id", strconv.FormatInt(chat, 10))
	_ = w.WriteField("caption", caption)
	fw, err := w.CreateFormFile("document", name)
	if err != nil {
		return err
	}
	if _, err := fw.Write(data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+"/sendDocument", &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram sendDocument: %s", redact(err.Error()))
	}
	defer resp.Body.Close()
	var r apiResp
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return err
	}
	if !r.OK {
		return fmt.Errorf("telegram sendDocument: %s", r.Description)
	}
	return nil
}

// Edit меняет текст и кнопки ранее отправленного сообщения.
func (t *Telegram) Edit(ctx context.Context, chat, msg int64, text string, kb Keyboard) error {
	p := map[string]any{"chat_id": chat, "message_id": msg, "text": text, "disable_web_page_preview": true,
		"reply_markup": markup(kb)}
	return t.call(ctx, "editMessageText", p, nil)
}

// Username — имя бота (для ссылки t.me/имя), ошибка — пустая строка.
func (t *Telegram) Username(ctx context.Context) string {
	var me tgUser
	if err := t.call(ctx, "getMe", map[string]any{}, &me); err != nil {
		log.Printf("getMe: %v", err)
		return ""
	}
	return me.Username
}

func (t *Telegram) Answer(ctx context.Context, callbackID, text string) error {
	return t.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": callbackID, "text": text}, nil)
}

func (t *Telegram) Updates(ctx context.Context, offset int64, timeout int) ([]Update, error) {
	var u []Update
	err := t.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": timeout,
		"allowed_updates": []string{"message", "callback_query"}}, &u)
	return u, err
}
