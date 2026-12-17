"""Эмулятор ИИ-преподавателя для сквозного теста цепочки (bot/e2e_chain_test.go).

Ведёт записи в репозитории строго по ai/PROMPT.md, ai/ASSESSMENT.md и шаблонам: журналы тем, ошибки, STATE,
PROGRESS, решения ДЗ, result.json, сводку наставнику. Цифры берёт у НАСТОЯЩИХ ai/scripts/progress.py и
metrics.py, сводку проверяет НАСТОЯЩИМ validate_brief.py — так тест проверяет и аналитику.

Параллельно ведёт «истину» (.e2e/truth.json): что на самом деле происходило по дням. По ней цифры METRICS
сверяются независимо от metrics.py (оракул).

Запуск:  python3 ai_teacher.py --root <копия репозитория> <day|brief|parse-lesson> < plan.json
Ответ — JSON в stdout.
"""
from __future__ import annotations

import argparse
import datetime as dt
import json
import re
import subprocess
import sys
from pathlib import Path

ROOT: Path = Path(".")
TRUTH: dict = {}
REPO_URL = "https://github.com/denis13209/learning_python/blob/main"

CAT_WORDS = {
    "ATT": "внимательность к требованиям", "SYN": "синтаксис", "TYPE": "типы", "LOG": "логика",
    "CONC": "понимание", "IDIOM": "стиль Python", "ERR": "обработка ошибок", "TEST": "тесты",
    "TOOL": "инструменты", "PROC": "процесс сдачи", "MENT": "замечание наставника",
}


# ---------------------------------------------------------------- даты

def d(s: str) -> dt.date:
    if re.fullmatch(r"\d{4}-\d{2}-\d{2}", s):
        return dt.date.fromisoformat(s)
    return dt.datetime.strptime(s, "%d.%m.%Y").date()


def dmy(x: dt.date | str) -> str:
    x = d(x) if isinstance(x, str) else x
    return x.strftime("%d.%m.%Y")


def dm(x: dt.date | str) -> str:
    x = d(x) if isinstance(x, str) else x
    return x.strftime("%d.%m")


# ---------------------------------------------------------------- истина

def load_truth() -> None:
    global TRUTH
    p = ROOT / ".e2e" / "truth.json"
    if p.exists():
        TRUTH = json.loads(p.read_text(encoding="utf-8"))
    else:
        TRUTH = {"tasks": [], "sessions": [], "errors": {}, "labels": {}, "next_err": 1, "items": {},
                 "current": "T01", "lessons": {}, "hw": {}, "reviews_seen": {}, "notes": [],
                 "spaced": {}, "delayed": {}, "last_lesson_read": "", "read_at": ""}


def save_truth() -> None:
    p = ROOT / ".e2e" / "truth.json"
    p.parent.mkdir(exist_ok=True)
    p.write_text(json.dumps(TRUTH, ensure_ascii=False, indent=1), encoding="utf-8")


# ---------------------------------------------------------------- программа

def program_items() -> list[tuple[str, str]]:
    """(ID, название) в порядке PROGRESS.md."""
    out = []
    for m in re.finditer(r"^\| ([TAREPWKM]\d\d) \| \[([^\]]+)\]", (ROOT / "PROGRESS.md").read_text(encoding="utf-8"), re.M):
        out.append((m[1], m[2]))
    return out


def item_name(item: str) -> str:
    return dict(program_items()).get(item, item)


def item_concepts(item: str) -> list[str]:
    for p in sorted((ROOT / "program").glob("phase-*.md")):
        text = p.read_text(encoding="utf-8")
        m = re.search(rf"^## {item}\. .*?$(.*?)(?=^## |\Z)", text, re.M | re.S)
        if m:
            sec = m[1].split("**Понятия по порядку изучения:**", 1)
            if len(sec) == 2:
                return [re.sub(r"^\d+\.\s*", "", ln.strip()) for ln in sec[1].splitlines()
                        if re.match(r"^\d+\.\s", ln.strip())]
    return []


def item_info(item: str) -> dict:
    it = TRUTH["items"].setdefault(item, {"started": "", "closed": "", "concepts": {}, "n": 0,
                                           "exam": [], "delayed": [], "decision": ""})
    return it


def plan_dates(item: str) -> tuple[str, str]:
    m = re.search(rf"^\| {item} \|[^|]*\|[^|]*\| (\d\d\.\d\d\.\d{{4}}) \| (\d\d\.\d\d\.\d{{4}}) \|",
                  (ROOT / "PROGRESS.md").read_text(encoding="utf-8"), re.M)
    return (m[1], m[2]) if m else ("", "")


# ---------------------------------------------------------------- чтение анкеты (независимо от кода бота)

def parse_lesson(md: str) -> dict:
    """Разбор mentor/lessons/ГГГГ-ММ-ДД.md так, как описано в ai/PROMPT.md, раздел 8."""
    lines = md.rstrip("\n").split("\n")
    m = re.match(r"^# Занятие (\d{4}-\d{2}-\d{2})(?: · (.+))?$", lines[0])
    if not m:
        raise ValueError(f"заголовок: {lines[0]!r}")
    out = {"date": m[1], "topic": m[2] or "", "status": "", "edited": "", "done": [], "difficulties": [], "plan": [],
           "grade": "", "tasks": [], "due": "", "additions": {}, "note": []}
    keys = {"Что прошли": "done", "Сложности у Дениса": "difficulties", "План устранения": "plan",
            "Оценка темы наставником": "grade", "ДЗ": "hw", "Комментарий": "note"}
    sec = ""
    in_crit = False
    for ln in lines[1:]:
        if ln.startswith("## "):
            sec = keys[ln[3:]]
            in_crit = False
            continue
        st = re.match(r"^\| (Состоялось|Не состоялось — ДЗ выдано без занятия) \| ([^|]+) \| ([^|]+) \|$", ln)
        if not sec and st:
            out["status"], out["edited"] = st[1], st[3].strip()
            continue
        if not sec:
            continue
        add = re.match(r"^- _Дополнено (\d\d\.\d\d \d\d:\d\d):_ (.*)$", ln)
        if add:
            out["additions"].setdefault(sec, []).append({"at": add[1], "text": add[2]})
            if sec in ("done", "difficulties", "plan"):
                out[sec].append(add[2])
            continue
        if sec in ("done", "difficulties", "plan") and ln.startswith("- "):
            out[sec].append(ln[2:])
        elif sec == "grade" and ln.strip():
            out["grade"] = ln.strip()
        elif sec == "hw":
            due = re.match(r"^\*\*Срок:\*\* (\d{4}-\d{2}-\d{2}) · \*\*Заданий:\*\* (\d+)$", ln)
            if due:
                out["due"] = due[1]
                continue
            t = re.match(r"^### Задание (\d+)$", ln)
            if t:
                out["tasks"].append({"text": "", "criteria": []})
                in_crit = False
                continue
            if not out["tasks"]:
                continue
            if ln == "**Критерии приёмки:**":
                in_crit = True
                continue
            if in_crit:
                if ln.startswith("- [ ] "):
                    out["tasks"][-1]["criteria"].append(ln[6:])
                continue
            if ln.strip() or out["tasks"][-1]["text"]:
                out["tasks"][-1]["text"] += ln.lstrip("\\") + "\n"
    for t in out["tasks"]:
        t["text"] = t["text"].strip()
    return out


# ---------------------------------------------------------------- записи

def new_error(spec: dict, item: str, day: str, where: str) -> str:
    label = spec.get("label") or f"auto{TRUTH['next_err']}"
    eid = f"E{TRUTH['next_err']:03d}"
    TRUTH["next_err"] += 1
    TRUTH["errors"][eid] = {"cat": spec.get("cat", "ATT"), "flags": spec.get("flags") or [], "status": "Открыта",
                            "item": item, "where": where, "opened": day, "closed": "", "repeats": 0,
                            "summary": spec.get("summary", "ошибка"), "source": spec.get("source", ""),
                            "drill": [], "controls": 0, "label": label, "origin": spec.get("origin", "")}
    TRUTH["labels"][label] = eid
    return eid


def eid_of(label: str) -> str:
    return TRUTH["labels"].get(label, label)


def add_task(item: str, day: str, spec: dict) -> str:
    it = item_info(item)
    it["n"] += 1
    tid = f"{item}-{it['n']:02d}"
    errs = []
    if spec.get("repeat"):
        eid = eid_of(spec["repeat"])
        e = TRUTH["errors"][eid]
        e["repeats"] += 1
        e["status"] = "Открыта"
        e["controls"] = 0
        errs.append(eid)
    if spec.get("err"):
        errs.append(new_error(spec["err"], spec["err"].get("item", item), day, tid))
    kind = spec.get("kind", "с нуля")
    if spec.get("review_of"):
        kind = f"повторение {spec['review_of']}"
        sp = TRUTH["spaced"].get(spec["review_of"])
        if sp:
            sp["results"].append("✅" if spec.get("mark", "✅") == "✅" else "❌")
            if spec.get("mark", "✅") == "✅":
                steps = [3, 7, 21, 60]
                i = steps.index(sp["step"])
                if i + 1 < len(steps):
                    sp["step"] = steps[i + 1]
                    sp["next"] = dmy(d(sp["closed"]) + dt.timedelta(days=sp["step"]))
                else:
                    del TRUTH["spaced"][spec["review_of"]]
            else:  # ошибка в закрытой теме — график заново с 3 дней от даты ошибки
                sp["closed"], sp["step"] = dmy(d(day)), 3
                sp["next"] = dmy(d(day) + dt.timedelta(days=3))
    TRUTH["tasks"].append({"id": tid, "item": item, "date": day, "level": spec.get("level", "У2"), "kind": kind,
                           "mark": spec.get("mark", "✅"), "errors": errs, "concept": spec.get("concept", 0)})
    if spec.get("concept"):
        it["concepts"][str(spec["concept"])] = it["concepts"].get(str(spec["concept"]), "🟡")
    return tid


def concept_status(item: str, idx: int) -> str:
    return item_info(item)["concepts"].get(str(idx), "⬜")


def render_topic(item: str) -> None:
    it = item_info(item)
    concepts = item_concepts(item)
    p_start, p_end = plan_dates(item)
    kind = "Алгоритмы" if item.startswith("A") else "Тема"
    tasks = [t for t in TRUTH["tasks"] if t["item"] == item]
    sess = [s for s in TRUTH["sessions"] if s["item"] == item]
    cur = next((i + 1 for i in range(len(concepts)) if concept_status(item, i + 1) != "✅"), None)
    open_e = [k for k, e in TRUTH["errors"].items() if e["item"] == item and e["status"] != "Закрыта"]
    out = [f"# {item}. {item_name(item)}", "",
           f"- **Вид:** {kind}",
           f"- **Фаза:** 1 · **План:** {p_start} — {p_end} · **Факт:** {it['started'] or '—'} — {it['closed'] or '—'}",
           "- **Тип закрытия:** экзамен «код»", "", "## Текущее состояние", "",
           f"- **Понятие в работе:** {f'{cur}. {concepts[cur - 1]}' if cur else 'все освоены'}",
           f"- **Последнее принятое задание:** {tasks[-1]['id'] if tasks else '—'}",
           f"- **Открытые ошибки по пункту:** {', '.join(open_e) or 'нет'}",
           f"- **Следующий шаг:** {'пункт закрыт' if it['closed'] else 'продолжить по порядку'}", "",
           "## Понятия", "", "| № | Понятие | Статус | Серия (ID заданий) |", "|---|---|---|---|"]
    for i, c in enumerate(concepts, 1):
        ser = [t["id"] for t in tasks if t["concept"] == i and t["mark"] == "✅" and t["level"] in ("У2", "У3", "У4")][-3:]
        out.append(f"| {i} | {c} | {concept_status(item, i)} | {', '.join(ser) or '—'} |")
    out += ["", "## Занятия", "", "| Дата | Минут | С кем | Что пройдено |", "|---|---|---|---|"]
    for s in sess:
        out.append(f"| {s['date']} | {s['minutes']} | {s['who']} | {s['what']} |")
    out += ["", "«С кем»: ИИ / наставник.", "", "## Задания", "",
            "| ID | Дата | Уровень | Тип | Отметка | Ошибки |", "|---|---|---|---|---|---|"]
    for t in tasks:
        out.append(f"| {t['id']} | {t['date']} | {t['level']} | {t['kind']} | {t['mark']} | {', '.join(t['errors']) or '—'} |")
    out += ["", "## Экзамен", "", "| Попытка | Дата | Заданий | Результат | Ошибки |", "|---|---|---|---|---|"]
    for i, x in enumerate(it["exam"], 1):
        out.append(f"| {i} | {x['date']} | {x['n']} | {x['result']} | {x.get('errors') or '—'} |")
    out += ["", "## Отложенная проверка", "", "| Дата | Задания | Результат |", "|---|---|---|"]
    for x in it["delayed"]:
        out.append(f"| {x['date']} | {x['ids']} | {x['result']} |")
    out += ["", "## Решение", "", it["decision"] or "> Заполняется при закрытии (ASSESSMENT.md, раздел 4).", ""]
    p = ROOT / "ai" / "topics" / f"{item}.md"
    p.write_text("\n".join(out), encoding="utf-8")


def render_errors() -> None:
    open_, ctrl, closed = [], [], []
    for eid, e in sorted(TRUTH["errors"].items()):
        flags = "".join(f"{f} · " for f in e["flags"])
        if e["status"] == "Закрыта":
            cat = (" · ".join(e["flags"] + [e["cat"]]))
            closed.append(f"| {eid} | {cat} | {e['item']} | {e['summary']} | {e['opened']} | {e['closed']} | {e['repeats']} |")
            continue
        block = [f"### {eid} · {flags}{e['cat']} · {e['status']}",
                 f"- **Пункт / задание:** {e['item']} / {e['where']}"]
        if e["source"]:
            block.append(f"- **Тема-источник:** {e['source']}")
        block += [f"- **Дата:** {e['opened']}", f"- **Суть:** {e['summary']}",
                  "- **Требовалось / было:** см. журнал темы",
                  f"- **Причина:** {e['summary']}",
                  f"- **Проработка:** {', '.join(e['drill']) or '—'}",
                  f"- **Повторов:** {e['repeats']}",
                  f"- **Контроль:** {'нужно ещё ' + str(max(0, (2 if e['repeats'] else 1) - e['controls'])) if e['status'] == 'На контроле' else '—'}", ""]
        (open_ if e["status"] == "Открыта" else ctrl).extend(block)
    text = ("# Ошибки в работе\n\n> Только то, что ещё предстоит проработать. Формат и правила — в [README.md](README.md). "
            "Проработанные ошибки переносятся в [CLOSED.md](CLOSED.md).\n\n## Открытые\n\n" +
            ("\n".join(open_) if open_ else "_Нет._\n") + "\n## На контроле\n\n" + ("\n".join(ctrl) if ctrl else "_Нет._\n"))
    (ROOT / "ai" / "errors" / "OPEN.md").write_text(text, encoding="utf-8")
    c = ("# Проработанные ошибки\n\n> Архив: одна строка на ошибку. Формат и правила — в [README.md](README.md).\n\n"
         "| ID | Категория | Пункт | Суть | Открыта | Закрыта | Повторов |\n|---|---|---|---|---|---|---|\n" +
         "".join(x + "\n" for x in closed))
    (ROOT / "ai" / "errors" / "CLOSED.md").write_text(c, encoding="utf-8")


def render_student() -> None:
    """STUDENT.md, «Наблюдения»: строка на наблюдение с доказательством (PROMPT, раздел 3, шаг 5)."""
    p = ROOT / "ai" / "STUDENT.md"
    text = p.read_text(encoding="utf-8")
    head, rest = text.split("## Наблюдения", 1)
    intro = rest.split("| Дата |", 1)[0]
    rows = "".join(f"| {o['date']} | {o['text']} | {o['proof']} |\n" for o in TRUTH.get("observations", []))
    p.write_text(head + "## Наблюдения" + intro + "| Дата | Наблюдение | Доказательство |\n|---|---|---|\n" + rows,
                 encoding="utf-8")


def metrics_mode() -> str:
    m = re.search(r"Режим подачи по расчёту \| \*\*(.+?)\*\*", (ROOT / "ai" / "METRICS.md").read_text(encoding="utf-8"))
    return m[1] if m else "Обычный"


def render_state(mode: str) -> None:
    cur = TRUTH["current"]
    it = item_info(cur)
    open_n = sum(e["status"] == "Открыта" for e in TRUTH["errors"].values())
    ctrl_n = sum(e["status"] == "На контроле" for e in TRUTH["errors"].values())
    hw_open = [k for k, v in TRUTH["hw"].items() if not v.get("result")]
    status = "в работе" if it["started"] else "не начат"
    out = ["# STATE — где Денис сейчас", "", "> Ведёт ИИ-преподаватель. Обновляется в конце каждого занятия.", "",
           "## Сейчас", "", "| Параметр | Значение |", "|---|---|",
           f"| Текущий пункт | {cur} — {item_name(cur)} ({status}) |",
           "| Текущее понятие | — |",
           "| Отставание от плана | см. PROGRESS.md (минус — опережение; считает `ai/scripts/progress.py`) |",
           f"| Режим подачи | {mode} (ASSESSMENT.md, раздел 9) |",
           "| Удержание за 14 дней | см. METRICS.md |",
           f"| Последнее занятие с ИИ | {TRUTH['sessions'][-1]['date'] if TRUTH['sessions'] else '—'} |",
           "| Следующий шаг | по журналу темы |", "",
           "## Наставник", "", "| Параметр | Значение |", "|---|---|",
           f"| Последнее учтённое занятие | {TRUTH['last_lesson_read'] or '—'} |",
           f"| Последнее учтённое занятие — прочитано | {TRUTH['read_at'] or '—'} |",
           f"| ДЗ в работе | {', '.join(hw_open) or 'нет'} |",
           "| Замечания к ДЗ (`homework/*/review.md`) | см. OPEN.md |",
           "| Заметки наставника к проработке | см. OPEN.md |",
           "| Следующее занятие | понедельник, 18:00 МСК |", "", "## Ошибки", "",
           f"Открыто: {open_n} · на контроле: {ctrl_n} — см. [errors/OPEN.md](errors/OPEN.md)", "",
           "## Отложенные проверки", "", "| Пункт | Экзамен сдан | Проверка в занятие от |", "|---|---|---|"]
    for item, x in TRUTH["delayed"].items():
        out.append(f"| {item} | {x['exam']} | {x['due']} |")
    out += ["", "## Назначенные откаты", "", "_Нет._", "", "## Повторение по графику", "",
            "| Пункт | Закрыт | Следующая проверка | Шаг графика | Результаты (3д / 7д / 21д / 60д) |", "|---|---|---|---|---|"]
    for item, x in TRUTH["spaced"].items():
        out.append(f"| {item} | {x['closed']} | {x['next']} | {x['step']} дн. | {' / '.join(x['results']) or '—'} |")
    (ROOT / "ai" / "STATE.md").write_text("\n".join(out) + "\n", encoding="utf-8")


def render_progress() -> None:
    p = ROOT / "PROGRESS.md"
    lines = p.read_text(encoding="utf-8").splitlines()
    for i, ln in enumerate(lines):
        m = re.match(r"^\| ([TAREPWKM]\d\d) \|", ln)
        if not m or m[1] not in TRUTH["items"]:
            continue
        it = TRUTH["items"][m[1]]
        c = [x.strip() for x in ln.strip().strip("|").split("|")]
        c[6] = it["started"]
        c[7] = it["closed"]
        c[8] = "✅" if it["closed"] else ("🟡" if it["started"] else "⬜")
        lines[i] = "|" + "|".join(f" {x} " if x else " " for x in c) + "|"
    p.write_text("\n".join(lines) + "\n", encoding="utf-8")


def run(script: str, *args: str) -> subprocess.CompletedProcess:
    return subprocess.run([sys.executable, "-I", str(ROOT / "ai" / "scripts" / script), *args],
                          cwd=ROOT, capture_output=True, text=True)


def recompute(today: str) -> None:
    r = run("progress.py", "--today", dmy(today))
    if r.returncode:
        raise RuntimeError("progress.py: " + r.stderr)
    r = run("metrics.py", "--root", str(ROOT), "--today", dmy(today))
    if r.returncode:
        raise RuntimeError("metrics.py: " + r.stderr)


def write_all(today: str) -> None:
    for item in TRUTH["items"]:
        if TRUTH["items"][item]["started"]:
            render_topic(item)
    render_errors()
    render_student()
    render_progress()
    render_state(TRUTH.get("mode", "Обычный"))
    recompute(today)
    # Режим подачи — из METRICS (PROMPT.md, раздел 2): записываем расчёт в STATE и пересчитываем ещё раз.
    TRUTH["mode"] = metrics_mode()
    render_state(TRUTH["mode"])
    recompute(today)


# ---------------------------------------------------------------- день занятия

def read_lessons(day: str, now: str) -> list[dict]:
    """Шаг 6 начала чата: новые и дополненные анкеты; сложности наставника — ошибки «замечание наставника»."""
    found = []
    for p in sorted((ROOT / "mentor" / "lessons").glob("????-??-??.md")):
        lesson = parse_lesson(p.read_text(encoding="utf-8"))
        old = TRUTH["lessons"].get(lesson["date"])
        if old and old.get("edited") == lesson["edited"]:
            continue
        TRUTH["lessons"][lesson["date"]] = lesson
        found.append(lesson)
        if lesson["status"] == "Состоялось":
            topic = re.match(r"^([TA]\d\d)\b", lesson["topic"])
            item = topic[1] if topic else TRUTH["current"]
            seen = set(old["difficulties"]) if old else set()
            for i, text in enumerate(lesson["difficulties"], 1):
                if text in seen or text.startswith("Сложностей не было"):
                    continue
                eid = new_error({"label": f"ment-{lesson['date']}-{i}", "cat": "MENT", "summary": text,
                                 "origin": f"{dm(lesson['date'])}, сложность"}, item, dmy(day),
                                f"занятие {lesson['date']}, «Сложности у Дениса»")
                TRUTH["notes"].append({"date": lesson["date"], "kind": "сложность", "text": text, "error": eid})
            item_info(item)
            if not item_info(item)["started"]:
                item_info(item)["started"] = dmy(lesson["date"])
            TRUTH["sessions"].append({"date": dmy(lesson["date"]), "minutes": 60, "who": "наставник", "item": item,
                                      "what": "занятие с наставником"}) if not old else None
        if lesson["tasks"]:
            TRUTH["hw"].setdefault(lesson["date"], {"accepted": {}, "result": ""})
        if lesson["date"] > TRUTH["last_lesson_read"]:
            TRUTH["last_lesson_read"] = lesson["date"]
        TRUTH["read_at"] = now
    # Анкета отозвана — ДЗ по ней недействительно (PROMPT.md, раздел 8).
    for date in list(TRUTH["hw"]):
        if not (ROOT / "mentor" / "lessons" / f"{date}.md").exists() and not TRUTH["hw"][date].get("result"):
            TRUTH["hw"][date]["revoked"] = True
    return found


def read_reviews(day: str) -> list[str]:
    new = []
    for p in sorted((ROOT / "homework").glob("*/review.md")):
        date = p.parent.name
        entries = re.findall(r"^## (\d\d\.\d\d\.\d{4} \d\d:\d\d)\n\n(.+?)$", p.read_text(encoding="utf-8"), re.M)
        seen = TRUTH["reviews_seen"].get(date, 0)
        for at, text in entries[seen:]:
            eid = new_error({"label": f"rev-{date}-{len(new) + seen + 1}", "cat": "MENT", "summary": text,
                             "origin": f"{at[:5]}, замечание к ДЗ"}, TRUTH["current"], dmy(day),
                            f"ДЗ {date}, замечание наставника")
            TRUTH["notes"].append({"date": date, "kind": "замечание к ДЗ", "text": text, "error": eid, "at": at})
            new.append(eid)
        TRUTH["reviews_seen"][date] = len(entries)
    return new


def accept_hw(spec: dict, day: str) -> str:
    """Задания ДЗ приняты; когда приняты все — result.json (PROMPT.md, раздел 6)."""
    date = spec["lesson"]
    lesson = TRUTH["lessons"].get(date)
    hw = TRUTH["hw"].get(date)
    if not lesson or not hw or hw.get("revoked"):
        return ""
    folder = ROOT / "homework" / date
    folder.mkdir(parents=True, exist_ok=True)
    for a in spec["accept"]:
        n = a["n"]
        hw["accepted"][str(n)] = a.get("attempts", 1)
        if a.get("err"):
            new_error(a["err"], TRUTH["current"], dmy(day), f"ДЗ {date}, задание {n}")
        (folder / f"task_{n}.py").write_text(a.get("code", f"print('задание {n}')\n"), encoding="utf-8")
    if len(hw["accepted"]) < len(lesson["tasks"]) or hw.get("result"):
        return ""
    slow = [(int(n), a) for n, a in hw["accepted"].items() if a > 1]
    why = hw.setdefault("why", {})
    for a in spec["accept"]:
        if a.get("err"):
            why[str(a["n"])] = a["err"]["summary"]
    summary = (" ".join(f"Задание {n} далось с {a}-й попытки: {why.get(str(n), 'причина в журнале темы')}; закрыли подводящими задачами."
                        for n, a in sorted(slow)) if slow else "Все задания с первой попытки.")
    res = {"lesson": date, "accepted_at": spec["at"], "summary": summary, "tasks": [
        {"n": i, "text": t["text"], "files": [f"task_{i}.py"], "run": f"python task_{i}.py",
         "output": f"задание {i}", "attempts": hw["accepted"].get(str(i), 1)} for i, t in enumerate(lesson["tasks"], 1)]}
    (folder / "result.json").write_text(json.dumps(res, ensure_ascii=False, indent=2), encoding="utf-8")
    hw["result"] = spec["at"]
    return date


def cmd_day(plan: dict) -> dict:
    day = plan["date"]
    now = plan.get("now", dmy(day) + " 19:00")
    found = read_lessons(day, now)
    reviews = read_reviews(day)
    if plan.get("start"):
        TRUTH["current"] = plan["start"]
        it = item_info(plan["start"])
        it["started"] = it["started"] or dmy(day)
    item = TRUTH["current"]
    if plan["minutes"]:  # продолжение того же занятия (minutes 0) не добавляет строку дня
        TRUTH["sessions"].append({"date": dmy(day), "minutes": plan["minutes"], "who": "ИИ", "item": item,
                                  "what": plan.get("what", "занятие")})
    ids = []
    for spec in plan.get("tasks", []):
        ids.append(add_task(item, dmy(day), spec))
    written = ""
    if plan.get("hw"):
        written = accept_hw(plan["hw"], day)
    for c in plan.get("concepts_reopen", []):
        item_info(item)["concepts"][str(c)] = "🟡"
    for c in plan.get("concepts_done", []):
        item_info(item)["concepts"][str(c)] = "✅"
    for o in plan.get("observe", []):  # похожее — сводится в одну строку с сохранением номеров
        same = next((x for x in TRUTH.setdefault("observations", []) if x["text"] == o["text"]), None)
        proof = ", ".join(eid_of(x) for x in o["proof"])
        if same:
            same["proof"] += ", " + proof
        else:
            TRUTH["observations"].append({"date": dmy(day), "text": o["text"], "proof": proof})
    for label in plan.get("to_control", []):
        e = TRUTH["errors"][eid_of(label)]
        e["status"] = "На контроле"
        e["drill"].append(f"{item}-{item_info(item)['n']:02d}")
    for label in plan.get("control_pass", []):
        e = TRUTH["errors"][eid_of(label)]
        e["controls"] += 1
        if e["controls"] >= (2 if e["repeats"] else 1):
            e["status"], e["closed"] = "Закрыта", dmy(day)
    if plan.get("exam"):
        x = plan["exam"]
        first = item_info(item)["n"] + 1
        for k in range(x["n"]):
            add_task(item, dmy(day), {"level": "У5" if k < x.get("u5", 2) else "У4", "kind": "экзамен",
                                      "mark": x.get("mark", "✅")})
        item_info(item)["exam"].append({"date": dmy(day), "n": x["n"], "result": "сдан" if x.get("mark", "✅") == "✅" else "не сдан"})
        if x.get("mark", "✅") == "✅":
            nxt = d(day) + dt.timedelta(days=1)
            TRUTH["delayed"][item] = {"exam": dmy(day), "due": dmy(nxt)}
        _ = first
    if plan.get("delayed"):
        it_id = plan["delayed"]
        first = item_info(it_id)["n"]
        for k in range(3):
            add_task(it_id, dmy(day), {"level": ["У3", "У4", "У5"][k], "kind": "отложенная проверка", "mark": "✅"})
        item_info(it_id)["delayed"].append({"date": dmy(day), "ids": f"{it_id}-{first + 1:02d}…{it_id}-{first + 3:02d}",
                                            "result": "пройдена"})
        TRUTH["delayed"].pop(it_id, None)
    if plan.get("close"):
        it_id = plan["close"]
        it = item_info(it_id)
        it["closed"] = dmy(day)
        it["decision"] = (f"- [x] Все понятия ✅\n- [x] Нет открытых ошибок по теме\n- [x] Экзамен сдан — {it['exam'][-1]['date']}\n"
                          f"- [x] Отложенная проверка пройдена — {dmy(day)}\n- [x] Обязательный результат — экзамен\n\n"
                          f"Пункт {it_id} закрыт ИИ-преподавателем. Окончательно — после занятия с наставником: его оценка "
                          "главнее, и «Частично» или «Не освоено» вернёт тему в работу.")
        if it_id[0] in "TA":  # по графику повторяются темы T и A (ASSESSMENT, раздел 5)
            TRUTH["spaced"][it_id] = {"closed": dmy(day), "next": dmy(d(day) + dt.timedelta(days=3)), "step": 3, "results": []}
    if plan.get("next"):
        TRUTH["current"] = plan["next"]
        nx = item_info(plan["next"])
        nx["started"] = nx["started"] or dmy(day)
    if plan.get("brief_rename"):
        a, b = plan["brief_rename"]
        src = ROOT / "mentor" / "briefs" / f"{a}.md"
        if src.exists():
            src.rename(ROOT / "mentor" / "briefs" / f"{b}.md")
    write_all(day)
    save_truth()
    return {"tasks": ids, "lessons_read": [{k: v for k, v in x.items()} for x in found], "reviews": reviews,
            "result_written": written, "labels": TRUTH["labels"], "mode": TRUTH["mode"]}


# ---------------------------------------------------------------- сводка

def cut(text: str, n: int) -> str:
    """Сократить по границе слова."""
    if len(text) <= n:
        return text
    return text[:n].rsplit(" ", 1)[0].rstrip(",;:") + "…"


def metrics_text() -> str:
    return (ROOT / "ai" / "METRICS.md").read_text(encoding="utf-8")


def week_lines(metrics: str) -> list[str]:
    m = re.search(r"## Неделя в цифрах — для сводки наставнику\n(.*?)\n## ", metrics, re.S)
    return [ln.strip() for ln in m[1].splitlines() if ln.strip().startswith("- ")] if m else []


def signals(metrics: str) -> list[tuple[str, str, list[str]]]:
    m = re.search(r"## Сигналы для «🔴 Знания»\n(.*?)\*\*Черновик", metrics, re.S)
    out = []
    for ln in (m[1] if m else "").splitlines():
        if ln.startswith("- "):
            code, text = ln[2:].split(" — ", 1)
            out.append((code, text, re.findall(r"E\d+", ln.split("основание:", 1)[-1])))
    return out


def truth_week(today: dt.date) -> dict:
    """Неделя по истине, независимо от metrics.py."""
    start = today - dt.timedelta(days=today.weekday())
    if today.weekday() == 0:  # в понедельник — неделя сегодняшней сводки (прошедшая)
        start -= dt.timedelta(days=7)
    end = start + dt.timedelta(days=6)
    inw = lambda s: start <= d(s) <= min(end, today)  # noqa: E731
    ai = [s for s in TRUTH["sessions"] if s["who"] == "ИИ" and inw(s["date"])]
    tasks = [t for t in TRUTH["tasks"] if inw(t["date"])]
    rev = [t for t in tasks if t["kind"].startswith("повторение")]
    errs = TRUTH["errors"].values()
    return {"minutes": sum(s["minutes"] for s in ai), "days": len({s["date"] for s in ai}),
            "tasks": len(tasks), "first": sum(t["mark"] == "✅" for t in tasks),
            "rev": len(rev), "rev_ok": sum(t["mark"] == "✅" for t in rev),
            "new_err": sum(1 for e in errs if inw(e["opened"])),
            "closed_err": sum(1 for e in errs if e["closed"] and inw(e["closed"])),
            "reg": sum(1 for e in errs if "REG" in e["flags"] and inw(e["opened"]))}


def oracle(metrics: str, today: dt.date) -> list[str]:
    """Цифры METRICS против истины."""
    w = truth_week(today)
    lines = "\n".join(week_lines(metrics))
    probs = []
    want = [f"занимался {w['minutes'] // 60} ч {w['minutes'] % 60:02d} мин", f"дней с занятиями: {w['days']} из 7",
            (f"задач решено: {w['tasks']}, с первой попытки — {w['first']}" if w["tasks"] else "задач решено: 0"),
            f"ошибок: новых {w['new_err']}, разобрано и закрыто {w['closed_err']}; ошибок в старых темах: {w['reg']}"]
    for x in want:
        if x not in lines:
            probs.append(f"METRICS расходится с истиной: ожидалось «{x}»")
    if w["rev"] and f"повторение старых тем — задач: {w['rev']}" not in lines:
        probs.append(f"METRICS расходится с истиной: повторений {w['rev']}")
    if not w["rev"] and "повторение старых тем" in lines:
        probs.append("METRICS: строка о повторении при нуле повторений")
    for bad in ("мало данных", "нет данных", "неделю назад 0 ч 00 мин, 0 из 7"):
        if bad in lines:
            probs.append(f"METRICS: в «Неделе в цифрах» пустая оговорка «{bad}»")
    open_n = sum(e["status"] == "Открыта" for e in TRUTH["errors"].values())
    ctrl_n = sum(e["status"] == "На контроле" for e in TRUTH["errors"].values())
    if f"Открыто: **{open_n}** · на контроле: **{ctrl_n}**" not in metrics:
        probs.append(f"METRICS: открыто/на контроле не {open_n}/{ctrl_n}")
    if "## Согласованность записей\n\nРасхождений нет." not in metrics:
        probs.append("METRICS видит расхождения в записях: " +
                     metrics.split("## Согласованность записей", 1)[1].strip()[:400])
    return probs


def sig_item(code: str, text: str, ids: list[str]) -> str:
    errs = [TRUTH["errors"][i] for i in ids if i in TRUTH["errors"]]
    what = "; ".join(sorted({e["summary"] for e in errs}))[:110]
    ref = ", ".join(ids)
    if code == "REG":
        src = ", ".join(sorted({f"{e['source'] or e['item']} «{item_name(e['source'] or e['item'])}»" for e in errs}))
        return f"- снова ошибается в уже пройденной теме {src}: {what} ({ref}) — проверить вживую на одной задаче"
    if code == "MENT":
        return f"- ваши замечания ещё в работе: «{what}» ({ref}) — действий не требуется, ИИ отрабатывает"
    if code == "REPEAT":
        return f"- одна и та же ошибка повторилась: {what} ({ref}) — спросить на занятии, как он это понимает"
    if code == "EXPL":
        return f"- код верный, а объяснить, почему он работает, не может — риск на собеседовании ({ref}) — попросить объяснить вслух"
    if code.startswith("CLUSTER-"):
        cat = CAT_WORDS.get(code.split("-", 1)[1], "один вид")
        return f"- {len(ids)} ошибки за неделю одного вида — {cat} ({ref}) — действий не требуется, ИИ отрабатывает"
    return f"- {text} ({ref}) — действий не требуется, ИИ отрабатывает"


def cmd_brief(plan: dict) -> dict:
    monday = d(plan["monday"])
    today = d(plan["today"])  # дата, когда ИИ пишет сводку; период сводки — по воскресенье перед занятием
    recompute(plan["today"])
    sunday = monday - dt.timedelta(days=1)
    metrics = metrics_text()
    sigs = signals(metrics)
    week = week_lines(metrics)
    held = sorted(x for x, l in TRUTH["lessons"].items() if l["status"] == "Состоялось" and d(x) < monday)
    since = d(held[-1]) if held else monday - dt.timedelta(days=7)
    cur = TRUTH["current"]
    concepts = item_concepts(cur)
    done_c = sum(concept_status(cur, i + 1) == "✅" for i in range(len(concepts)))
    closed_in = [i for i, it in TRUTH["items"].items() if it["closed"] and since <= d(it["closed"]) <= today]
    worked = sorted({t["item"] for t in TRUTH["tasks"] if since < d(t["date"]) <= today})
    lag = re.search(r"Отставание от плана \| (-?\d+) дн", metrics)
    lag_n = int(lag[1]) if lag else 0
    junior = re.search(r"Junior: план / прогноз \| [\d.]+ / ([\d.]+)", metrics)
    mode = metrics_mode()
    # «Коротко» и «Что нужно»
    if closed_in:
        short = f"пройдены {', '.join(f'{i} «{item_name(i)}»' for i in closed_in)}; сейчас {cur} «{item_name(cur)}», понятий освоено {done_c} из {len(concepts)}."
    else:
        short = f"тема {cur} «{item_name(cur)}» в работе, понятий освоено {done_c} из {len(concepts)}."
    need = []
    if any(c == "REG" for c, _, _ in sigs):
        need.append("проверить вживую тему, где вернулись ошибки (пункты ниже)")
    if any(c == "EXPL" for c, _, _ in sigs):
        need.append("попросить объяснить своё решение вслух")
    need = "; ".join(need) or "ничего особого, занятие по плану"
    red = [sig_item(c, t, ids) for c, t, ids in sigs]
    graf = re.search(r"- 🟡 График: (.+)", metrics)
    graf_t = graf[1] if graf else "по плану"
    # ДЗ
    hw_lines = []
    for date, hw in sorted(TRUTH["hw"].items()):
        if not (since <= d(date) < monday):
            continue
        lesson = TRUTH["lessons"].get(date, {"tasks": []})
        if hw.get("revoked"):
            hw_lines.append(f"**ДЗ от {dm(date)}:** анкета отозвана — ДЗ недействительно, ждём новую")
        elif hw.get("result"):
            hw_lines.append(f"**ДЗ от {dm(date)}:** решено полностью {hw['result'][:5]}, отчёт с решением был в боте")
        else:
            due = lesson.get("due")
            late = (today - d(due)).days if due and d(due) < today else 0
            hw_lines.append(f"**ДЗ от {dm(date)}:** " + (f"просрочено на {late} дн." if late else
                            f"решено {len(hw['accepted'])} из {len(lesson['tasks'])} заданий"))
    for date in held:
        if since <= d(date) < monday and date not in TRUTH["hw"]:
            hw_lines.append(f"**ДЗ от {dm(date)}:** на занятии не выдавалось")
    if not hw_lines:
        hw_lines = [f"**ДЗ от {dm(since)}:** анкета за {dm(since)} не заполнена — ДЗ не выдано"]
    # Что разбирали
    what = []
    for i in worked:
        it = TRUTH["items"][i]
        cs = item_concepts(i)
        n_ok = sum(concept_status(i, k + 1) == "✅" for k in range(len(cs)))
        what.append(f"- {i} «{item_name(i)}» — " + (f"пройдена {dm(it['closed'])}" if it["closed"]
                                                       else f"в работе, понятий освоено {n_ok} из {len(cs)}"))
    revs = sorted({t["kind"].split()[1] for t in TRUTH["tasks"] if t["kind"].startswith("повторение") and since < d(t["date"]) <= today})
    if revs:
        what.append("- повторение: " + ", ".join(f"{r} «{item_name(r)}»" for r in revs))
    # Вердикт — по теме прошлого занятия
    v_item = closed_in[-1] if closed_in else cur
    vi = item_info(v_item)
    vcs = item_concepts(v_item)
    if vi["closed"]:
        verdict = [f"**Вердикт по теме {v_item} «{item_name(v_item)}»: ✅ пройдена**",
                   f"- понятия: освоено {len(vcs)} из {len(vcs)} — каждое: задачи подряд без ошибок, от простой до рабочей задачи тестировщика",
                   f"- итоговая проверка темы: {vi['exam'][-1]['n']} задач, из них 2 уровня собеседования — без ошибок с {len(vi['exam'])}-й попытки, {dm(vi['exam'][-1]['date'])}",
                   f"- проверка в другой день без подготовки: пройдена {dm(vi['delayed'][-1]['date'])}"]
    else:
        left = [vcs[k] for k in range(len(vcs)) if concept_status(v_item, k + 1) != "✅"]
        verdict = [f"**Вердикт по теме {v_item} «{item_name(v_item)}»: ⏸ остаёмся**",
                   f"- понятия: освоено {len(vcs) - len(left)} из {len(vcs)}",
                   f"- если остаёмся: не освоено «{left[0][:60]}»" if left else "- осталась итоговая проверка темы"]
    nxt_status = ("новая, объяснить с нуля" if not done_c and not item_info(cur)["n"] else
                  f"начата с ИИ, освоено {done_c} из {len(concepts)} понятий" if done_c < len(concepts) else
                  "пройдена с ИИ, можно углублять")
    # По вашим записям
    notes = []
    for n in TRUTH["notes"]:
        e = TRUTH["errors"][n["error"]]
        when = n["date"] if n["kind"] == "сложность" else n.get("at", n["date"])[:10]
        if d(when if "-" in when else when) < since and e["status"] == "Закрыта" and e["closed"] and d(e["closed"]) < since:
            continue
        state = {"Закрыта": "отработано", "На контроле": "частично — осталась проверка без предупреждения",
                 "Открыта": "нет, в работе"}[e["status"]]
        notes.append(f"- {dm(when)}, {n['kind']} «{n['text'][:70]}» → разбор, задачи от простой к рабочей ({n['error']}) → {state}")
    for date in held:
        if since <= d(date) < monday:
            l = TRUTH["lessons"][date]
            if l["grade"] == "Освоено" and not item_info(re.match(r"^([TA]\d\d)", l["topic"])[1] if re.match(r"^([TA]\d\d)", l["topic"]) else cur)["closed"]:
                notes.append(f"- {dm(date)}, оценка «Освоено» → по планке осталось: итоговая проверка и проверка в другой день")
            if l["grade"] in ("Частично", "Не освоено"):
                t = re.match(r"^([TA]\d\d)", l["topic"])
                gi = item_info(t[1] if t else cur)
                notes.append(f"- {dm(date)}, оценка «{l['grade']}» → тема возвращена в работу, пробелы из ваших записей "
                             f"разобраны задачами от простой к рабочей → {'отработано' if gi['closed'] else 'частично'}")
            for p in l["plan"]:
                if p.startswith("Отработать с ИИ-преподавателем"):  # готовая кнопка — не отдельная запись (PROMPT, раздел 8)
                    continue
                notes.append(f"- {dm(date)}, план «{p[:70]}» → выполнено на занятиях с ИИ → отработано")
    if not notes:
        notes = ["- записей к проработке не было"]
    analysis = [f"- рекомендую начать занятие с: {cur} «{item_name(cur)}» — основание: журнал темы, освоено {done_c} из {len(concepts)}"]
    if mode == "Мелкий шаг":
        analysis.insert(0, "- подача материала сейчас мельче обычного — основание: доля задач с первой попытки и повтор ошибки в METRICS")
    # По дням
    days = []
    x = since + dt.timedelta(days=1)
    while x <= min(today, sunday):
        ss = [s for s in TRUTH["sessions"] if s["who"] == "ИИ" and d(s["date"]) == x]
        if ss:
            mins = sum(s["minutes"] for s in ss)
            hard = [e["summary"] for e in TRUTH["errors"].values() if e["opened"] == dmy(x) and e["cat"] != "MENT"]
            days.append(f"- {dm(x)} · {mins} мин · {cut(ss[-1]['what'], 45)} · {cut(hard[0], 40) if hard else '—'}")
        else:
            days.append(f"- {dm(x)} · не занимался")
        x += dt.timedelta(days=1)
    podacha = {"Обычный": "обычная", "Мелкий шаг": "мельче обычного, потому что ошибка повторилась или мало задач с первой попытки",
               "Крупный шаг": "крупнее обычного, потому что почти всё с первой попытки"}[mode]
    sched = "идёт по плану" if lag_n == 0 else (f"отстаёт на {lag_n} дн." if lag_n > 0 else f"опережает на {-lag_n} дн.")
    tmpl = (ROOT / "mentor" / "briefs" / "_TEMPLATE.md").read_text(encoding="utf-8")
    how = tmpl[tmpl.index("**Как читать.**"):].strip()
    head = [f"# К занятию {monday.isoformat()}", "",
            f"> Сводка ИИ-преподавателя за {dm(since)}–{dm(sunday)} (с прошлого занятия по воскресенье). Как читать — в конце.", "",
            f"**Коротко:** {short}", "", f"**Что нужно от вас на занятии:** {need}", ""]
    if red:
        head += ["**🔴 Знания:**", *red]
    else:
        head += ["**🔴 Знания:** проблем нет — действий не требуется"]
    head += [f"**🟡 График:** {graf_t} — только факт, действий от вас не требует", "", "**Неделя в цифрах**", *week,
             f"- график: {sched}; готов к junior по прогнозу — {junior[1] if junior else '—'}",
             f"- подача материала: {podacha}", "", *hw_lines, "", "**Что разбирали**", *what, "", *verdict, "",
             f"**Следующая тема:** {cur} «{item_name(cur)}» — {nxt_status}", "", "**По вашим записям**", *notes, "",
             "**Анализ ИИ** — для вашего решения, не указание; у каждого вывода основание", *analysis, ""]
    if sum(1 for ln in head if ln.strip()) > 30 and len(what) > 1:
        # validate_brief.py: до «По дням» не больше 30 строк — «Что разбирали» сжимается в одну строку
        what_line = "- " + "; ".join(x[2:] for x in what)
        i = head.index(what[0])
        head[i:i + len(what)] = [what_line]
    tail = ["**По дням**", *days, "",
            f"**Подробно по теме:** {REPO_URL}/ai/topics/{cur}.md — все задания, попытки и ошибки текущей темы", "", how, ""]
    text = "\n".join(head + tail)
    path = ROOT / "mentor" / "briefs" / f"{monday.isoformat()}.md"
    path.write_text(text, encoding="utf-8")
    v = run("validate_brief.py", str(path), "--metrics", str(ROOT / "ai" / "METRICS.md"))
    before_days = len([ln for ln in head if ln.strip()])
    return {"path": str(path.relative_to(ROOT)), "valid": v.returncode == 0, "validate": v.stdout + v.stderr,
            "lines_before_days": before_days, "week_lines": week, "signals": [c for c, _, _ in sigs],
            "oracle": oracle(metrics, today), "mode": mode, "text": text, "long_days": [x for x in days if len(x) > 120]}


def main() -> int:
    global ROOT
    ap = argparse.ArgumentParser()
    ap.add_argument("--root", required=True)
    ap.add_argument("cmd", choices=["day", "brief", "parse-lesson", "truth"])
    a = ap.parse_args()
    ROOT = Path(a.root)
    load_truth()
    plan = json.loads(sys.stdin.read() or "{}")
    if a.cmd == "day":
        out = cmd_day(plan)
    elif a.cmd == "brief":
        out = cmd_brief(plan)
    elif a.cmd == "parse-lesson":
        out = parse_lesson((ROOT / "mentor" / "lessons" / f"{plan['date']}.md").read_text(encoding="utf-8"))
    else:
        out = TRUTH
    print(json.dumps(out, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main())
