//go:build js && wasm

package main

// Браузерный эмулятор: настоящий код бота, Telegram и репозиторий — в памяти страницы.
// Страница вызывает window.lessonbot.*; часы бота двигает сама страница.

import (
	"context"
	"encoding/json"
	"syscall/js"
	"time"
	_ "time/tzdata" // часовой пояс МСК встроен: в браузере системных поясов нет
)

const (
	emuDenis   int64 = 111
	emuMentor  int64 = 222
	emuStrange int64 = 333
)

var (
	emu     *Bot
	emuChat *MemChat
	emuRepo *MemStore
	emuNow  time.Time
)

func emuReset(files map[string]string) {
	emuChat = &MemChat{Blocks: map[int64]bool{}}
	emuRepo = &MemStore{Files: files}
	emu = NewBot(Config{AdminID: emuDenis, FirstLesson: "2027-02-01", ApprovalDeadline: "2027-02-10",
		Repo: "denis13209/learning_python", Branch: "main"}, NewMemState())
	emu.tg, emu.gh = emuChat, emuRepo
	emuNow = time.Date(2027, 1, 31, 20, 0, 0, 0, msk)
	emu.now = func() time.Time { return emuNow }
	emu.cfg.TestClock = true
}

func run(u Update) {
	emu.hits = nil // в эмуляторе ограничение частоты нажатий не мешает проверке
	emu.Handle(context.Background(), u)
}

// advance — перевести часы бота вперёд, проверяя расписание каждую минуту, как настоящий бот.
func advance(to time.Time) {
	if to.Before(emuNow) {
		return
	}
	for emuNow.Before(to) {
		step := time.Minute
		if to.Sub(emuNow) > 36*time.Hour {
			step = 5 * time.Minute
		}
		emuNow = emuNow.Add(step)
		if emuNow.After(to) {
			emuNow = to
		}
		emu.Tick(context.Background())
	}
}

func jsonStr(v any) js.Value {
	raw, _ := json.Marshal(v)
	return js.ValueOf(string(raw))
}

func main() {
	api := js.Global().Get("Object").New()
	api.Set("reset", js.FuncOf(func(_ js.Value, a []js.Value) any {
		files := map[string]string{}
		_ = json.Unmarshal([]byte(a[0].String()), &files)
		emuReset(files)
		emu.Tick(context.Background())
		return nil
	}))
	api.Set("say", js.FuncOf(func(_ js.Value, a []js.Value) any {
		run(emuChat.Text(int64(a[0].Int()), a[1].String(), emuNow.Unix()))
		return nil
	}))
	api.Set("click", js.FuncOf(func(_ js.Value, a []js.Value) any {
		run(emuChat.Click(int64(a[0].Int()), int64(a[1].Int()), a[2].String(), a[3].String()))
		return nil
	}))
	api.Set("pick", js.FuncOf(func(_ js.Value, a []js.Value) any {
		run(emuChat.Pick(emuDenis, int64(a[0].Int()), a[1].String(), a[2].String(), a[3].String()))
		return nil
	}))
	api.Set("advanceTo", js.FuncOf(func(_ js.Value, a []js.Value) any {
		t, err := time.ParseInLocation("2006-01-02 15:04", a[0].String(), msk)
		if err == nil {
			advance(t)
		}
		return nil
	}))
	api.Set("advanceMinutes", js.FuncOf(func(_ js.Value, a []js.Value) any {
		advance(emuNow.Add(time.Duration(a[0].Int()) * time.Minute))
		return nil
	}))
	api.Set("now", js.FuncOf(func(js.Value, []js.Value) any { return emuNow.Format("2006-01-02 15:04") }))
	api.Set("log", js.FuncOf(func(_ js.Value, a []js.Value) any {
		from := a[0].Int()
		emuChat.mu.Lock()
		defer emuChat.mu.Unlock()
		if from > len(emuChat.Log) {
			from = len(emuChat.Log)
		}
		return jsonStr(emuChat.Log[from:])
	}))
	api.Set("files", js.FuncOf(func(js.Value, []js.Value) any {
		emu.flush(context.Background())
		emuRepo.mu.Lock()
		defer emuRepo.mu.Unlock()
		return jsonStr(emuRepo.Files)
	}))
	api.Set("putFile", js.FuncOf(func(_ js.Value, a []js.Value) any {
		emuRepo.Put(context.Background(), a[0].String(), a[1].String(), "")
		return nil
	}))
	api.Set("block", js.FuncOf(func(_ js.Value, a []js.Value) any {
		emuChat.mu.Lock()
		emuChat.Blocks[int64(a[0].Int())] = a[1].Bool()
		emuChat.mu.Unlock()
		return nil
	}))
	api.Set("status", js.FuncOf(func(js.Value, []js.Value) any {
		s := map[string]any{"now": emuNow.Format("2006-01-02 15:04"), "weekday": int(emuNow.Weekday()),
			"mentor": emu.st.MentorName, "mentorStarted": emu.st.MentorStarted, "approval": emu.approvalLine(),
			"outbox": len(emu.st.Outbox)}
		var lessons []map[string]any
		for _, d := range emu.st.SortedDates() {
			l := emu.st.Lessons[d]
			lessons = append(lessons, map[string]any{"date": d, "outcome": Outcome(l), "record": l.Record,
				"hw": l.Form.HW})
		}
		s["lessons"] = lessons
		return jsonStr(s)
	}))
	js.Global().Set("lessonbot", api)
	js.Global().Call("lessonbotReady")
	select {}
}
