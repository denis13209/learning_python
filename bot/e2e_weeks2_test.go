//go:build !js

package main

// Недели 3–6: отмена занятия и ДЗ без занятия, молчание наставника, забытая сводка, границы окна отчёта о ДЗ.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// weekRow — строка недели в «Метриках по неделям» PROGRESS.md.
func (e *e2e) weekRow(monday string) string {
	b, _ := os.ReadFile(filepath.Join(e.root, "PROGRESS.md"))
	for _, ln := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(ln, "| "+dmyOf(monday)+" |") {
			return ln
		}
	}
	return ""
}

func e2eWeeks3to6(e *e2e) {
	t := e.t
	rows := map[string]string{"2027-02-08": e.weekRow("2027-02-08")}

	// ================================================================ неделя 3: наставник не сможет — ДЗ без занятия
	w3 := "2027-02-15"
	e.runTo(at(w3, "10:00"))
	e.click(denis, "att:"+w3+":yes")
	e.runTo(at(w3, "11:00"))
	n, nd := len(e.tg.to(mentor)), len(e.tg.to(denis))
	e.click(mentor, "att:"+w3+":no")
	e.say(mentor, "командировка")
	e.runTo(at(w3, "11:03"))
	if got := joined(e.since(denis, nd)); !strings.Contains(got, "не сможет") || !strings.Contains(got, "командировка") {
		t.Errorf("ДЕФЕКТ: Денис не узнал об отмене с причиной: %q", got)
	}
	if got := joined(e.since(mentor, n)); !strings.Contains(got, "Выдать Денису ДЗ без занятия") {
		t.Errorf("ДЕФЕКТ: наставнику не предложено ДЗ без занятия: %q", got)
	}
	e.click(mentor, "hw:"+w3+":fill")
	hw3 := []hw{{"Напиши .gitignore для учебного репозитория и объясни каждую строку.", ""}}
	e.fillTasks(w3, hw3)
	e.click(mentor, "f:send")
	e.runTo(at(w3, "20:30"))
	if got := joined(e.since(mentor, n)); strings.Contains(got, "К занятию "+w3) || strings.Contains(got, "Заполните анкету") {
		t.Errorf("ДЕФЕКТ: занятие отменено, а наставнику пришла сводка или анкета")
	}
	e.runTo(at("2027-02-16", "19:00"))
	res := e.ai("day", M{"date": "2027-02-16", "minutes": 60, "what": "T02: PR и ревью; ДЗ без занятия",
		"brief_rename": []string{w3, "2027-02-22"},
		"tasks":        []any{task("У3", "ошибка E006", "✅", 0), task("У3", "найти баг", "✅", 3), task("У4", "тикет", "✅", 3)},
		"control_pass": []string{"a3"}, "concepts_done": []int{3}})
	if ls, _ := res["lessons_read"].([]any); len(ls) != 1 || ls[0].(map[string]any)["status"] != "Не состоялось — ДЗ выдано без занятия" {
		t.Errorf("ДЕФЕКТ: ИИ не прочитал ДЗ без занятия: %v", res["lessons_read"])
	} else if tk := ls[0].(map[string]any)["tasks"].([]any); len(tk) != 1 || tk[0].(map[string]any)["text"] != hw3[0].text {
		t.Errorf("ДЕФЕКТ: текст ДЗ без занятия прочитан неверно: %v", tk)
	}
	if _, err := os.Stat(filepath.Join(e.root, "mentor/briefs/2027-02-22.md")); err != nil {
		t.Errorf("ДЕФЕКТ: сводка отменённого занятия не перенесена на следующий понедельник")
	}
	e.runTo(at("2027-02-17", "19:00"))
	e.ai("day", M{"date": "2027-02-17", "minutes": 70, "what": "T02: экзамен темы", "exam": M{"n": 3, "u5": 2}})
	// Граница окна: ДЗ принято в 09:59 — отчёт не раньше 10:00.
	e.runTo(at("2027-02-18", "09:59"))
	e.ai("day", M{"date": "2027-02-18", "now": "18.02.2027 09:59", "minutes": 60, "what": "T02 отложенная проверка; ДЗ",
		"delayed": "T02", "close": "T02", "next": "T03",
		"hw": M{"lesson": w3, "at": "18.02.2027 09:59", "accept": []any{M{"n": 1, "attempts": 1}}}})
	e.expectHWReport(w3, at("2027-02-18", "10:00"), at("2027-02-18", "10:06"))
	e.runTo(at("2027-02-19", "19:00"))
	e.ai("day", M{"date": "2027-02-19", "minutes": 65, "what": "T03: переменные и типы",
		"tasks": []any{task("У1", "по образцу", "✅", 1), task("У2", "с нуля", "✅", 1), task("У3", "предсказать вывод", "✅", 1),
			withErr(task("У4", "рабочая задача", "✅", 1), "x1", "CONC", "не смог объяснить, почему int(input()) падает на вводе 2.5", "EXPL")},
		"concepts_done": []int{1}})
	e.runTo(at("2027-02-21", "19:00"))
	e.ai("day", M{"date": "2027-02-21", "minutes": 50, "what": "T03; повторение T02",
		"tasks": []any{M{"level": "У3", "kind": "повторение", "review_of": "T02", "mark": "❌",
			"err": M{"label": "r1", "cat": "LOG", "summary": "при конфликте удалил чужие строки вместо слияния", "flags": []string{"REG"}, "source": "T02"}}}})
	e.runTo(at("2027-02-21", "20:30"))
	b4 := e.ai("brief", M{"monday": "2027-02-22", "today": "2027-02-21"})
	e.checkBriefFile("2027-02-22", b4)
	rows["2027-02-15"] = e.weekRow("2027-02-15")
	sigs := strings.Join(toStrings(b4["signals"]), ",")
	for _, want := range []string{"REG", "EXPL"} {
		if !strings.Contains(sigs, want) {
			t.Errorf("ДЕФЕКТ (аналитика): нет сигнала %s (есть: %s)", want, sigs)
		}
	}
	if !strings.Contains(b4["text"].(string), "за 08.02–21.02") {
		t.Errorf("ДЕФЕКТ: период сводки после отмены — не с последнего состоявшегося занятия")
	} else {
		e.note("сводка к 22.02 охватывает две недели (08.02–21.02, занятие 15.02 отменено), а «Неделя в цифрах» в METRICS — только последнюю (15.02–21.02): цифры первой недели наставник не видит")
	}

	// ================================================================ неделя 4: наставник молчит весь понедельник
	// v3.11 (Н-1): занятие не отменено — в 17:00 сводка уходит сама, без «Буду».
	w4 := "2027-02-22"
	e.runTo(at(w4, "10:02"))
	e.click(denis, "att:"+w4+":yes")
	n, nd = len(e.tg.to(mentor)), len(e.tg.to(denis))
	e.runTo(at(w4, "16:01"))
	if !strings.Contains(joined(e.since(mentor, n)), "Повторно") {
		t.Errorf("ДЕФЕКТ: в 14:00 молчащему наставнику не пришёл повтор")
	}
	if !strings.Contains(joined(e.since(denis, nd)), "не ответил") {
		t.Errorf("ДЕФЕКТ: в 16:00 Денису не сообщили, что наставник не ответил")
	}
	e.runTo(at(w4, "16:59"))
	if strings.Contains(joined(e.since(mentor, n)), "К занятию "+w4) {
		t.Errorf("ДЕФЕКТ: сводка к %s ушла молчащему наставнику раньше 17:00", w4)
	}
	e.runTo(at(w4, "17:00"))
	e.expectBrief(w4, n, b4)
	e.runTo(at(w4, "19:30"))
	if c := strings.Count(joined(e.since(mentor, n)), "К занятию "+w4); c != 1 {
		t.Errorf("ДЕФЕКТ: сводка к %s пришла наставнику %d раз, нужно 1", w4, c)
	}
	if !strings.Contains(joined(e.since(mentor, n)), "Заполните анкету") {
		t.Errorf("ДЕФЕКТ: наставник не ответил о посещении, но анкету в 18:55 должен получить")
	}
	f4 := formIn{topic: 1, done: "int, float, str\ninput и преобразование типов", diff: "путает int() и float() при вводе дробных чисел",
		grade: "g3"}
	e.fillForm(w4, f4)
	e.runTo(at("2027-02-23", "19:00"))
	res = e.ai("day", M{"date": "2027-02-23", "minutes": 70, "what": "T03: оценка наставника «Не освоено», откат по T02",
		"tasks":      []any{task("У1", "по образцу", "✅", 2), task("У2", "с нуля", "✅", 0), task("У3", "объяснить", "✅", 0)},
		"to_control": []string{"x1", "r1"},
		"observe":    []any{M{"text": "путает целое и дробное при вводе", "proof": []string{"x1", "r1"}}}})
	e.checkLessonRead(res, w4, f4, "T03")
	e.runTo(at("2027-02-24", "19:00"))
	e.ai("day", M{"date": "2027-02-24", "minutes": 75, "what": "T03: input и преобразование типов",
		"tasks":         []any{task("У2", "с нуля", "✅", 2), task("У3", "найти баг", "✅", 2), task("У4", "рабочая задача", "✅", 2)},
		"concepts_done": []int{2}, "control_pass": []string{"x1", "r1"}, "to_control": []string{"ment-2027-02-22-1"},
		"observe": []any{M{"text": "путает целое и дробное при вводе", "proof": []string{"ment-2027-02-22-1", "T03-04"}}}})
	e.runTo(at("2027-02-25", "19:00"))
	e.ai("day", M{"date": "2027-02-25", "minutes": 60, "what": "T03: f-строки, PEP 8", "tasks": series(3), "concepts_done": []int{3},
		"control_pass": []string{"ment-2027-02-22-1"}})
	e.runTo(at("2027-02-26", "19:00"))
	e.ai("day", M{"date": "2027-02-26", "minutes": 80, "what": "T03: экзамен темы", "exam": M{"n": 3, "u5": 2}})
	e.runTo(at("2027-02-27", "12:00"))
	e.ai("day", M{"date": "2027-02-27", "minutes": 70, "what": "T03 отложенная проверка; повторение T01",
		"delayed": "T03", "close": "T03", "next": "T04",
		"tasks": []any{M{"level": "У4", "kind": "повторение", "review_of": "T01", "mark": "✅"}}})
	e.runTo(at("2027-02-28", "19:00"))
	e.ai("day", M{"date": "2027-02-28", "minutes": 40, "what": "T04: числа",
		"tasks": []any{task("У1", "по образцу", "✅", 1), task("У2", "с нуля", "✅", 1)}})
	// ИИ забыл сводку: проверки в Вс 21:00 и Пн 09:00 предупреждают Дениса.
	nd = len(e.tg.to(denis))
	e.runTo(at("2027-02-28", "21:05"))
	if !strings.Contains(joined(e.since(denis, nd)), "Сводки к занятию 01.03.2027") {
		t.Errorf("ДЕФЕКТ: в воскресенье 21:00 Денис не предупреждён, что сводки нет")
	}

	// ================================================================ неделя 5: сводка появилась после «Буду»
	w5 := "2027-03-01"
	e.runTo(at(w5, "09:05"))
	if c := strings.Count(joined(e.since(denis, nd)), "Сводки к занятию 01.03.2027"); c != 2 {
		t.Errorf("ДЕФЕКТ: предупреждений о сводке %d, ожидалось 2 (Вс 21:00 и Пн 09:00)", c)
	}
	e.runTo(at(w5, "10:00"))
	e.click(denis, "att:"+w5+":yes")
	e.runTo(at(w5, "10:05"))
	n, nd = len(e.tg.to(mentor)), len(e.tg.to(denis))
	e.click(mentor, "att:"+w5+":yes")
	if !strings.Contains(joined(e.since(mentor, n)), "ещё не готова") || !strings.Contains(joined(e.since(denis, nd)), "сводки mentor/briefs/2027-03-01.md") {
		t.Errorf("ДЕФЕКТ: нет сообщений «сводка не готова» наставнику и Денису")
	}
	e.runTo(at(w5, "10:20"))
	// ИИ дописывает сводку в понедельник: METRICS считается на понедельник (как будет на самом деле), неделя — прошедшая.
	b5 := e.ai("brief", M{"monday": w5, "today": w5})
	e.checkBriefFile(w5, b5)
	// v3.11 (Н-6): оценка «Не освоено» 22.02 — отдельной строкой в «По вашим записям», без внутренних терминов.
	if txt := b5["text"].(string); !strings.Contains(txt, "22.02, оценка «Не освоено» → тема возвращена в работу") {
		t.Errorf("ДЕФЕКТ: в сводке к %s нет строки об оценке «Не освоено» за 22.02", w5)
	} else if regexp.MustCompile(`У[1-5]\b`).MatchString(section(txt, "По вашим записям")) {
		t.Errorf("ДЕФЕКТ: в «По вашим записям» внутренние уровни У1–У5")
	}
	// v3.11: похожие наблюдения сведены в одну строку STUDENT.md, номера ошибок и заданий сохранены.
	if obs := e.observations(); len(obs) != 1 {
		t.Errorf("ДЕФЕКТ: в STUDENT.md «Наблюдения» %d строк вместо одной сведённой: %v", len(obs), obs)
	} else {
		for _, id := range []string{e.eid("x1"), e.eid("r1"), e.eid("ment-2027-02-22-1"), "T03-04"} {
			if !strings.Contains(obs[0], id) {
				t.Errorf("ДЕФЕКТ: при сведении наблюдений потерян номер %s: %s", id, obs[0])
			}
		}
	}
	rows["2027-02-22"] = e.weekRow("2027-02-22")
	for !strings.Contains(joined(e.since(mentor, n)), "К занятию "+w5) && e.now.Before(at(w5, "10:40")) {
		e.later(time.Minute)
	}
	e.t.Logf("сводка к %s: ИИ дописал в 10:20, у наставника в %s", w5, e.now.Format("15:04"))
	if e.now.After(at(w5, "10:25")) {
		t.Errorf("ДЕФЕКТ: сводка появилась в 10:20, а наставник получил её только в %s", e.now.Format("15:04"))
	}
	e.expectBrief(w5, n, b5)
	got := joined(e.since(mentor, n))
	for _, want := range []string{"Вердикт по теме T03 «Переменные, типы, ввод и вывод»: ✅ пройдена",
		"сложность «путает int() и float() при вводе дробных чисел»", "ДЗ от 22.02:</b> на занятии не выдавалось"} {
		if !strings.Contains(got, want) {
			t.Errorf("ДЕФЕКТ: в сводке к %s нет «%s»", w5, want)
		}
	}
	if notes := got[strings.Index(got, "<b>По вашим записям</b>"):strings.Index(got, "<b>Анализ ИИ</b>")]; !strings.Contains(notes, "Не освоено") {
		e.note("оценка наставника «Не освоено» (22.02) в сводке к 01.03 отдельной строкой не упоминается: шаблон сводки предусматривает строку только для «Освоено» — наставник не видит, что его «Не освоено» учтено")
	}
	e.runTo(at(w5, "19:05"))
	f5 := formIn{topic: 1, done: "int и float, округление\nлогические выражения", grade: "g2",
		tasks: []hw{{"Напиши программу: ввод суммы в долларах и курса, вывод суммы в рублях с двумя знаками после запятой.", "Вывод с двумя знаками\nЗапуск: python task_1.py"}}}
	e.fillForm(w5, f5)
	// Граница окна: принято ровно в 20:00 — отчёт на следующий день в 10:01.
	e.runTo(at("2027-03-02", "20:00"))
	res = e.ai("day", M{"date": "2027-03-02", "now": "02.03.2027 20:00", "minutes": 60, "what": "T04: округление",
		"tasks": []any{task("У3", "предсказать вывод", "✅", 1), task("У4", "рабочая задача", "✅", 1)}, "concepts_done": []int{1},
		"hw": M{"lesson": w5, "at": "02.03.2027 20:00", "accept": []any{M{"n": 1, "attempts": 1}}}})
	e.checkLessonRead(res, w5, f5, "T04")
	e.expectHWReport(w5, at("2027-03-03", "10:01"), at("2027-03-03", "10:07"))
	// Наставник дополняет анкету в среду — ИИ перечитывает её и берёт новую сложность в работу.
	e.runTo(at("2027-03-03", "12:00"))
	e.click(mentor, "res:"+w5+":add")
	e.click(mentor, "res:"+w5+":add_difficulties")
	e.say(mentor, "забыл: на округлении путает round() и форматирование :.2f")
	addLabel := ""
	for i, day := range []string{"2027-03-03", "2027-03-04", "2027-03-05", "2027-03-06"} {
		e.runTo(at(day, "19:00"))
		r := e.ai("day", M{"date": day, "minutes": 60 + 5*i, "what": "T04: логические выражения",
			"tasks": []any{task("У1", "по образцу", "✅", 2), task("У2", "с нуля", "✅", 2)}})
		if day == "2027-03-03" {
			for label := range r["labels"].(map[string]any) {
				if strings.HasPrefix(label, "ment-"+w5+"-") {
					addLabel = label
				}
			}
			if addLabel == "" {
				t.Errorf("ДЕФЕКТ: дополнение наставника к «Сложностям» не дошло до ИИ (ошибки от наставника нет): %v", r["lessons_read"])
			} else {
				e.ai("day", M{"date": day, "minutes": 0, "to_control": []string{addLabel}})
			}
		}
		if day == "2027-03-05" && addLabel != "" {
			e.ai("day", M{"date": day, "minutes": 0, "control_pass": []string{addLabel}})
		}
	}
	e.runTo(at("2027-03-07", "19:00"))
	e.ai("day", M{"date": "2027-03-07", "minutes": 45, "what": "T04: логические выражения",
		"tasks": []any{task("У3", "найти баг", "✅", 2), task("У4", "рабочая задача", "✅", 2)}, "concepts_done": []int{2}})
	e.runTo(at("2027-03-07", "20:30"))
	b6 := e.ai("brief", M{"monday": "2027-03-08", "today": "2027-03-07"})
	e.checkBriefFile("2027-03-08", b6)
	rows["2027-03-01"] = e.weekRow("2027-03-01")

	// ================================================================ неделя 6: «Буду» в 17:59 — сводка уже ушла в 17:00
	// v3.11 (Н-4): позднее «Буду» (после 16:00) — Денису сообщение с временем, вторая сводка не уходит.
	w6 := "2027-03-08"
	e.runTo(at(w6, "10:00"))
	e.click(denis, "att:"+w6+":yes")
	n, nd = len(e.tg.to(mentor)), len(e.tg.to(denis))
	e.runTo(at(w6, "17:00"))
	e.expectBrief(w6, n, b6)
	e.runTo(at(w6, "17:59"))
	e.click(mentor, "att:"+w6+":yes")
	e.runTo(at(w6, "19:00"))
	if c := strings.Count(joined(e.since(mentor, n)), "К занятию "+w6); c != 1 {
		t.Errorf("ДЕФЕКТ: после позднего «Буду» сводка к %s пришла %d раз, нужно 1", w6, c)
	}
	if want := "подтвердил(а) участие в занятии 08.03.2027 в 17:59"; !strings.Contains(joined(e.since(denis, nd)), want) {
		t.Errorf("ДЕФЕКТ: Денису не пришло «%s» после позднего «Буду». Пришло:\n%s", want, joined(e.since(denis, nd)))
	}

	// Прошлые недели в «Метриках по неделям» не переписываются.
	for monday, row := range rows {
		if row == "" {
			t.Errorf("ДЕФЕКТ (аналитика): в PROGRESS.md нет строки недели %s", monday)
			continue
		}
		if now := e.weekRow(monday); now != row {
			t.Errorf("ДЕФЕКТ (аналитика): строка недели %s переписана задним числом:\n было: %s\n стало: %s", monday, row, now)
		}
	}
}

// eid — номер ошибки по метке эмулятора (.e2e/truth.json); неизвестная метка возвращается как есть.
func (e *e2e) eid(label string) string {
	e.t.Helper()
	var truth struct {
		Labels map[string]string `json:"labels"`
	}
	raw, err := os.ReadFile(filepath.Join(e.root, ".e2e", "truth.json"))
	if err == nil {
		err = json.Unmarshal(raw, &truth)
	}
	if err != nil {
		e.t.Fatalf("truth.json: %v", err)
	}
	if id, ok := truth.Labels[label]; ok {
		return id
	}
	return label
}

// observations — строки таблицы «Наблюдения» в ai/STUDENT.md (без заголовка и разделителя).
func (e *e2e) observations() []string {
	e.t.Helper()
	raw, err := os.ReadFile(filepath.Join(e.root, "ai", "STUDENT.md"))
	if err != nil {
		e.t.Fatalf("STUDENT.md: %v", err)
	}
	var out []string
	for _, ln := range strings.Split(section(string(raw), "Наблюдения"), "\n") {
		if strings.HasPrefix(ln, "| ") && !strings.HasPrefix(ln, "| Дата ") {
			out = append(out, ln)
		}
	}
	return out
}

// section — текст от заголовка с этим названием (## или **…**) до следующего заголовка того же вида.
func section(text, title string) string {
	for _, open := range []string{"## " + title, "**" + title + "**", "<b>" + title + "</b>"} {
		i := strings.Index(text, open)
		if i < 0 {
			continue
		}
		rest := text[i+len(open):]
		for _, next := range []string{"\n## ", "\n**", "\n<b>"} {
			if j := strings.Index(rest, next); j >= 0 {
				rest = rest[:j]
			}
		}
		return rest
	}
	return ""
}
