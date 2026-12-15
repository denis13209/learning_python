package main

import (
	"bytes"
	"context"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Аварийный перезапуск: одно сообщение Денису; штатный перезапуск — ни одного.
func TestCrashRestartNotifiesDenisOnce(t *testing.T) {
	r := newRig(t)
	r.b.st.Running = true // прошлый запуск не снял отметку — процесс упал
	r.b.startup()
	r.later(time.Minute)
	crash := 0
	for _, m := range r.tg.to(denis) {
		if strings.Contains(m.Text, "перезапущен после сбоя") {
			crash++
		}
	}
	if crash != 1 {
		t.Fatalf("сообщений о сбое: %d, ждали 1", crash)
	}
	for _, m := range r.tg.to(mentor) {
		if strings.Contains(m.Text, "перезапущен") {
			t.Fatal("о сбое узнал преподаватель — это дело владельца")
		}
	}
	if !r.b.st.Running {
		t.Fatal("после запуска отметка «работает» должна стоять")
	}
	r.b.shutdown()
	if r.b.st.Running {
		t.Fatal("штатная остановка должна снять отметку")
	}
	r.b.startup()
	r.later(time.Minute)
	n := 0
	for _, m := range r.tg.to(denis) {
		if strings.Contains(m.Text, "перезапущен после сбоя") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("после штатного перезапуска пришло лишнее сообщение о сбое (всего %d)", n)
	}
}

// Пульс для внешнего сторожа — не чаще раза в минуту и только из главного цикла.
func TestHeartbeatOncePerMinute(t *testing.T) {
	r := newRig(t)
	var n atomic.Int32
	done := make(chan struct{}, 10)
	r.b.ping = func(context.Context) { n.Add(1); done <- struct{}{} }
	ctx := context.Background()
	r.b.heartbeat(ctx)
	r.b.heartbeat(ctx)
	<-done
	if n.Load() != 1 {
		t.Fatalf("за одну минуту отметок %d, ждали 1", n.Load())
	}
	r.b.lastPing = time.Now().Add(-61 * time.Second)
	r.b.heartbeat(ctx)
	<-done
	if n.Load() != 2 {
		t.Fatalf("через минуту отметок %d, ждали 2", n.Load())
	}
}

// Адрес сторожа — секрет: в лог он не попадает даже при ошибке соединения.
func TestHeartbeatURLNeverLogged(t *testing.T) {
	url := "http://127.0.0.1:1/ping/5f1c9e2a-secret-uuid-7d41"
	registerSecret(url)
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	newPinger(url)(context.Background())
	if strings.Contains(buf.String(), "5f1c9e2a") {
		t.Fatalf("адрес сторожа попал в лог: %s", buf.String())
	}
	if !strings.Contains(buf.String(), "сторож") {
		t.Fatalf("ошибка соединения не записана: %q", buf.String())
	}
}
