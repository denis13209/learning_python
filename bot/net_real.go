//go:build !js

package main

// Настоящие подключения: Telegram Bot API и GitHub (или папка на диске).

func newMessenger(cfg Config) Messenger { return NewTelegram(cfg.TelegramAPI, cfg.BotToken) }

func newStore(cfg Config) Store {
	if cfg.LocalRepo != "" {
		return LocalStore{Root: cfg.LocalRepo}
	}
	return NewGitHub(cfg.GitHubAPI, cfg.Repo, cfg.Branch, cfg.GitHubToken)
}
