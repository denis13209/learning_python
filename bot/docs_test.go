package main

// Сверка документации с кодом: время, сроки и лимиты из памяток должны совпадать с константами бота.
// Если в коде поменяли время, а в памятке забыли (или наоборот), тест падает.

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func hmMin(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

func readDoc(t *testing.T, path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestDocsMatchCode(t *testing.T) {
	mentorDoc := readDoc(t, "../mentor/README.md")
	botDoc := readDoc(t, "../bot/README.md")
	startDoc := readDoc(t, "../docs/START.md")
	mentorHelp, denisHelp := helpText(RoleMentor), helpText(RoleStudent)

	// Каждое время расписания — в памятке преподавателя, в инструкции бота и в /help.
	times := map[string]int{"вопрос о занятии": askFirst, "повтор вопроса": askRepeat, "смена ответа до": changeLimit,
		"фиксация отметки": lockAt, "анкета": formAt, "напоминание об анкете": formRemind,
		"правки с": editFrom, "правки до": editTo, "сводка без «Буду»": briefAutoAt}
	for what, m := range times {
		for name, doc := range map[string]string{"mentor/README.md": mentorDoc, "bot/README.md": botDoc, "/help преподавателя": mentorHelp} {
			if !strings.Contains(doc, hmMin(m)) {
				t.Errorf("%s: нет времени %s (%s)", name, hmMin(m), what)
			}
		}
	}
	for _, m := range []int{askFirst, askRepeat, changeLimit, lockAt} {
		if !strings.Contains(denisHelp, hmMin(m)) || !strings.Contains(startDoc, hmMin(m)) {
			t.Errorf("/help Дениса и docs/START.md: нет времени %s", hmMin(m))
		}
	}
	// Сроки и лимиты словами.
	facts := map[string][]string{
		fmt.Sprintf("%d часов", int(revokeWithin.Hours())): {mentorDoc, botDoc},
		fmt.Sprintf("%d дней", int(closeAfter.Hours()/24)): {mentorDoc, botDoc, mentorHelp},
		fmt.Sprintf("%d символов", maxInput):               {mentorDoc},
	}
	for phrase, docs := range facts {
		for i, doc := range docs {
			if !strings.Contains(doc, phrase) {
				t.Errorf("документ %d: нет «%s»", i, phrase)
			}
		}
	}
	if !strings.Contains(mentorHelp, "в течение суток") {
		t.Error("/help преподавателя: срок отзыва — сутки")
	}
	// Устаревшие формулировки, которые уже были исправлены и не должны вернуться.
	stale := []string{"в 17:00 — сводка", "Денису приходит запрос", "Запрос отправлен владельцу", "роль Write",
		"Изменено после 16:00", "после — только «Форс-мажор»", "локация Амстердам"}
	for _, doc := range []string{mentorDoc, botDoc, startDoc, readDoc(t, "../README.md"), readDoc(t, "../ai/PROMPT.md")} {
		for _, s := range stale {
			if strings.Contains(doc, s) {
				t.Errorf("устаревшая формулировка «%s»", s)
			}
		}
	}
	// Команды владельца из /help есть в инструкции и наоборот.
	for _, cmd := range []string{"/status", "/users", "/forms", "/copies", "/skip", "/unskip", "/first_lesson", "/mentor_add", "/mentor_remove"} {
		if !strings.Contains(denisHelp, cmd) || !strings.Contains(botDoc, cmd) || !strings.Contains(startDoc, cmd) {
			t.Errorf("команда %s описана не везде: /help, bot/README.md, docs/START.md", cmd)
		}
	}
	for _, cmd := range []string{"/forms", "/lesson", "/help"} {
		if !strings.Contains(mentorHelp, cmd) {
			t.Errorf("/help преподавателя: нет %s", cmd)
		}
	}
}
