//go:build !js

package main

import (
	"context"
	"log"
	"net/http"
	"time"
)

// Настоящие подключения: Telegram Bot API и GitHub (или папка на диске).

func newMessenger(cfg Config) Messenger { return NewTelegram(cfg.TelegramAPI, cfg.BotToken) }

// newPinger — запрос на адрес внешнего сторожа (healthchecks.io и подобные). Ошибка только пишется в лог:
// сам сторож и заметит, что отметок нет.
func newPinger(url string) func(context.Context) {
	client := &http.Client{Timeout: 10 * time.Second}
	return func(ctx context.Context) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			log.Printf("сторож: %v", redact(err.Error()))
			return
		}
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("сторож: %v", redact(err.Error()))
			}
			return
		}
		resp.Body.Close()
	}
}

func newStore(cfg Config) Store {
	if cfg.LocalRepo != "" {
		return LocalStore{Root: cfg.LocalRepo}
	}
	return NewGitHub(cfg.GitHubAPI, cfg.Repo, cfg.Branch, cfg.GitHubToken)
}
