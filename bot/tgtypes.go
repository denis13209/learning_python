package main

// Типы данных Telegram Bot API, которыми пользуется бот.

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
