//go:build !js

package main

import (
	"bufio"
	"context"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // часовой пояс МСК встроен в бинарник: не зависит от системы
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// loadEnvFile — настройки из файла lessonbot.env рядом с программой или в текущей папке (для запуска на своём
// компьютере двойным щелчком). Переменные окружения важнее файла. На сервере настройки даёт systemd.
func loadEnvFile() string {
	var paths []string
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(exe), "lessonbot.env"))
	}
	paths = append(paths, "lessonbot.env")
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\uFEFF"))
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
			if ok && os.Getenv(k) == "" {
				os.Setenv(k, v)
			}
		}
		f.Close()
		return p
	}
	return ""
}

func main() {
	log.SetOutput(redactWriter{os.Stderr}) // токены не попадают даже в логи сервера
	if p := loadEnvFile(); p != "" {
		log.Printf("настройки из %s", p)
	}
	admin, err := strconv.ParseInt(os.Getenv("ADMIN_ID"), 10, 64)
	if err != nil || admin == 0 {
		fatal("ADMIN_ID не задан: твой Telegram ID (узнать у @userinfobot)")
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
		// Локальная проверка: папка вместо GitHub.
		LocalRepo: os.Getenv("LOCAL_REPO"),
	}
	if cfg.BotToken == "" {
		fatal("BOT_TOKEN не задан: токен бота от @BotFather")
	}
	if cfg.GitHubToken == "" && cfg.LocalRepo == "" {
		fatal("нужен GITHUB_TOKEN (работа с репозиторием) или LOCAL_REPO (папка для локальной проверки)")
	}
	registerSecret(cfg.BotToken)
	registerSecret(cfg.GitHubToken)
	if cfg.LocalRepo != "" {
		if err := os.MkdirAll(cfg.LocalRepo, 0o755); err != nil {
			fatal("папка LOCAL_REPO: " + err.Error())
		}
		log.Printf("ЛОКАЛЬНАЯ ПРОВЕРКА: файлы пишутся в папку %s, GitHub не используется", cfg.LocalRepo)
	}
	st, err := LoadState(cfg.StatePath)
	if err != nil {
		fatal("состояние " + cfg.StatePath + ": " + err.Error())
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	b := NewBot(cfg, st)
	// Внешний сторож: адрес проверки на healthchecks.io (или подобном сервисе); пусто — сторож не используется.
	if u := os.Getenv("HEALTHCHECK_URL"); u != "" {
		registerSecret(u)
		b.ping = newPinger(u)
		log.Print("внешний сторож включён: отметка раз в минуту")
	}
	// Ускоренное время для проверки: TEST_START — с какого момента (МСК), TEST_SPEED — во сколько раз быстрее.
	if start := os.Getenv("TEST_START"); start != "" {
		t0, err := time.ParseInLocation("2006-01-02 15:04", start, msk)
		if err != nil {
			fatal("TEST_START: нужен формат ГГГГ-ММ-ДД ЧЧ:ММ, например 2027-02-01 09:58")
		}
		speed, _ := strconv.ParseFloat(env("TEST_SPEED", "1"), 64)
		if speed < 1 {
			speed = 1
		}
		real0 := time.Now()
		b.now = func() time.Time { return t0.Add(time.Duration(float64(time.Since(real0)) * speed)) }
		b.cfg.TestClock = true
		b.cfg.PollTimeout = 1
		log.Printf("УСКОРЕННОЕ ВРЕМЯ: старт %s МСК, в %g раз быстрее (минута бота = %.1f с)", start, speed, 60/speed)
	}
	log.Printf("lessonbot запущен. Остановить — Ctrl+C")
	b.Run(ctx)
	if err := st.Save(); err != nil {
		log.Printf("save state: %v", err)
	}
	log.Print("lessonbot остановлен")
}

// fatal — понятная ошибка; на Windows окно не закрывается сразу, чтобы её можно было прочитать.
func fatal(msg string) {
	log.Print("ОШИБКА: " + msg)
	if os.Getenv("OS") == "Windows_NT" {
		log.Print("Нажмите Enter, чтобы закрыть окно.")
		bufio.NewReader(os.Stdin).ReadString('\n')
	}
	os.Exit(1)
}
