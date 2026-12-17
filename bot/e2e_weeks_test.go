//go:build !js

package main

// Сценарий шести недель для TestE2EChain: что делают наставник, Денис и ИИ-преподаватель и что проверяется.

import (
	"strings"
)

type M = map[string]any

func task(level, kind, mark string, concept int) M {
	return M{"level": level, "kind": kind, "mark": mark, "concept": concept}
}

// series — серия без ошибок на понятие: У1 по образцу, У2 с нуля, У3 предсказать вывод, У4 рабочая задача.
func series(concept int) []any {
	return []any{task("У1", "по образцу", "✅", concept), task("У2", "с нуля", "✅", concept),
		task("У3", "предсказать вывод", "✅", concept), task("У4", "рабочая задача", "✅", concept)}
}

func withErr(t M, label, cat, summary string, flags ...string) M {
	t["err"] = M{"label": label, "cat": cat, "summary": summary, "flags": flags}
	return t
}

func cat(parts ...[]any) []any {
	var out []any
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func e2eWeeks(e *e2e) {
	t := e.t

	// ================================================================ неделя 1: первое занятие, позитивный путь
	w1 := "2027-02-01"
	e.runTo(at("2027-01-31", "21:05"))
	if strings.Contains(joined(e.tg.to(denis)), "Сводки к занятию") {
		t.Errorf("ДЕФЕКТ: воскресная проверка предупредила о сводке, хотя файл есть")
	}
	e.runTo(at(w1, "10:00"))
	if len(e.tg.to(denis)) == 0 || len(e.tg.to(mentor)) == 0 {
		t.Fatalf("ДЕФЕКТ: в 10:00 вопрос «Будете?» не пришёл обоим")
	}
	e.runTo(at(w1, "10:01"))
	e.click(denis, "att:"+w1+":yes")
	e.runTo(at(w1, "10:03"))
	n := len(e.tg.to(mentor))
	e.click(mentor, "att:"+w1+":yes")
	if !strings.Contains(joined(e.since(mentor, n)), "К занятию 2027-02-01") {
		t.Errorf("ДЕФЕКТ: первая сводка не пришла наставнику после «Буду»")
	}
	e.runTo(at(w1, "18:55"))
	if !strings.Contains(joined(e.since(mentor, n)), "Заполните анкету") {
		t.Errorf("ДЕФЕКТ: в 18:55 анкета не пришла наставнику")
	}
	e.runTo(at(w1, "19:05"))
	f1 := formIn{topic: 0,
		done:  "установили Python 3.12 и PyCharm\nразобрали print и порядок выполнения\nпосмотрели traceback на SyntaxError",
		diff:  "путает SyntaxError и NameError при чтении traceback",
		grade: "g2",
		tasks: []hw{
			{"Напиши программу, которая выводит три строки: имя, роль и стаж в годах.", "Ровно три строки вывода\nЗапуск из терминала: python task_1.py"},
			{"Исправь программу broken.py, чтобы она запускалась, и по traceback назови причину ошибки.", ""},
		}}
	nd := len(e.tg.to(denis))
	e.fillForm(w1, f1)
	e.runTo(at(w1, "19:07"))
	if got := joined(e.since(denis, nd)); !strings.Contains(got, "Напиши программу, которая выводит три строки") {
		t.Errorf("ДЕФЕКТ: Денис не получил ДЗ после анкеты. Пришло: %s", got)
	}
	// Вт: ИИ читает анкету, начинает закрепление, принято задание 1 ДЗ.
	e.runTo(at("2027-02-02", "19:40"))
	res := e.ai("day", M{"date": "2027-02-02", "now": "02.02.2027 19:40", "minutes": 80, "what": "T01: интерпретатор, запуск",
		"tasks": cat(series(1), []any{task("У1", "по образцу", "✅", 2), task("У2", "с нуля", "✅", 2),
			withErr(task("У3", "найти баг", "🟡", 2), "a1", "ATT", "запускал не тот файл: путь к скрипту не проверил"),
			task("У1", "по образцу", "✅", 2)}),
		"concepts_done": []int{1}, "to_control": []string{"a1"},
		"hw": M{"lesson": w1, "accept": []any{M{"n": 1, "attempts": 1}}, "at": "02.02.2027 19:40"}})
	e.checkLessonRead(res, w1, f1, "T01")
	if res["result_written"] != "" {
		t.Errorf("ДЕФЕКТ: result.json появился, хотя принято не всё ДЗ")
	}
	// Ср: принято задание 2 со 2-й попытки — отчёт наставнику в течение 5 минут (окно 10:00–20:00).
	e.runTo(at("2027-02-03", "19:45"))
	res = e.ai("day", M{"date": "2027-02-03", "now": "03.02.2027 19:45", "minutes": 70, "what": "T01: traceback, SyntaxError и NameError",
		"tasks": cat([]any{task("У3", "ошибка E001", "✅", 2)}, []any{task("У2", "с нуля", "✅", 2),
			task("У3", "предсказать вывод", "✅", 2), task("У4", "рабочая задача", "✅", 2)}, series(4)),
		"concepts_done": []int{2, 4}, "control_pass": []string{"a1"}, "to_control": []string{"ment-2027-02-01-1", "h1"},
		"hw": M{"lesson": w1, "at": "03.02.2027 19:45", "accept": []any{M{"n": 2, "attempts": 2,
			"err": M{"label": "h1", "cat": "CONC", "summary": "читал traceback сверху, а причина — в последней строке"}}}}})
	if res["result_written"] != w1 {
		t.Fatalf("ДЕФЕКТ: все задания ДЗ приняты, а result.json не записан")
	}
	e.expectHWReport(w1, at("2027-02-03", "19:45"), at("2027-02-03", "19:51"))
	rep := joined(e.tg.to(mentor))
	for _, want := range []string{"Задание 1 «Напиши программу, которая выводит три строки: имя, роль и…» — с 1-й попытки",
		"Задание 2 «Исправь программу broken.py", "— с 2-й попытки", "Итог: Задание 2 далось с 2-й попытки"} {
		if !strings.Contains(rep, want) {
			t.Errorf("ДЕФЕКТ: в отчёте о ДЗ нет «%s»", want)
		}
	}
	// Наставник смотрит решение и оставляет замечание.
	e.runTo(at("2027-02-03", "20:10"))
	n = len(e.tg.to(mentor))
	e.click(mentor, "hwr:"+w1+":show")
	sol := joined(e.since(mentor, n))
	for _, want := range []string{"<b>Задание 1</b>", "print(&#39;задание 1&#39;)", "<b>Вывод запуска</b>", "<b>Задание 2</b>"} {
		if !strings.Contains(sol, want) {
			t.Errorf("ДЕФЕКТ: «Показать решение»: нет %q в\n%s", want, sol)
		}
	}
	e.runTo(at("2027-02-04", "12:00"))
	nd = len(e.tg.to(denis))
	e.click(mentor, "hwr:"+w1+":review")
	e.say(mentor, "Добавь в вывод единицы: «стаж 2 года», а не просто «2».")
	e.runTo(at("2027-02-04", "12:02"))
	if !strings.Contains(joined(e.since(denis, nd)), "стаж 2 года") {
		t.Errorf("ДЕФЕКТ: замечание наставника к ДЗ не дошло до Дениса")
	}
	// Чт: ИИ видит замечание в review.md — ошибка от наставника, проработка.
	e.runTo(at("2027-02-04", "18:00"))
	res = e.ai("day", M{"date": "2027-02-04", "now": "04.02.2027 18:00", "minutes": 60, "what": "T01: print, комментарии; замечание к ДЗ",
		"tasks": cat(series(3), []any{task("У2", "с нуля", "✅", 3)}), "concepts_done": []int{3},
		"control_pass": []string{"ment-2027-02-01-1", "h1"}, "to_control": []string{"rev-2027-02-01-1"}})
	if revs, _ := res["reviews"].([]any); len(revs) != 1 {
		t.Errorf("ДЕФЕКТ: ИИ не увидел замечание наставника к ДЗ в review.md")
	}
	// Пт: экзамен; Сб: отложенная проверка, T01 закрыта, начата T02; Вс: T02 и сводка.
	e.runTo(at("2027-02-05", "19:00"))
	e.ai("day", M{"date": "2027-02-05", "minutes": 90, "what": "T01: экзамен темы", "exam": M{"n": 4, "u5": 2},
		"control_pass": []string{"rev-2027-02-01-1"}})
	e.runTo(at("2027-02-06", "12:00"))
	e.ai("day", M{"date": "2027-02-06", "now": "06.02.2027 12:00", "minutes": 85, "what": "T01 отложенная проверка; T02: git status, commit",
		"delayed": "T01", "close": "T01", "next": "T02", "tasks": []any{task("У1", "по образцу", "✅", 1), task("У2", "с нуля", "✅", 1)}})
	e.runTo(at("2027-02-07", "19:00"))
	e.ai("day", M{"date": "2027-02-07", "minutes": 60, "what": "T02: commit, push, log",
		"tasks": []any{task("У3", "найти баг", "✅", 1), task("У4", "рабочая задача", "✅", 1), task("У1", "по образцу", "✅", 2),
			withErr(task("У2", "с нуля", "🟡", 2), "a2", "ATT", "сообщение коммита не по формату"), task("У1", "по образцу", "✅", 2)},
		"concepts_done": []int{1}, "to_control": []string{"a2"}})
	e.runTo(at("2027-02-07", "20:30"))
	b2 := e.ai("brief", M{"monday": "2027-02-08", "today": "2027-02-07"})
	e.checkBriefFile("2027-02-08", b2)

	// ================================================================ неделя 2: сводка по итогам первой недели
	w2 := "2027-02-08"
	e.runTo(at("2027-02-07", "21:05"))
	e.runTo(at(w2, "09:05"))
	if strings.Contains(joined(e.tg.to(denis)), "Сводки к занятию 08.02") {
		t.Errorf("ДЕФЕКТ: предупреждение о сводке, хотя она лежит в репозитории")
	}
	e.runTo(at(w2, "10:00"))
	e.click(denis, "att:"+w2+":yes")
	e.runTo(at(w2, "10:07"))
	n = len(e.tg.to(mentor))
	e.click(mentor, "att:"+w2+":yes")
	e.expectBrief(w2, n, b2)
	brief := joined(e.since(mentor, n))
	for _, want := range []string{"Вердикт по теме T01 «Рабочее место и первая программа»: ✅ пройдена",
		"ДЗ от 01.02:</b> решено полностью 03.02", "сложность «путает SyntaxError и NameError", "замечание к ДЗ «Добавь в вывод единицы",
		"проблем нет — действий не требуется", "занимался 7 ч 25 мин при плане 7–10,5 ч, дней с занятиями: 6 из 7",
		"https://github.com/denis13209/learning_python/blob/main/ai/topics/T02.md"} {
		if !strings.Contains(brief, strings.ReplaceAll(want, "</b>", "</b>")) {
			t.Errorf("ДЕФЕКТ: в сводке к %s у наставника нет «%s»", w2, want)
		}
	}
	// Понедельник до 17:00 — занятие с ИИ без нового материала (идёт в следующую сводку).
	e.runTo(at(w2, "12:00"))
	e.ai("day", M{"date": w2, "now": "08.02.2027 12:00", "minutes": 30, "what": "понедельник: разминка, без нового",
		"tasks": []any{task("У3", "ошибка E002", "✅", 0)}, "control_pass": []string{"a2"}})
	e.runTo(at(w2, "19:00"))
	f2 := formIn{topic: 1, done: "ветки и pull request\nконфликт при pull", plan: "закрепить разрешение конфликтов на трёх примерах",
		grade: "g1", tasks: []hw{{"Создай ветку, внеси изменение, открой pull request и разреши конфликт с main.", "В PR виден разрешённый конфликт"}}}
	e.fillForm(w2, f2)
	// Вт–Вс: кластер ошибок одного вида и повтор ошибки — сигналы для наставника.
	e.runTo(at("2027-02-09", "19:00"))
	res = e.ai("day", M{"date": "2027-02-09", "minutes": 75, "what": "T02: log, diff, .gitignore",
		"tasks": []any{M{"level": "У3", "kind": "повторение", "review_of": "T01", "mark": "✅"},
			withErr(task("У2", "с нуля", "🟡", 2), "a3", "ATT", "пропустил пробел в выводе git log --oneline"),
			task("У2", "с нуля", "✅", 2), withErr(task("У3", "предсказать вывод", "🟡", 2), "a4", "ATT", "перепутал имя ветки в команде")},
		"to_control": []string{"a3", "a4"}})
	e.checkLessonRead(res, w2, f2, "T02")
	e.runTo(at("2027-02-10", "20:30"))
	res = e.ai("day", M{"date": "2027-02-10", "now": "10.02.2027 20:30", "minutes": 70, "what": "T02: ветки, PR",
		"tasks": []any{M{"level": "У3", "kind": "ошибка E003", "mark": "🟡", "repeat": "a3", "concept": 2},
			withErr(task("У4", "тикет", "🟡", 3), "a5", "ATT", "в тикете пропустил критерий приёмки")},
		"hw": M{"lesson": w2, "at": "10.02.2027 20:30", "accept": []any{M{"n": 1, "attempts": 1}}}})
	// Граница окна: принято в 20:30 — отчёт не раньше 10:01 следующего дня.
	e.expectHWReport(w2, at("2027-02-11", "10:01"), at("2027-02-11", "10:07"))
	e.runTo(at("2027-02-11", "19:00"))
	e.ai("day", M{"date": "2027-02-11", "minutes": 60, "what": "T02: конфликт при pull",
		"tasks":      []any{task("У1", "по образцу", "✅", 2), task("У2", "с нуля", "✅", 3)},
		"to_control": []string{"a3", "a5"}, "control_pass": []string{"a4"}})
	// Пт — не занимался.
	e.runTo(at("2027-02-13", "19:00"))
	e.ai("day", M{"date": "2027-02-13", "minutes": 90, "what": "T02: конфликт, повторение",
		"tasks": []any{M{"level": "У4", "kind": "повторение", "review_of": "T01", "mark": "✅"}, task("У2", "с нуля", "✅", 2),
			task("У3", "найти баг", "✅", 2), task("У4", "рабочая задача", "✅", 2)},
		"concepts_done": []int{2}, "control_pass": []string{"a3", "a5"}})
	e.runTo(at("2027-02-14", "19:00"))
	e.ai("day", M{"date": "2027-02-14", "minutes": 45, "what": "T02: PR в команде",
		"tasks": []any{task("У1", "по образцу", "✅", 3), task("У2", "с нуля", "✅", 3)}})
	e.runTo(at("2027-02-14", "20:30"))
	b3 := e.ai("brief", M{"monday": "2027-02-15", "today": "2027-02-14"})
	e.checkBriefFile("2027-02-15", b3)
	sigs := strings.Join(toStrings(b3["signals"]), ",")
	for _, want := range []string{"REPEAT", "CLUSTER-ATT"} {
		if !strings.Contains(sigs, want) {
			t.Errorf("ДЕФЕКТ (аналитика): после недели с тремя ошибками внимательности и повтором нет сигнала %s (есть: %s)", want, sigs)
		}
	}
	if b3["mode"] != "Мелкий шаг" {
		t.Errorf("ДЕФЕКТ (аналитика): ошибка повторилась, а режим подачи %v, ожидался «Мелкий шаг»", b3["mode"])
	}

	e2eWeeks3to6(e)
}

func toStrings(x any) []string {
	var out []string
	for _, v := range x.([]any) {
		out = append(out, v.(string))
	}
	return out
}
