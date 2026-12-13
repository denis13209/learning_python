package main

import (
	"io"
	"strings"
	"sync"
)

// Секреты (токены бота и GitHub) никогда не попадают ни в сообщения, ни в логи, ни в репозиторий:
// всё, что бот пишет наружу, проходит через redact.

var (
	secretsMu sync.RWMutex
	secrets   []string
)

// registerSecret — запомнить секрет. Короче 8 символов — не секрет (защита от случайной порчи текста).
func registerSecret(s string) {
	if len(s) < 8 {
		return
	}
	secretsMu.Lock()
	defer secretsMu.Unlock()
	for _, x := range secrets {
		if x == s {
			return
		}
	}
	secrets = append(secrets, s)
}

// redact заменяет все известные секреты на ***.
func redact(s string) string {
	secretsMu.RLock()
	defer secretsMu.RUnlock()
	for _, x := range secrets {
		s = strings.ReplaceAll(s, x, "***")
	}
	return s
}

// redactWriter — обёртка для логов: Go печатает URL запроса в ошибках сети, а в URL Telegram есть токен бота.
type redactWriter struct{ w io.Writer }

func (r redactWriter) Write(p []byte) (int, error) {
	if _, err := r.w.Write([]byte(redact(string(p)))); err != nil {
		return 0, err
	}
	return len(p), nil
}
