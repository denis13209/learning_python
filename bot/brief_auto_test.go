package main

// v3.11, пункт 1: сводка в 17:00 без «Буду» и сообщение Денису о позднем «Буду» наставника.

import (
	"strings"
	"testing"
	"time"
)

func (r *rig) until(day int, hhmm string) {
	t, _ := time.ParseInLocation("2006-01-02 15:04", "2027-02-0"+string(rune('0'+day))+" "+hhmm, msk)
	for r.now.Before(t) {
		r.later(time.Minute)
	}
}

func briefsTo(r *rig, chat int64) int {
	n := 0
	for _, m := range r.tg.to(chat) {
		if strings.Contains(m.Text, "К занятию 2027-02-01") {
			n++
		}
	}
	return n
}

func TestBriefAutoAt17WhenMentorSilent(t *testing.T) {
	r := newRig(t)
	r.gh.files["mentor/briefs/2027-02-01.md"] = "# К занятию 2027-02-01\n\n**Коротко:** всё по плану\n"
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.until(1, "16:59")
	if briefsTo(r, mentor) != 0 {
		t.Fatal("до 17:00 без «Буду» сводка не уходит")
	}
	r.later(time.Minute) // 17:00
	if briefsTo(r, mentor) != 1 {
		t.Fatalf("в 17:00 сводка должна уйти сама: наставник молчит, занятие не отменено")
	}
	r.click(mentor, "att:2027-02-01:yes") // позднее «Буду» — сводка не повторяется
	r.until(1, "18:10")
	if briefsTo(r, mentor) != 1 {
		t.Fatalf("сводка уходит один раз, пришло %d", briefsTo(r, mentor))
	}
}

func TestBriefAutoNotWhenCancelled(t *testing.T) {
	for _, who := range []int64{denis, mentor} {
		r := newRig(t)
		r.at(1, "10:00")
		r.click(who, "att:2027-02-01:no")
		r.say(who, "заболел")
		r.until(1, "18:00")
		if briefsTo(r, mentor) != 0 {
			t.Fatalf("занятие отменено (%d нажал «Не буду») — сводка в 17:00 не уходит", who)
		}
	}
}

func TestBriefAutoNotDuplicatedAfterYes(t *testing.T) {
	r := newRig(t)
	r.gh.files["mentor/briefs/2027-02-01.md"] = "# К занятию 2027-02-01\n\n**Коротко:** всё по плану\n"
	r.at(1, "10:00")
	r.click(mentor, "att:2027-02-01:yes")
	r.until(1, "17:30")
	if briefsTo(r, mentor) != 1 {
		t.Fatalf("после «Буду» в 10:00 сводка одна, в 17:00 не повторяется: %d", briefsTo(r, mentor))
	}
}

func TestBriefAutoFileAppearsLater(t *testing.T) {
	r := newRig(t)
	delete(r.gh.files, "mentor/briefs/2027-02-01.md")
	r.at(1, "10:00")
	r.until(1, "17:00")
	contains(t, r.tg.to(mentor)[len(r.tg.to(mentor))-1].Text, "ещё не готова")
	contains(t, r.tg.to(denis)[len(r.tg.to(denis))-1].Text, "17:00, занятие не отменено, но сводки mentor/briefs/2027-02-01.md")
	r.until(1, "17:20")
	r.gh.files["mentor/briefs/2027-02-01.md"] = "# К занятию 2027-02-01\n\n**Коротко:** дописана\n"
	r.until(1, "17:26")
	if briefsTo(r, mentor) != 1 {
		t.Fatal("сводка появилась в 17:20 — бот должен прислать её в течение 5 минут")
	}
}

func TestBriefAutoGivesUpAt18(t *testing.T) {
	r := newRig(t)
	delete(r.gh.files, "mentor/briefs/2027-02-01.md")
	r.at(1, "10:00")
	r.until(1, "18:01")
	r.gh.files["mentor/briefs/2027-02-01.md"] = "# К занятию 2027-02-01\n"
	r.until(1, "18:40")
	if briefsTo(r, mentor) != 0 {
		t.Fatal("после 18:00 занятие уже идёт — сводку больше не шлём")
	}
}

func TestLateMentorYesNotifiesStudent(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(denis, "att:2027-02-01:yes")
	r.until(1, "16:01")
	contains(t, r.tg.to(denis)[len(r.tg.to(denis))-1].Text, "не ответил")
	r.until(1, "17:59")
	r.click(mentor, "att:2027-02-01:yes")
	r.until(1, "18:05")
	got := joinedTexts(r.tg.to(denis))
	if !strings.Contains(got, "Преподаватель подтвердил(а) участие в занятии 01.02.2027 в 17:59.") {
		t.Fatalf("позднее «Буду» наставника — Денису сообщение. Пришло:\n%s", got)
	}
	if strings.Count(got, "подтвердил(а) участие") != 1 {
		t.Fatal("сообщение о позднем «Буду» — одно")
	}
}

func TestEarlyMentorYesNoExtraMessage(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	r.click(mentor, "att:2027-02-01:yes")
	r.until(1, "18:05")
	if strings.Contains(joinedTexts(r.tg.to(denis)), "подтвердил(а) участие") {
		t.Fatal("«Буду» до 16:00 — без лишнего сообщения Денису")
	}
}

func joinedTexts(ms []sent) string {
	var s []string
	for _, m := range ms {
		s = append(s, m.Text)
	}
	return strings.Join(s, "\n")
}

// Граница 16:00: «Буду» в 15:59 — без сообщения Денису, в 16:00 — с сообщением.
func TestLateMentorYesBoundary16(t *testing.T) {
	for _, c := range []struct {
		at   string
		want bool
	}{{"15:59", false}, {"16:00", true}} {
		r := newRig(t)
		r.at(1, "10:00")
		r.click(denis, "att:2027-02-01:yes")
		r.until(1, c.at)
		r.click(mentor, "att:2027-02-01:yes")
		r.until(1, "16:10")
		if got := strings.Contains(joinedTexts(r.tg.to(denis)), "подтвердил(а) участие в занятии 01.02.2027 в "+c.at); got != c.want {
			t.Errorf("«Буду» в %s: сообщение Денису — %v, ожидалось %v", c.at, got, c.want)
		}
	}
}
