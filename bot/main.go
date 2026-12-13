package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	_ "time/tzdata" // часовой пояс МСК встроен в бинарник: не зависит от системы
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	log.SetOutput(redactWriter{os.Stderr}) // токены не попадают даже в логи сервера
	admin, err := strconv.ParseInt(os.Getenv("ADMIN_ID"), 10, 64)
	if err != nil || admin == 0 {
		log.Fatal("ADMIN_ID не задан: Telegram ID Дениса")
	}
	cfg := Config{
		TelegramAPI: env("TELEGRAM_API", "https://api.telegram.org"),
		BotToken:    os.Getenv("BOT_TOKEN"),
		AdminID:     admin,
		GitHubAPI:   env("GITHUB_API", "https://api.github.com"),
		GitHubToken: os.Getenv("GITHUB_TOKEN"),
		Repo:        env("GITHUB_REPO", "denis13209/learning_python"),
		Branch:      env("GITHUB_BRANCH", "main"),
		StatePath:   env("STATE_PATH", "/var/lib/lessonbot/state.json"),
		// Дата первого занятия и срок утверждения программы.
		FirstLesson:      env("FIRST_LESSON", "2027-02-01"),
		ApprovalDeadline: env("APPROVAL_DEADLINE", "2027-02-10"),
	}
	if cfg.BotToken == "" || cfg.GitHubToken == "" {
		log.Fatal("BOT_TOKEN и GITHUB_TOKEN обязательны")
	}
	registerSecret(cfg.BotToken)
	registerSecret(cfg.GitHubToken)
	st, err := LoadState(cfg.StatePath)
	if err != nil {
		log.Fatalf("состояние %s: %v", cfg.StatePath, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Printf("lessonbot запущен: репозиторий %s", cfg.Repo)
	NewBot(cfg, st).Run(ctx)
	if err := st.Save(); err != nil {
		log.Printf("save state: %v", err)
	}
	log.Print("lessonbot остановлен")
}
