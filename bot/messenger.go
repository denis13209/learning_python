package main

import (
	"context"
	"time"
)

// Messenger — всё, что бот делает с Telegram. Настоящая реализация — Telegram (Bot API по HTTPS);
// в браузерном эмуляторе — чаты в памяти страницы.
type Messenger interface {
	Send(ctx context.Context, chat int64, text string, kb Keyboard) (int64, error)
	SendHTML(ctx context.Context, chat int64, html string, kb Keyboard) (int64, error)
	SendReply(ctx context.Context, chat int64, text string, replyMarkup map[string]any) (int64, error)
	SendDocument(ctx context.Context, chat int64, name string, data []byte, caption string) error
	Edit(ctx context.Context, chat, msg int64, text string, kb Keyboard) error
	EditMarkup(ctx context.Context, chat, msg int64) error
	Answer(ctx context.Context, callbackID, text string) error
	SetCommands(ctx context.Context, chat int64, cmds [][2]string) error
	Username(ctx context.Context) string
	Updates(ctx context.Context, offset int64, timeout int) ([]Update, error)
}

// pollTimeout — сколько секунд ждать новых сообщений от Telegram. Ответ на нажатие приходит сразу
// (длинный опрос возвращается, как только есть событие), а расписание проверяется в начале каждой минуты:
// событие «в 10:00» срабатывает в 10:00:00–10:00:01, а не через 20 секунд.
func pollTimeout(now time.Time, fixed int) int {
	if fixed > 0 {
		return fixed
	}
	left := 60 - now.Second()
	if left > 20 {
		left = 20
	}
	if left < 1 {
		left = 1
	}
	return left
}
