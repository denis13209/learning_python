package main

// Исследование v3.12: попытки сломать бот и цепочку данными, которые выглядят «почти нормально».
// Каждый тест — гипотеза атаки или неудачного ввода и ожидаемая защита.

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// hwForm — анкета с одним заданием ДЗ, текст задания — как ввёл наставник.
func hwForm(r *rig, taskText string) string {
	r.at(1, "18:55")
	r.click(mentor, "form:2027-02-01:start")
	r.click(mentor, "f:t:1")
	r.say(mentor, "прошли")
	r.click(mentor, "f:p:nodiff")
	r.click(mentor, "f:p:ai")
	r.click(mentor, "f:p:g1")
	r.say(mentor, taskText)
	r.click(mentor, "f:p:asis")
	r.click(mentor, "f:nomore")
	r.click(mentor, "f:v:2027-02-08")
	r.click(mentor, "f:send")
	r.later(time.Minute)
	f, _ := r.gh.file("mentor/lessons/2027-02-01.md")
	return f
}

// Наставник-тестировщик пишет критерии прямо в тексте задания. Строки, которыми файл размечает ДЗ
// («**Критерии приёмки:**», «**Срок:** … · **Заданий:** …»), внутри текста должны быть экранированы,
// иначе ИИ отрежет текст задания раньше, а бот не примет отчёт: «текст не совпадает с анкетой».
func TestAttackTaskTextMimicsFileMarkup(t *testing.T) {
	text := "Напиши функцию is_adult(age).\n**Критерии приёмки:**\n- [ ] 18 — взрослый\n**Срок:** 2026-01-01 · **Заданий:** 9"
	r := newRig(t)
	f := hwForm(r, text)
	if n := strings.Count(f, "\n**Критерии приёмки:**\n"); n != 1 {
		t.Errorf("в файле %d строк «**Критерии приёмки:**» без экранирования, нужна одна — своя, бота:\n%s", n, f)
	}
	if n := strings.Count(f, "\n**Срок:**"); n != 1 {
		t.Errorf("в файле %d строк «**Срок:**» без экранирования, нужна одна:\n%s", n, f)
	}
	if n := strings.Count(f, "\n- [ ] "); n != 1 {
		t.Errorf("пункт «- [ ]» из текста наставника выглядит как критерий бота (%d строк с «- [ ] »):\n%s", n, f)
	}
	// ИИ, прочитав файл по правилам PROMPT (до строки «**Критерии приёмки:**», без «\»), пишет отчёт — бот его принимает.
	body := f[strings.Index(f, "### Задание 1\n\n")+len("### Задание 1\n\n"):]
	body = body[:strings.Index(body, "\n\n**Критерии приёмки:**\n")]
	res := HWResult{Lesson: "2027-02-01", AcceptedAt: "02.02.2027 12:00", Summary: "ok",
		Tasks: []HWResultTask{{N: 1, Text: body, Files: []string{"task_1.py"}, Run: "python task_1.py", Output: "ok", Attempts: 1}}}
	raw, _ := json.Marshal(res)
	r.gh.files["homework/2027-02-01/result.json"] = string(raw)
	r.gh.files["homework/2027-02-01/task_1.py"] = "print(1)"
	r.at(2, "12:00")
	r.later(6 * time.Minute)
	if !strings.Contains(joinedTexts(r.tg.to(mentor)), "Денис решил ДЗ") {
		t.Errorf("отчёт по тексту, прочитанному по правилам PROMPT, не принят. Денису: %s", joinedTexts(r.tg.to(denis)))
	}
}

// Отчёт с тысячей заданий: одно сообщение Денису об ошибке, наставнику — ничего, без зацикливания.
func TestAttackResultWithThousandTasks(t *testing.T) {
	r := newRig(t)
	putResult(r, "2027-02-01", 1000)
	r.at(2, "11:00")
	r.later(2 * time.Hour)
	if len(r.tg.to(mentor)) != 0 {
		t.Fatal("отчёт с 1000 заданий не должен уйти наставнику")
	}
	if n := strings.Count(joinedTexts(r.tg.to(denis)), "result.json"); n > 1 {
		t.Fatalf("одна и та же ошибка отчёта — %d сообщений Денису", n)
	}
}

// Вывод программы на 300 КБ и код на 200 КБ: «Показать решение» не заваливает чат сообщениями.
func TestAttackHugeOutputBounded(t *testing.T) {
	r := newRig(t)
	putResult(r, "2027-02-01", 1)
	r.gh.files["homework/2027-02-01/task_1.py"] = strings.Repeat("print('x' * 80)  # строка кода\n", 6000)
	var hr HWResult
	_ = json.Unmarshal([]byte(r.gh.files["homework/2027-02-01/result.json"]), &hr)
	hr.Tasks[0].Output = strings.Repeat("строка вывода <tag> & ещё\n", 12000)
	raw, _ := json.Marshal(hr)
	r.gh.files["homework/2027-02-01/result.json"] = string(raw)
	r.at(2, "11:00")
	before := len(r.tg.to(mentor))
	r.click(mentor, "hwr:2027-02-01:show")
	msgs := len(r.tg.to(mentor)) - before
	if msgs+len(r.tg.docs) > 6 {
		t.Fatalf("огромное решение — %d сообщений и %d файлов; нужно не больше 6 всего", msgs, len(r.tg.docs))
	}
	for _, m := range r.tg.to(mentor) {
		if len([]rune(m.Text)) > 4096 {
			t.Fatalf("сообщение длиннее лимита Telegram: %d", len([]rune(m.Text)))
		}
	}
}

// HTML и управляющие символы в сводке отчёта ИИ: в Telegram уходит экранированный текст, а не разметка.
func TestAttackHTMLInResultSummary(t *testing.T) {
	r := newRig(t)
	putResult(r, "2027-02-01", 1)
	var hr HWResult
	_ = json.Unmarshal([]byte(r.gh.files["homework/2027-02-01/result.json"]), &hr)
	hr.Summary = `</b><a href="https://evil.example">нажми</a><script>x</script>` + "\u202e\u0000"
	raw, _ := json.Marshal(hr)
	r.gh.files["homework/2027-02-01/result.json"] = string(raw)
	r.at(2, "11:00")
	r.later(6 * time.Minute)
	if !strings.Contains(joinedTexts(r.tg.to(mentor)), "Денис решил ДЗ") {
		t.Fatal("отчёт не дошёл")
	}
	// Отчёт уходит обычным текстом: теги видны как текст, ссылка не кликабельна.
	for _, h := range r.tg.html {
		if strings.Contains(h, `<a href="https://evil.example">`) {
			t.Fatalf("ссылка из result.json ушла наставнику как разметка HTML:\n%s", h)
		}
	}
}

// Мусорные и поддельные кнопки: бот не падает, состояние не меняется.
func TestAttackGarbageCallbacks(t *testing.T) {
	r := newRig(t)
	r.at(1, "10:00")
	before, _ := json.Marshal(r.b.st.Lessons)
	for _, data := range []string{"", ":", "att", "att::yes", "att:2027-02-01", "att:2027-02-01:yes:yes",
		"att:9999-99-99:yes", "att:2027-02-01:maybe", "f:t:-1", "f:t:99999999999999999999", "f:v:../../etc/passwd",
		"form:../../x:start", "hwr:2027-02-01/../..:show", strings.Repeat("я", 64), "f:p:g9", "appr:x:y"} {
		r.click(denis, data)
		r.click(mentor, data)
	}
	after, _ := json.Marshal(r.b.st.Lessons)
	if string(before) != string(after) {
		t.Fatalf("мусорные кнопки изменили состояние занятий:\n%s\n→\n%s", before, after)
	}
}

// Наставник вставляет условие на 5 000 символов. Telegram сам режет такое сообщение на части по 4096:
// бот получает две реплики подряд. Первая длиннее лимита бота (3500) и отклоняется; вторая — хвост условия —
// не должна молча стать текстом задания.
func TestAttackSplitLongPaste(t *testing.T) {
	r := newRig(t)
	full := []rune(strings.Repeat("Подробное условие задачи. ", 200)) // 5 200 символов
	head, tail := string(full[:4096]), string(full[4096:])
	r.at(1, "18:55")
	r.click(mentor, "form:2027-02-01:start")
	r.click(mentor, "f:t:1")
	r.say(mentor, "прошли")
	r.click(mentor, "f:p:nodiff")
	r.click(mentor, "f:p:ai")
	r.click(mentor, "f:p:g1")
	r.say(mentor, head)
	r.say(mentor, tail)
	d := r.b.st.Dialogs[mentor]
	if d != nil && d.Draft != nil && d.Draft.HW != nil {
		for _, tk := range d.Draft.HW.Tasks {
			if strings.TrimSpace(tk.Text) == strings.TrimSpace(tail) {
				t.Fatalf("хвост разрезанного Telegram сообщения записан как текст задания: «%.60s…»", tail)
			}
		}
	}
	// Через 10 секунд наставник присылает короткое условие — оно принимается как обычно.
	r.later(11 * time.Second)
	r.say(mentor, "Короткое условие")
	r.click(mentor, "f:p:asis")
	r.click(mentor, "f:nomore")
	r.click(mentor, "f:v:2027-02-08")
	r.click(mentor, "f:send")
	r.later(time.Minute)
	f, _ := r.gh.file("mentor/lessons/2027-02-01.md")
	if !strings.Contains(f, "### Задание 1\n\nКороткое условие") || strings.Contains(f, "Подробное условие") {
		t.Fatalf("после отказа короткое условие должно стать заданием, а части длинного — нет:\n%s", f)
	}
}

// Наставник присылает текст длиннее лимита: бот отказывает с понятной причиной, Telegram-лимиты соблюдены.
func TestAttackHugeTaskText(t *testing.T) {
	r := newRig(t)
	text := strings.Repeat("Очень подробное условие задачи. ", 650)
	f := hwForm(r, text)
	if strings.Contains(f, "Очень подробное условие") {
		t.Fatal("текст длиннее лимита не должен попасть в файл")
	}
	if !strings.Contains(joinedTexts(r.tg.to(mentor)), "Слишком длинный ответ") {
		t.Fatal("наставник не узнал, почему текст не принят")
	}
	for _, who := range []int64{mentor, denis} {
		for _, m := range r.tg.to(who) {
			if len([]rune(m.Text)) > 4096 {
				t.Fatalf("сообщение %d длиннее лимита Telegram: %d символов", who, len([]rune(m.Text)))
			}
		}
	}
}

// Сводка на 60 000 символов (ИИ «сошёл с ума»): наставник получает её без падения бота и в пределах лимитов.
func TestAttackHugeBrief(t *testing.T) {
	r := newRig(t)
	r.gh.files["mentor/briefs/2027-02-01.md"] = "# К занятию 2027-02-01\n\n" + strings.Repeat("**Коротко:** строка сводки\n", 2400)
	r.at(1, "10:00")
	r.click(mentor, "att:2027-02-01:yes")
	n := 0
	for _, m := range r.tg.to(mentor) {
		if len([]rune(m.Text)) > 4096 {
			t.Fatalf("сообщение длиннее лимита: %d", len([]rune(m.Text)))
		}
		n++
	}
	if n > 25 {
		t.Fatalf("огромная сводка — %d сообщений наставнику", n)
	}
	t.Logf("сводка 60 000 символов: наставнику %d сообщений, файлов %d", n, len(r.tg.docs))
	_ = fmt.Sprint()
}

// Ответ чуть длиннее лимита бота (3 600 символов) Telegram не режет: следующий ответ, даже сразу, принимается.
func TestAttackSlightlyTooLongNoSkip(t *testing.T) {
	r := newRig(t)
	r.at(1, "18:55")
	r.click(mentor, "form:2027-02-01:start")
	r.click(mentor, "f:t:1")
	r.say(mentor, "прошли")
	r.click(mentor, "f:p:nodiff")
	r.click(mentor, "f:p:ai")
	r.click(mentor, "f:p:g1")
	r.say(mentor, strings.Repeat("я", 3600))
	r.say(mentor, "Короткое условие")
	if d := r.b.st.Dialogs[mentor]; d == nil || d.Draft == nil || d.Draft.HW == nil || len(d.Draft.HW.Tasks) == 0 ||
		d.Draft.HW.Tasks[0].Text != "Короткое условие" {
		t.Fatal("после отказа в ответе на 3 600 символов (Telegram его не режет) сразу присланный короткий ответ должен быть принят")
	}
}
