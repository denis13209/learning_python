package main

// Экраны бота для документации: настоящий код бота проходит сценарии, а всё, что видно в чатах,
// сохраняется в JSON. Из этого файла рисуются макеты для ТЗ и docs/bot-screens.md, поэтому
// макеты не могут разойтись с тем, что бот делает на самом деле.
//
// Запуск: SCREENS_OUT=/tmp/screens.json go test -run TestScreens ./...

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

type screen struct {
	ID     string  `json:"id"`
	Who    string  `json:"who"` // mentor / denis
	Title  string  `json:"title"`
	Note   string  `json:"note"`
	Events []event `json:"events"`
}

const exampleBrief = `# К занятию 2027-02-08

> Сводка ИИ-преподавателя за 01.02–07.02 (с прошлого занятия по воскресенье). Как читать — в конце.

**Коротко:** T01 пройдена, T02 «Git для учебного репозитория» начата; ДЗ решено полностью.

**Что нужно от вас на занятии:** проверить вживую понимание веток — в задачах путал ` + "`checkout`" + ` и ` + "`switch`" + `; решить, идём ли дальше в T03.

**🔴 Знания:** проблем нет — действий не требуется
**🟡 График:** по плану

**Неделя в цифрах**
- занимался 8 ч 40 мин при плане 7–10,5 ч, дней с занятиями: 6 из 7 (неделю назад 7 ч 20 мин, 5 из 7)
- задач решено: 31, с первой попытки — 24 (77 %) (↑ неделю назад было 64 %)
- повторение старых тем — задач: 6, без ошибок — 100 % (как неделю назад)
- ошибок: новых 3, разобрано и закрыто 2; ошибок в старых темах: 0
- чаще всего ошибается за 4 недели: внимательность к требованиям — 3 из 5
- график: идёт по плану; готов к junior по прогнозу — 20.12.2027
- подача материала: обычная

**ДЗ от 01.02:** решено полностью 05.02, отчёт с решением был в боте

**Вердикт по теме T01 «Рабочее место и первая программа»: ✅ пройдена**
- понятия: освоено 4 из 4 — запуск скрипта, print, ошибки интерпретатора, venv: по 3–4 задачи подряд без ошибок, от простой до рабочей (T01-03…T01-19)
- итоговая проверка темы: 5 задач, из них 2 уровня собеседования — без ошибок с 1-й попытки, 04.02
- проверка в другой день без подготовки: пройдена 06.02

**Следующая тема:** T02 «Git для учебного репозитория» — начата с ИИ, освоено 2 из 5 понятий

**По вашим записям**
- 01.02, сложность «путается в путях к файлам» → 4 задачи на относительные пути → отработано

**Анализ ИИ** — для вашего решения, не указание; у каждого вывода основание
- ветки — главный риск T02: 2 ошибки из 3 про переключение веток — основание: E002, E003
- рекомендую начать занятие с: живого переключения веток в терминале — основание: E003 открыта

**По дням**
- 01.02 · 75 мин · T01: установка, первый скрипт · —
- 02.02 · 80 мин · T01: ошибки интерпретатора · —
- 03.02 · 90 мин · T01: venv, экзамен · —

**Подробно по теме:** https://github.com/denis13209/learning_python/blob/main/ai/topics/T02.md — все задания, попытки и ошибки текущей темы

**Как читать.** «С первой попытки» — решение сразу прошло все проверки. «Понятие освоено» — серия задач без единой ошибки на трёх уровнях сложности, последняя — как на работе тестировщика. Подробно: https://github.com/denis13209/learning_python/blob/main/mentor/README.md#как-читать-сводку`

func TestScreens(t *testing.T) {
	out := os.Getenv("SCREENS_OUT")
	if out == "" {
		t.Skip("SCREENS_OUT не задан")
	}
	var screens []screen
	shot := func(r *rig, from int, id, who, title, note string) {
		chat := mentor
		if who == "denis" {
			chat = denis
		}
		var ev []event
		r.tg.mu.Lock()
		for _, e := range r.tg.timeline[from:] {
			if e.Chat == chat {
				ev = append(ev, e)
			}
		}
		r.tg.mu.Unlock()
		screens = append(screens, screen{ID: id, Who: who, Title: title, Note: note, Events: ev})
	}
	mark := func(r *rig) int { r.tg.mu.Lock(); defer r.tg.mu.Unlock(); return len(r.tg.timeline) }

	// ---------- Подключение и утверждение программы
	{
		r := newRig(t)
		r.b.st.Approval = Approval{}
		r.b.st.MentorID, r.b.st.MentorName, r.b.st.MentorStarted = 0, "", false
		r.at(1, "09:00")
		r.say(999, "/start") // посторонний нашёл бота — тишина
		m := mark(r)
		r.say(denis, "/mentor_add")
		r.shareUser(denis, mentor, "Иван", "Петров", "ivan_aqa")
		r.click(denis, "madd:ok")
		r.say(denis, "/users")
		m1 := mark(r)
		r.say(mentor, "/start")
		r.say(denis, "/users")
		shot(r, m, "d-access", "denis", "Денис добавляет преподавателя", "Только Денис добавляет участников: кнопка «Выбрать преподавателя» открывает стандартный выбор Telegram — его чаты и контакты с поиском. Запасные способы — контакт (скрепка → Контакт) или /mentor_add ID Имя. Посторонним, нашедшим бота поиском, бот не отвечает вовсе — и Денису о них ничего не приходит.")
		shot(r, m1, "m-access", "mentor", "Преподаватель нажимает «Старт»", "Первое сообщение — памятка «Бот занятий Дениса…», сразу за ней — запрос на утверждение программы.")
		m = mark(r)
		m1x := m
		r.click(mentor, "appr:edit")
		r.say(mentor, "T10 — добавить задачи на dict comprehension")
		shot(r, m, "m-approve-edit", "mentor", "Предложить правку программы", "Правка записывается в mentor/approval.md и уходит Денису.")
		m2 := mark(r)
		r.click(mentor, "appr:yes")
		r.click(mentor, "appr:confirm")
		r.click(mentor, "appr:edit")
		shot(r, m2, "m-approve", "mentor", "Утверждение программы", "Двойное подтверждение. После утверждения кнопки больше ничего не меняют.")
		shot(r, m1x, "d-approve", "denis", "Денису: правка и утверждение", "Денис узнаёт о каждой правке и об утверждении.")
	}
	// ---------- Понедельник: посещение и сводка
	{
		r := newRig(t)
		r.gh.files["mentor/briefs/2027-02-08.md"] = exampleBrief
		r.at(8, "10:00")
		m := mark(r)
		r.click(mentor, "att:2027-02-08:yes")
		r.tg.mu.Lock()
		// вопрос «Будете?» ушёл до отметки — покажем его тоже
		r.tg.mu.Unlock()
		shot(r, m-1, "m-monday", "mentor", "Понедельник 10:00: «Будете?» и сводка", "Сводка приходит сразу после «Буду» — первые две строки отвечают на вопрос «что главное и что нужно от меня».")
		r.at(8, "10:30")
		r.click(denis, "att:2027-02-08:yes")
		shot(r, 0, "d-monday", "denis", "Понедельник: вопрос Денису", "Повтор в 14:00 — только тому, кто не ответил. До 16:00 ответ можно изменить.")
	}
	{
		r := newRig(t)
		r.at(1, "10:00")
		m := mark(r)
		r.click(mentor, "att:2027-02-01:no")
		r.say(mentor, "заболел")
		r.later(time.Minute)
		r.click(mentor, "hw:2027-02-01:fill")
		r.say(mentor, "Напишите функцию, которая считает стаж в месяцах")
		r.click(mentor, "f:p:asis")
		r.click(mentor, "f:nomore")
		r.click(mentor, "f:v:2027-02-08")
		r.click(mentor, "f:send")
		shot(r, m, "m-cancel", "mentor", "Отказ от занятия и ДЗ без занятия", "Причина попадает в журнал посещений. Если занятия не будет — бот предлагает выдать ДЗ.")
		shot(r, m, "d-cancel", "denis", "Денису: преподаватель не сможет", "Второму участнику — итоговое решение через минуту: случайные переключения не превращаются в поток сообщений.")
	}
	{
		r := newRig(t)
		r.at(1, "10:00")
		r.click(denis, "att:2027-02-01:yes")
		r.at(1, "18:20")
		r.click(denis, "att:2027-02-01:no")
		r.say(denis, "срочный выезд на прод")
		r.at(1, "18:30")
		r.at(1, "18:31")
		r.click(denis, "att:2027-02-01:yes")
		shot(r, 0, "d-lock", "denis", "18:30: отметка зафиксирована", "До 16:00 ответ меняется свободно, с 16:00 до 18:30 — только форс-мажор с причиной. В 18:30 кнопки исчезают из всех сообщений с вопросом; старая кнопка из истории чата ничего не меняет.")
	}
	// ---------- Анкета
	{
		r := newRig(t)
		r.at(1, "10:00")
		r.click(denis, "att:2027-02-01:yes")
		r.click(mentor, "att:2027-02-01:yes")
		m := mark(r)
		r.at(1, "18:55")
		r.click(mentor, "form:2027-02-01:start")
		r.click(mentor, "f:t:1")
		r.say(mentor, "установили Python и venv\nразобрали ошибки интерпретатора\nрешили 3 задачи на print")
		r.say(mentor, "путается в относительных путях к файлам")
		r.click(mentor, "f:p:ai")
		r.click(mentor, "f:p:g2")
		r.say(mentor, "Калькулятор стажа: ввод лет и месяцев, вывод итога в месяцах")
		r.say(mentor, "ввод через input()\nпри вводе букв — понятное сообщение об ошибке")
		r.click(mentor, "f:more")
		r.say(mentor, "Скрипт выводит путь к текущей папке и список файлов в ней")
		r.click(mentor, "f:p:asis")
		r.click(mentor, "f:nomore")
		r.click(mentor, "f:v:2027-02-08")
		shot(r, m, "m-form", "mentor", "Анкета 18:55: шесть шагов", "Под каждым шагом — подсказка, что писать; частые ответы — кнопками. В конце — предпросмотр.")
		m = mark(r)
		r.click(mentor, "f:send")
		r.click(mentor, "res:2027-02-01:add")
		r.click(mentor, "res:2027-02-01:add_note")
		r.say(mentor, "на следующем занятии — Git с нуля")
		shot(r, m, "m-form-sent", "mentor", "Анкета отправлена: дополнить или отозвать", "«Дополнить» дописывает в тот же файл с отметкой времени; «Отозвать» удаляет запись из репозитория.")
		shot(r, 0, "d-form", "denis", "Денису: занятие записано, ДЗ выдано", "Денис получает тему, задания и ссылку на файл занятия.")
	}
	{
		r := newRig(t)
		r.at(1, "10:00")
		r.click(denis, "att:2027-02-01:yes")
		r.click(mentor, "att:2027-02-01:yes")
		m := mark(r)
		r.at(1, "18:55")
		r.at(1, "20:00")
		r.at(2, "10:00")
		shot(r, m, "m-remind", "mentor", "Анкета не заполнена: 20:00 и критическое", "Анкету заполняет только преподаватель: ни Денис, ни ИИ её не заменяют.")
		shot(r, m, "d-remind", "denis", "Денису: анкета не заполнена", "Сразу после критического напоминания — сообщение Денису, чтобы он связался с преподавателем.")
	}
	// ---------- Сроки правок и прошлые анкеты
	{
		r := newRig(t)
		r.at(1, "18:55")
		submitForm(r, "2027-02-01")
		m := mark(r)
		r.at(1, "23:10")
		r.click(mentor, "res:2027-02-01:revoke")
		r.at(2, "19:30")
		r.click(mentor, "res:2027-02-01:revoke")
		m1 := mark(r)
		r.at(8, "17:59")
		m2 := mark(r)
		r.at(8, "18:00")
		r.click(mentor, "res:2027-02-01:add")
		r.tg.mu.Lock()
		// понедельничные вопросы между этими моментами к теме экрана не относятся
		r.tg.timeline = append(append([]event{}, r.tg.timeline[:m1]...), r.tg.timeline[m2:]...)
		r.tg.mu.Unlock()
		shot(r, m, "m-edit-windows", "mentor", "Сроки правок анкеты", "Дополнить — с 10:00 до 22:00 до начала следующего занятия (не дольше 8 дней), отозвать — с 10:00 до 22:00 в течение суток. Потом запись окончательная: кнопки исчезают, правки не принимаются ни от кого.")
	}
	{
		r := newRig(t)
		for d := 1; d <= 22; d += 7 {
			date := time.Date(2027, 2, d, 0, 0, 0, 0, msk)
			r.now = time.Date(2027, 2, d, 18, 55, 0, 0, msk)
			r.b.Tick(context.Background())
			submitForm(r, date.Format("2006-01-02"))
		}
		r.gh.files["mentor/briefs/2027-03-01.md"] = "# К занятию 2027-03-01\n\n**Коротко:** T02 пройдена, ДЗ решено полностью."
		r.now = time.Date(2027, 3, 1, 10, 0, 0, 0, msk)
		m := mark(r)
		r.b.Tick(context.Background())
		r.click(mentor, "att:2027-03-01:yes")
		r.click(mentor, "fv:2027-02-22")
		r.click(mentor, "fl:0")
		r.click(mentor, "fv:2027-02-01")
		shot(r, m, "m-forms", "mentor", "Прошлые анкеты: после сводки и по /forms", "Под сводкой — кнопки «Ваша анкета от …» и «Все мои анкеты». Анкета показывается целиком, только для чтения; кнопки правок — пока срок не истёк.")
	}
	// ---------- Отчёт о решённом ДЗ
	{
		r := newRig(t)
		putResult(r, "2027-02-01", 2)
		var hr HWResult
		_ = json.Unmarshal([]byte(r.gh.files["homework/2027-02-01/result.json"]), &hr)
		hr.AcceptedAt = "05.02.2027 21:40"
		hr.Summary = "задание 2 — с 3-й попытки: путал относительный и абсолютный путь; закрыто подводящими задачами"
		hr.Tasks[0].Text, hr.Tasks[0].Attempts = "Калькулятор стажа: ввод лет и месяцев, вывод итога в месяцах", 1
		hr.Tasks[1].Text, hr.Tasks[1].Attempts = "Скрипт выводит путь к текущей папке и список файлов в ней", 3
		hr.Tasks[0].Run, hr.Tasks[0].Output = "python task_1.py", "Лет: 2\nМесяцев: 5\nСтаж: 29 мес."
		hr.Tasks[1].Run, hr.Tasks[1].Output = "python task_2.py", "/home/denis/learning_python/homework/2027-02-01\ntask_1.py\ntask_2.py"
		raw, _ := json.Marshal(hr)
		r.gh.files["homework/2027-02-01/result.json"] = string(raw)
		r.gh.files["homework/2027-02-01/task_1.py"] = "years = int(input(\"Лет: \"))\nmonths = int(input(\"Месяцев: \"))\nprint(f\"Стаж: {years * 12 + months} мес.\")\n"
		r.gh.files["homework/2027-02-01/task_2.py"] = "from pathlib import Path\n\nhere = Path.cwd()\nprint(here)\nfor item in sorted(here.iterdir()):\n    print(item.name)\n"
		r.at(5, "21:40") // принято вечером
		r.at(6, "10:01") // отчёт — утром
		m := 0
		r.click(mentor, "hwr:2027-02-01:show")
		r.click(mentor, "hwr:2027-02-01:review")
		r.say(mentor, "во втором задании — обработать пустую папку")
		shot(r, m, "m-hw", "mentor", "Отчёт о решённом ДЗ и решение", "Отчёт — только когда ИИ принял все задания. Принято после 20:00 — отчёт в 10:01 следующего дня. Код — блоком, длинный — файлом.")
		shot(r, m, "d-hw", "denis", "Денису: замечание к ДЗ", "Замечание сохраняется в homework/…/review.md, ИИ-преподаватель прорабатывает его с Денисом.")
	}
	// ---------- Границы прав и сбои
	{
		r := newRig(t)
		r.at(1, "10:00")
		r.at(1, "12:00")
		r.say(mentor, "/status")
		r.say(mentor, "/copies on")
		r.say(mentor, "/help")
		shot(r, 0, "m-rights", "mentor", "Права преподавателя", "Команды управления у преподавателя не работают — только у Дениса.")
	}
	{
		r := newRig(t)
		r.at(1, "10:00")
		r.click(denis, "att:2027-02-01:yes")
		r.at(1, "12:00")
		r.say(denis, "/help")
		r.say(denis, "/status")
		r.say(denis, "/copies on")
		r.say(denis, "/skip 15.02 отпуск")
		shot(r, 0, "d-admin", "denis", "Управление ботом — только у Дениса", "Команды владельца: статус, копии, пропуск занятия, дата старта, отключение преподавателя.")
	}
	{
		r := newRig(t)
		r.at(1, "09:00")
		m := mark(r)
		r.at(2, "08:30") // сервер не работал весь понедельник
		shot(r, m, "m-missed", "mentor", "Сервер не работал в понедельник", "Бот сам замечает пропущенный понедельник и спрашивает, было ли занятие.")
		r.click(mentor, "miss:2027-02-01:no")
		shot(r, m, "d-alerts", "denis", "Денису: предупреждения о сбоях", "Сбой сервера, блокировка бота, истекающий токен, нет сводки — Денис узнаёт сразу и получает команду, что сделать.")
	}
	{
		r := newRig(t)
		delete(r.gh.files, "mentor/briefs/2027-02-08.md")
		r.gh.expires = "2027-02-15 09:00:00 UTC"
		r.at(1, "10:00")
		r.click(denis, "att:2027-02-01:yes")
		m0 := mark(r)
		r.at(1, "12:00")
		r.at(7, "21:00")
		r.tg.blocked = map[int64]bool{mentor: true}
		r.at(8, "10:00")
		r.tg.blocked = nil
		r.gh.unauth = true
		r.click(denis, "att:2027-02-08:no")
		r.say(denis, "командировка")
		r.later(time.Minute)
		r.gh.unauth = false
		shot(r, m0, "d-alerts2", "denis", "Денису: сводки нет, бот заблокирован, токен", "Каждое предупреждение — с причиной и командой, что сделать. Одно и то же — не чаще раза в несколько часов.")
	}

	raw, _ := json.MarshalIndent(screens, "", " ")
	if err := os.WriteFile(out, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}
