package main

// Скорость бота без сети: сколько занимает обработка нажатия, текста и плановой проверки,
// когда в состоянии уже год занятий.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type memRig struct {
	b    *Bot
	chat *MemChat
	repo *MemStore
	now  time.Time
}

func newMemRig(tb testing.TB) *memRig {
	st, _ := LoadState(filepath.Join(tb.TempDir(), "state.json"))
	st.MentorID, st.MentorName, st.MentorStarted = mentor, "Иван Петров", true
	st.Approval = Approval{Status: ApprovedByMentor, By: "Иван Петров"}
	b := NewBot(Config{AdminID: denis, FirstLesson: "2027-02-01", ApprovalDeadline: "2027-02-10"}, st)
	r := &memRig{b: b, chat: &MemChat{}, repo: &MemStore{Files: map[string]string{}}}
	for _, f := range []string{"ai/STATE.md", "PROGRESS.md"} {
		raw, _ := os.ReadFile(filepath.Join("..", f))
		r.repo.Files[f] = string(raw)
	}
	b.tg, b.gh = r.chat, r.repo
	b.now = func() time.Time { return r.now }
	return r
}

func (r *memRig) at(t time.Time) { r.now = t; r.b.Tick(context.Background()) }
func (r *memRig) click(from int64, data string) {
	r.b.Handle(context.Background(), r.chat.Click(from, 1, data, data))
}
func (r *memRig) say(from int64, text string) {
	r.b.Handle(context.Background(), r.chat.Text(from, text, 0))
}

// year — 52 занятия: отметки, сводка, анкета с ДЗ, дополнение.
func (r *memRig) year() {
	start := time.Date(2027, 2, 1, 0, 0, 0, 0, msk)
	for w := 0; w < 52; w++ {
		day := start.AddDate(0, 0, 7*w)
		date := day.Format("2006-01-02")
		r.repo.Files["mentor/briefs/"+date+".md"] = "# Сводка\n\n**Коротко:** неделя по плану"
		r.at(day.Add(10 * time.Hour))
		r.click(denis, "att:"+date+":yes")
		r.click(mentor, "att:"+date+":yes")
		r.at(day.Add(18*time.Hour + 55*time.Minute))
		r.click(mentor, "form:"+date+":start")
		r.click(mentor, "f:t:0")
		r.say(mentor, "прошли тему, решили задачи")
		r.click(mentor, "f:p:nodiff")
		r.click(mentor, "f:p:ai")
		r.click(mentor, "f:p:g1")
		r.say(mentor, "задание на неделю")
		r.click(mentor, "f:p:asis")
		r.click(mentor, "f:nomore")
		r.click(mentor, "f:v:"+day.AddDate(0, 0, 7).Format("2006-01-02"))
		r.click(mentor, "f:send")
		r.at(day.Add(19*time.Hour + 30*time.Minute))
	}
}

func TestYearInMemoryIsFast(t *testing.T) {
	r := newMemRig(t)
	t0 := time.Now()
	r.year()
	took := time.Since(t0)
	if n := len(r.b.records()); n != 52 {
		t.Fatalf("записано анкет %d из 52", n)
	}
	t.Logf("год занятий (52 понедельника, %d событий в чатах) — %v", len(r.chat.Log), took)
	if took > 10*time.Second {
		t.Fatalf("слишком медленно: %v", took)
	}
}

func BenchmarkClickAttendance(b *testing.B) {
	r := newMemRig(b)
	r.year()
	day := time.Date(2028, 2, 7, 10, 0, 0, 0, msk)
	r.at(day)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ans := "yes"
		if i%2 == 1 {
			ans = "no"
		}
		r.b.hits = nil // без ограничения частоты: меряем саму обработку
		r.now = day.Add(time.Duration(i) * 10 * time.Second)
		r.click(denis, "att:2028-02-07:"+ans)
	}
}

func BenchmarkTickIdle(b *testing.B) {
	r := newMemRig(b)
	r.year()
	r.now = time.Date(2028, 2, 9, 12, 0, 0, 0, msk)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.b.Tick(context.Background())
	}
}

func BenchmarkFormText(b *testing.B) {
	r := newMemRig(b)
	r.year()
	r.at(time.Date(2028, 2, 7, 18, 55, 0, 0, msk))
	r.click(mentor, "form:2028-02-07:start")
	r.click(mentor, "f:t:0")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.b.hits = nil
		r.b.st.Dialogs[mentor].Step = "done"
		r.say(mentor, "прошли тему")
	}
}

func TestPollTimeoutAlignsToMinute(t *testing.T) {
	cases := map[int]int{0: 20, 30: 20, 40: 20, 41: 19, 55: 5, 59: 1}
	for sec, want := range cases {
		if got := pollTimeout(time.Date(2027, 2, 1, 9, 59, sec, 0, msk), 0); got != want {
			t.Errorf("секунда %d: ждать %d, а не %d", sec, want, got)
		}
	}
	if pollTimeout(time.Now(), 1) != 1 {
		t.Error("фиксированный таймаут (ускоренное время) не меняется")
	}
}
