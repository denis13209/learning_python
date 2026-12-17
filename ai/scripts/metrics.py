"""Аналитика для ИИ-преподавателя и наставника: точные цифры по файлам репозитория.

Запуск из корня репозитория:  python ai/scripts/metrics.py [--today ДД.ММ.ГГГГ]
Пишет ai/METRICS.md и таблицу «Метрики по неделям» в PROGRESS.md. После каждого push запускается сам
(.github/workflows/metrics.yml), поэтому ИИ-преподаватель цифры не пересчитывает, а берёт отсюда.

Что считает:
- план на ближайшие дни: отложенные проверки, повторение по графику, ошибки на контроле, тренировки слабых мест;
- режим подачи по последним 15 заданиям (ASSESSMENT.md, раздел 9) и удержание за 14 дней (раздел 10);
- ошибки: по категориям, повторы, регрессии, что повторяется чаще всего;
- неделю в цифрах для сводки наставнику — с динамикой к прошлой неделе;
- согласованность записей: если файлы расходятся друг с другом, это видно сразу.

Только стандартная библиотека. Ничего не выдумывает: нет данных — пишет «нет данных».
"""
from __future__ import annotations

import argparse
import datetime as dt
import json
import re
from dataclasses import dataclass, field
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
MSK = dt.timezone(dt.timedelta(hours=3))
DATE = re.compile(r"(\d{2})\.(\d{2})\.(\d{4})")
ISO = re.compile(r"(\d{4})-(\d{2})-(\d{2})")
WEEKDAYS = ["пн", "вт", "ср", "чт", "пт", "сб", "вс"]
CATEGORIES = {
    "ATT": "внимательность к требованиям", "SYN": "синтаксис", "TYPE": "типы", "LOG": "логика",
    "CONC": "понимание", "IDIOM": "стиль Python", "ERR": "обработка ошибок", "TEST": "тесты",
    "TOOL": "инструменты", "PROC": "процесс сдачи", "MENT": "замечание наставника",
}
FLAGS = {"REG", "EXPL"}  # отметки в заголовке ошибки, не категории
MIN_TASKS_FOR_TREND = 10  # меньше — стрелка не рисуется: на малой выборке тренд — шум
MIN_REVIEWS_FOR_TREND = 5
CLUSTER = 3  # столько ошибок одной категории за неделю — сигнал для «🔴 Знания»
SPACED = (3, 7, 21, 60)


# ---------------------------------------------------------------- разбор

def date(s: str | None) -> dt.date | None:
    """Первая дата в строке: ДД.ММ.ГГГГ или ГГГГ-ММ-ДД."""
    if not s:
        return None
    m = DATE.search(s)
    if m:
        return dt.date(int(m[3]), int(m[2]), int(m[1]))
    m = ISO.search(s)
    if m:
        return dt.date(int(m[1]), int(m[2]), int(m[3]))
    return None


def fmt(d: dt.date | None) -> str:
    return d.strftime("%d.%m.%Y") if d else "—"


def section(text: str, title: str) -> str:
    """Текст раздела «## title» до следующего заголовка того же или верхнего уровня."""
    m = re.search(rf"^##+ {re.escape(title)}\s*$", text, re.M)
    if not m:
        return ""
    rest = text[m.end():]
    n = re.search(r"^##? ", rest, re.M)
    return rest[: n.start()] if n else rest


def table(text: str) -> list[dict[str, str]]:
    """Первая markdown-таблица в тексте: список строк-словарей по заголовкам."""
    rows: list[list[str]] = []
    for ln in text.splitlines():
        s = ln.strip()
        if s.startswith("|") and s.endswith("|"):
            # «\|» — вертикальная черта внутри ячейки (например, «X | None» в названии понятия T23)
            rows.append([c.strip().replace("\\|", "|") for c in re.split(r"(?<!\\)\|", s[1:-1])])
        elif rows:
            break
    if len(rows) < 2:
        return []
    head = rows[0]
    out = []
    for r in rows[2:]:
        if not any(r):
            continue
        extra = len(r) - len(head)
        free = next((i for i, h in enumerate(head) if h in FREE_TEXT), None)
        if extra > 0 and free is not None:  # неэкранированная «|» в тексте: лишние ячейки — часть текстовой колонки
            r = r[:free] + [" | ".join(r[free:free + extra + 1])] + r[free + extra + 1:]
        out.append(dict(zip(head, r)))
    return out


# Колонки со свободным текстом: «|» в них могла попасть из названия понятия или записи наставника.
FREE_TEXT = {"Понятие", "Что пройдено", "Наблюдение", "Причина", "Слабое место"}


@dataclass
class Task:
    id: str
    item: str
    day: dt.date | None
    level: str
    kind: str
    mark: str
    errors: str
    order: int

    @property
    def first_try(self) -> bool:
        return self.mark.startswith("✅")

    @property
    def review_of(self) -> str | None:
        m = re.search(r"повторение\s+([TA]\d\d)", self.kind)
        return m[1] if m else None


@dataclass
class Session:
    item: str
    day: dt.date
    minutes: int
    who: str


@dataclass
class Error:
    id: str
    category: str
    reg: bool
    status: str  # Открыта / На контроле / Закрыта
    item: str
    opened: dt.date | None
    closed: dt.date | None = None
    repeats: int = 0
    source: str = ""
    summary: str = ""
    expl: bool = False  # код принят, а объяснить, почему он работает, не смог — «иллюзия понимания»


@dataclass
class Weak:
    name: str
    errors: str
    since: dt.date | None
    last: dt.date | None
    clean: int
    status: str


@dataclass
class Repo:
    today: dt.date
    tasks: list[Task] = field(default_factory=list)
    sessions: list[Session] = field(default_factory=list)
    concepts: dict[str, list[tuple[str, str]]] = field(default_factory=dict)
    errors: list[Error] = field(default_factory=list)
    spaced: list[dict[str, str]] = field(default_factory=list)
    observations: list[dict[str, str]] = field(default_factory=list)  # STUDENT.md, «Наблюдения»
    delayed: list[dict[str, str]] = field(default_factory=list)
    weak: list[Weak] = field(default_factory=list)
    state: dict[str, str] = field(default_factory=dict)
    progress: dict[str, str] = field(default_factory=dict)
    progress_rows: list[dict[str, str]] = field(default_factory=list)
    lessons: list[dict[str, str]] = field(default_factory=list)
    hw_attempts: dict[str, list[int]] = field(default_factory=dict)
    warnings: list[str] = field(default_factory=list)


def read(p: Path) -> str:
    return p.read_text(encoding="utf-8") if p.exists() else ""


def load(root: Path, today: dt.date) -> Repo:
    r = Repo(today=today)
    order = 0
    for p in sorted((root / "ai" / "topics").glob("[A-Z][0-9][0-9].md")):
        item = p.stem
        text = read(p)
        for row in table(section(text, "Задания")):
            tid = row.get("ID", "")
            if not tid:
                continue
            order += 1
            r.tasks.append(Task(tid, item, date(row.get("Дата")), row.get("Уровень", ""), row.get("Тип", ""),
                                row.get("Отметка", ""), row.get("Ошибки", ""), order))
        for row in table(section(text, "Занятия")):
            d = date(row.get("Дата"))
            if d:
                mins = re.sub(r"\D", "", row.get("Минут", "")) or "0"
                r.sessions.append(Session(item, d, int(mins), row.get("С кем", "")))
        r.concepts[item] = [(row.get("Понятие", ""), row.get("Статус", "")) for row in table(section(text, "Понятия"))]

    for block in re.split(r"^### ", read(root / "ai" / "errors" / "OPEN.md"), flags=re.M)[1:]:
        head, _, body = block.partition("\n")
        parts = [x.strip() for x in head.split("·")]
        if not parts or not re.fullmatch(r"E\d+", parts[0]):
            continue
        fields = dict(re.findall(r"^- \*\*(.+?):\*\*\s*(.*)$", body, re.M))
        rep = re.sub(r"\D", "", fields.get("Повторов", "")) or "0"
        r.errors.append(Error(parts[0], next((x for x in parts[1:-1] if x not in FLAGS), "?"), "REG" in parts,
                              parts[-1], fields.get("Пункт / задание", "").split("/")[0].strip(),
                              date(fields.get("Дата")), repeats=int(rep), source=fields.get("Тема-источник", ""),
                              summary=fields.get("Суть", ""), expl="EXPL" in parts))
    for row in table(read(root / "ai" / "errors" / "CLOSED.md")):
        eid = row.get("ID", "")
        if not re.fullmatch(r"E\d+", eid):
            continue
        cat = row.get("Категория", "")
        rep = re.sub(r"\D", "", row.get("Повторов", "")) or "0"
        name = cat
        for f in FLAGS:
            name = name.replace(f, "")
        r.errors.append(Error(eid, name.replace("·", "").strip() or "?", "REG" in cat, "Закрыта",
                              row.get("Пункт", ""), date(row.get("Открыта")), date(row.get("Закрыта")),
                              int(rep), summary=row.get("Суть", ""), expl="EXPL" in cat))

    state = read(root / "ai" / "STATE.md")
    for sec in ("Сейчас", "Наставник"):
        for row in table(section(state, sec)):
            r.state[row.get("Параметр", "")] = row.get("Значение", "")
    r.spaced = table(section(state, "Повторение по графику"))
    r.delayed = table(section(state, "Отложенные проверки"))

    student = read(root / "ai" / "STUDENT.md")
    r.observations = [row for row in table(section(student, "Наблюдения")) if any(v.strip() for v in row.values())]
    for row in table(section(student, "Слабые места (подтверждённые)")):
        name = row.get("Слабое место", "")
        if name:
            clean = re.sub(r"\D", "", row.get("Чистых подряд", "").split("/")[0]) or "0"
            r.weak.append(Weak(name, row.get("Ошибки", ""), date(row.get("С")), date(row.get("Последняя тренировка")),
                               int(clean), row.get("Статус", "")))

    prog = read(root / "PROGRESS.md")
    for row in table(section(prog, "Итог")):
        r.progress[row.get("Параметр", "")] = row.get("Значение", "")
    r.progress_rows = [row for row in table(section(prog, "Пункты")) if re.fullmatch(r"[A-Z]\d\d", row.get("ID", ""))]

    r.lessons = table(section(read(root / "mentor" / "attendance.md"), "По датам"))
    for p in sorted((root / "homework").glob("*/result.json")):
        try:
            data = json.loads(p.read_text(encoding="utf-8"))
            r.hw_attempts[p.parent.name] = [int(t.get("attempts", 1)) for t in data.get("tasks", [])]
        except (ValueError, TypeError, AttributeError):
            r.warnings.append(f"{p.relative_to(root)}: не читается как JSON")
    return r


# ---------------------------------------------------------------- расчёты

def cat_order(c: str) -> tuple[int, str]:
    """Постоянный порядок категорий — как в ai/errors/README.md."""
    keys = list(CATEGORIES)
    return (keys.index(c) if c in keys else len(keys), c)


def pct(a: int, b: int) -> str:
    return f"{round(100 * a / b)} %" if b else "нет данных"


def week_start(d: dt.date) -> dt.date:
    return d - dt.timedelta(days=d.weekday())


def brief_week(today: dt.date) -> dt.date:
    """Понедельник недели, цифры которой идут в ближайшую сводку наставнику.

    Сводка — к занятию в понедельник, её период — по воскресенье. Со вторника по воскресенье это текущая неделя
    (сводка к следующему понедельнику), а в понедельник — прошедшая: это неделя сегодняшней сводки. Иначе пересчёт
    в 00:01 понедельника обнулял бы цифры сводки, которую наставник получает в тот же день.
    """
    start = week_start(today)
    return start - dt.timedelta(days=7) if today.weekday() == 0 else start


def dated_tasks(r: Repo) -> list[Task]:
    return sorted((t for t in r.tasks if t.day and t.day <= r.today), key=lambda t: (t.day, t.order))


def mode(r: Repo) -> tuple[str, str]:
    last = dated_tasks(r)[-15:]
    open_errs = [e for e in r.errors if e.status == "Открыта"]
    repeated = [e for e in r.errors if e.status != "Закрыта" and e.repeats > 0]
    if not last:
        return "Обычный", "заданий с датами ещё нет"
    share = sum(t.first_try for t in last) / len(last)
    why = f"с первой попытки {round(share * 100)} % из последних {len(last)}"
    if share < 0.6 or repeated:
        extra = f"; повторилась ошибка {', '.join(e.id for e in repeated)}" if repeated else ""
        return "Мелкий шаг", why + extra
    if share >= 0.85 and not open_errs:
        return "Крупный шаг", why + ", открытых ошибок нет"
    if share >= 0.85:
        return "Обычный", why + f", но открыты ошибки {', '.join(e.id for e in open_errs)}"
    return "Обычный", why


def retention(r: Repo, start: dt.date, end: dt.date) -> tuple[int, int]:
    rev = [t for t in r.tasks if t.review_of and t.day and start <= t.day <= end]
    return sum(t.first_try for t in rev), len(rev)


@dataclass
class Week:
    start: dt.date
    minutes: int = 0
    days: int = 0
    tasks: int = 0
    first: int = 0
    rev_ok: int = 0
    rev: int = 0
    new_err: int = 0
    closed_err: int = 0
    reg: int = 0
    mentor: str = "—"
    closed_items: int = 0


def week(r: Repo, start: dt.date) -> Week:
    end = start + dt.timedelta(days=6)
    w = Week(start)
    ai = [s for s in r.sessions if start <= s.day <= end and s.who.strip().lower().startswith("ии")]
    w.minutes = sum(s.minutes for s in ai)
    w.days = len({s.day for s in ai})
    tt = [t for t in r.tasks if t.day and start <= t.day <= end]
    w.tasks, w.first = len(tt), sum(t.first_try for t in tt)
    w.rev_ok, w.rev = retention(r, start, end)
    w.new_err = sum(1 for e in r.errors if e.opened and start <= e.opened <= end)
    w.closed_err = sum(1 for e in r.errors if e.closed and start <= e.closed <= end)
    w.reg = sum(1 for e in r.errors if e.reg and e.opened and start <= e.opened <= end)
    for row in r.lessons:
        d = date(row.get("Дата"))
        if d and start <= d <= end:
            w.mentor = row.get("Итог", "—") or "—"
    w.closed_items = sum(1 for row in r.progress_rows
                         if row.get("Статус") == "✅" and (d := date(row.get("Факт: конец"))) and start <= d <= end)
    return w


def hours(m: int) -> str:
    return f"{m // 60} ч {m % 60:02d} мин"


def trend(now: int, now_n: int, prev: int, prev_n: int, need: int = MIN_TASKS_FOR_TREND) -> str:
    if not now_n:
        return ""
    if now_n < need or prev_n < need:
        return ""  # мало данных: стрелку не рисуем и оговорку не пишем — наставнику она ничего не даёт
    a, b = now / now_n, prev / prev_n
    if abs(a - b) < 0.05:
        return " (как неделю назад)"
    return f" ({'↑' if a > b else '↓'} неделю назад было {round(b * 100)} %)"


def due_list(r: Repo, horizon: int = 7) -> list[tuple[dt.date, str]]:
    """Что назначено на ближайшие дни (и что просрочено)."""
    out: list[tuple[dt.date, str]] = []
    end = r.today + dt.timedelta(days=horizon)
    for row in r.delayed:
        d = date(row.get("Проверка в занятие от")) or date(row.get("Экзамен сдан"))
        if d:
            out.append((d, f"отложенная проверка {row.get('Пункт', '')} — три задания У3–У5, без предупреждения"))
    for row in r.spaced:
        d = date(row.get("Следующая проверка"))
        if d and d <= end:
            out.append((d, f"повторение {row.get('Пункт', '')} по графику (шаг {row.get('Шаг графика', '?')})"))
    for e in r.errors:
        if e.status == "На контроле":
            out.append((r.today, f"ошибка {e.id} на контроле — задание на неё в разминке, без предупреждения"))
    for w in r.weak:
        if "преодол" in w.status.lower():
            continue
        d = (w.last + dt.timedelta(days=7)) if w.last else r.today
        if d <= end:
            out.append((d, f"слабое место «{w.name}» — одно задание в новом контексте ({w.clean}/3 чистых подряд)"))
    return sorted(out)


def signals(r: Repo) -> list[tuple[str, str, list[str]]]:
    """Сигналы для «🔴 Знания»: код, текст простыми словами, ID ошибок-оснований."""
    out: list[tuple[str, str, list[str]]] = []
    live = [e for e in r.errors if e.status != "Закрыта"]
    reg = [e for e in live if e.reg]
    if reg:
        out.append(("REG", "вернулись ошибки из уже пройденных тем (" + ", ".join(sorted({e.source or e.item for e in reg})) + ")",
                    [e.id for e in reg]))
    ment = [e for e in live if e.category == "MENT"]
    if ment:
        out.append(("MENT", "не отработаны ваши замечания с занятия", [e.id for e in ment]))
    rep = [e for e in live if e.repeats > 0]
    if rep:
        out.append(("REPEAT", "одна и та же ошибка повторилась", [e.id for e in rep]))
    expl = [e for e in live if e.expl]
    if expl:
        out.append(("EXPL", "код верный, а объяснить, почему он работает, не может — риск на собеседовании", [e.id for e in expl]))
    start = brief_week(r.today)
    end = min(start + dt.timedelta(days=6), r.today)
    week_errs = [e for e in r.errors if e.opened and start <= e.opened <= end]
    for cat in sorted({e.category for e in week_errs}):
        es = [e for e in week_errs if e.category == cat]
        if len(es) >= CLUSTER and cat != "MENT":
            out.append((f"CLUSTER-{cat}", f"{len(es)} ошибки за неделю одного вида: {CATEGORIES.get(cat, cat)}", [e.id for e in es]))
    return out


MAX_OBSERVATIONS = 15  # ai/STUDENT.md, «Наблюдения»: не больше 15 действующих строк
EVIDENCE = re.compile(r"E\d{3}|[TAREPWKM]\d\d-\d\d|\d{4}-\d\d-\d\d|\d\d\.\d\d\.\d{4}")


def consistency(r: Repo) -> list[str]:
    msgs = list(r.warnings)
    if len(r.observations) > MAX_OBSERVATIONS:
        msgs.append(f"STUDENT.md, «Наблюдения»: {len(r.observations)} строк, можно не больше {MAX_OBSERVATIONS} — "
                    "сведите похожие в одну (номера заданий и ошибок сохраните), устаревшие удалите")
    bare = [row.get("Наблюдение", "")[:40] for row in r.observations if not EVIDENCE.search(row.get("Доказательство", ""))]
    if bare:
        msgs.append("STUDENT.md, «Наблюдения»: нет доказательства (номер задания, ошибки или дата занятия) — "
                    + "; ".join(f"«{b}»" for b in bare))
    ids = [e.id for e in r.errors]
    dup = sorted({i for i in ids if ids.count(i) > 1})
    if dup:
        msgs.append(f"ошибка записана дважды (OPEN и CLOSED или дубль номера): {', '.join(dup)}")
    nums = sorted(int(i[1:]) for i in set(ids))
    gaps = [f"E{n:03d}" for n in range(1, nums[-1]) if n not in nums] if nums else []
    if gaps:
        msgs.append(f"номера ошибок пропущены: {', '.join(gaps[:10])}{' …' if len(gaps) > 10 else ''}")
    for t in r.tasks:
        for eid in re.findall(r"E\d+", t.errors):
            if eid not in ids:
                msgs.append(f"задание {t.id} ссылается на ошибку {eid}, которой нет ни в OPEN, ни в CLOSED")
    no_date = [t.id for t in r.tasks if not t.day]
    if no_date:
        msgs.append(f"у заданий нет даты ({len(no_date)}): {', '.join(no_date[:8])}{' …' if len(no_date) > 8 else ''} "
                    "— без даты они не попадают в режим подачи и недельные цифры")
    seen: set[str] = set()
    for t in r.tasks:
        if t.id in seen:
            msgs.append(f"ID задания {t.id} повторяется")
        seen.add(t.id)
    n_open = sum(e.status == "Открыта" for e in r.errors)
    n_ctrl = sum(e.status == "На контроле" for e in r.errors)
    state_err = r.state.get("_errors", "")
    if state_err:
        m = re.search(r"Открыто:\s*(\d+)\s*·\s*на контроле:\s*(\d+)", state_err)
        if m and (int(m[1]), int(m[2])) != (n_open, n_ctrl):
            msgs.append(f"STATE.md: «Открыто: {m[1]} · на контроле: {m[2]}», а в OPEN.md {n_open} и {n_ctrl}")
    for row in r.spaced:
        closed, nxt, step = date(row.get("Закрыт")), date(row.get("Следующая проверка")), row.get("Шаг графика", "")
        k = re.sub(r"\D", "", step)
        if closed and nxt and k and "заново" not in row.get("Следующая проверка", "") and int(k) in SPACED:
            if nxt != closed + dt.timedelta(days=int(k)) and nxt < closed + dt.timedelta(days=int(k)):
                msgs.append(f"повторение {row.get('Пункт')}: следующая проверка {fmt(nxt)} раньше, чем закрыт + {k} дн.")
    status = {row["ID"]: row.get("Статус", "") for row in r.progress_rows}
    for item, concepts in r.concepts.items():
        if item in status and status[item] == "✅" and any("✅" not in s for _, s in concepts if s):
            msgs.append(f"{item} закрыт в PROGRESS.md, но в журнале есть неосвоенные понятия")
    return msgs


# ---------------------------------------------------------------- отчёт

def render(r: Repo) -> str:
    today = r.today
    this = brief_week(today)
    prev = this - dt.timedelta(days=7)
    w, pw = week(r, this), week(r, prev)
    upto = min(this + dt.timedelta(days=6), today)
    md, why = mode(r)
    ok14, n14 = retention(r, today - dt.timedelta(days=13), today)
    open_errs = [e for e in r.errors if e.status == "Открыта"]
    ctrl = [e for e in r.errors if e.status == "На контроле"]
    out = [
        "# METRICS — цифры для ИИ-преподавателя и сводки",
        "",
        f"> Считает `python ai/scripts/metrics.py` по файлам репозитория; после каждого push — автоматически. "
        f"Рассчитано на **{fmt(today)} ({WEEKDAYS[today.weekday()]})**. Вручную не редактировать: "
        "цифры берутся отсюда, а не пересчитываются в уме.",
        "",
        "## Ближайшие 7 дней",
        "",
    ]
    due = due_list(r)
    if due:
        out += ["| Когда | Что |", "|---|---|"]
        for d, what in due:
            when = f"**просрочено с {fmt(d)}**" if d < today else ("сегодня" if d == today else fmt(d))
            out.append(f"| {when} | {what} |")
    else:
        out.append("Ничего не назначено.")
    out += [
        "",
        "## Режим подачи и удержание",
        "",
        "| Показатель | Значение | Правило |",
        "|---|---|---|",
        f"| Режим подачи по расчёту | **{md}** — {why} | ASSESSMENT.md, раздел 9; понятие 🟡 три занятия подряд — тоже «Мелкий шаг», это ИИ видит по журналу |",
        f"| В STATE.md записан | {r.state.get('Режим подачи', '—')} | должен совпадать с расчётом |",
        f"| Удержание за 14 дней | {pct(ok14, n14)} ({ok14} из {n14} повторений с первой попытки) | меньше 85 % — занятие смешанной практики (раздел 10) |",
        f"| Отставание от плана | {r.progress.get('Отставание от плана', '—')} | считает progress.py |",
        f"| Темп | {r.progress.get('Темп', '—')} | прогноз junior — по нему |",
        f"| Junior: план / прогноз | {r.progress.get('Готовность к junior: план / прогноз', '—')} | |",
        "",
        "## Ошибки",
        "",
        f"Открыто: **{len(open_errs)}** · на контроле: **{len(ctrl)}** · всего за всё время: {len(r.errors)} · "
        f"регрессий: {sum(e.reg for e in r.errors)}",
        "",
    ]
    if r.errors:
        out += ["| Категория | Всего | За 4 недели | Открыто |", "|---|---|---|---|"]
        since = today - dt.timedelta(days=27)
        cats = sorted({e.category for e in r.errors}, key=lambda c: (-sum(e.category == c for e in r.errors), cat_order(c)))
        for c in cats:
            es = [e for e in r.errors if e.category == c]
            recent = sum(1 for e in es if e.opened and e.opened >= since)
            out.append(f"| {c} — {CATEGORIES.get(c, '?')} | {len(es)} | {recent} | {sum(e.status != 'Закрыта' for e in es)} |")
        rep = [e for e in r.errors if e.repeats > 0]
        if rep:
            out += ["", "**Повторялись:** " + "; ".join(f"{e.id} ({e.category}, повторов {e.repeats}): {e.summary}" for e in rep)]
    else:
        out.append("Ошибок пока нет.")
    out += ["", "## Слабые места", ""]
    active = [x for x in r.weak if "преодол" not in x.status.lower()]
    if r.weak:
        out += ["| Слабое место | Ошибки | Последняя тренировка | Чистых подряд | Следующая тренировка |", "|---|---|---|---|---|"]
        for x in r.weak:
            nxt = "снято" if x not in active else fmt((x.last + dt.timedelta(days=7)) if x.last else today)
            out.append(f"| {x.name} | {x.errors} | {fmt(x.last)} | {x.clean}/3 | {nxt} |")
    else:
        out.append("Нет.")
    out += [
        "",
        "## Неделя в цифрах — для сводки наставнику",
        "",
        f"Неделя {fmt(this)}–{fmt(this + dt.timedelta(days=6))} (по {fmt(upto)}) — для сводки к {fmt(this + dt.timedelta(days=7))}; "
        "в скобках — динамика к прошлой неделе, если данных для сравнения достаточно.",
        "",
        f"- занимался {hours(w.minutes)} при плане 7–10,5 ч, дней с занятиями: {w.days} из 7"
        + (f" (неделю назад {hours(pw.minutes)}, {pw.days} из 7)" if pw.minutes or pw.days else ""),
        (f"- задач решено: {w.tasks}, с первой попытки — {w.first} ({pct(w.first, w.tasks)}){trend(w.first, w.tasks, pw.first, pw.tasks)}"
         if w.tasks else "- задач решено: 0"),  # пустая неделя — без «(нет данных)»
    ]
    if w.rev:  # не было повторения — строки нет: «0 задач, нет данных» наставнику ничего не говорит
        out.append(f"- повторение старых тем — задач: {w.rev}, без ошибок — {pct(w.rev_ok, w.rev)}"
                   f"{trend(w.rev_ok, w.rev, pw.rev_ok, pw.rev, MIN_REVIEWS_FOR_TREND)}")
    out += [
        f"- ошибок: новых {w.new_err}, разобрано и закрыто {w.closed_err}; ошибок в старых темах: {w.reg}",
    ]
    since = today - dt.timedelta(days=27)
    # Замечание наставника — источник ошибки, а не её вид: в «чаще всего ошибается» не считается.
    recent = [e for e in r.errors if e.opened and e.opened >= since and e.category != "MENT"]
    counts = {c: sum(e.category == c for e in recent) for c in {e.category for e in recent}}
    n = max(counts.values(), default=0)
    if n >= 2:  # одна ошибка — ещё не «чаще всего»
        # при равенстве — все лидеры в постоянном порядке: иначе строка менялась бы от запуска к запуску
        top = sorted((c for c, k in counts.items() if k == n), key=cat_order)
        names = " и ".join(CATEGORIES.get(c, c) for c in top)
        out.append(f"- чаще всего ошибается за 4 недели: {names} — {'по ' if len(top) > 1 else ''}{n} из {len(recent)}")
    sig = signals(r)
    out += ["", "## Сигналы для «🔴 Знания»", "",
            "> Каждый сигнал обязан попасть в сводку: паттерн словами, номера ошибок как основание и действие для "
            "наставника. Сводку проверяет `ai/scripts/validate_brief.py`.", ""]
    out += [f"- {code} — {text} — основание: {', '.join(ids)}" for code, text, ids in sig] or ["Сигналов нет."]
    out += ["", "**Черновик двух строк сводки** — ИИ проверяет и дописывает паттерн словами и действие:", ""]
    out.append("- 🔴 Знания: " + ("; ".join(t for _, t, _ in sig) if sig
                                  else "по записям проблем нет — действий не требуется (застревание на понятии ИИ видит по журналу)"))
    lag = r.progress.get("Отставание от плана", "")
    m = re.search(r"-?\d+", lag)
    lag_n = int(m[0]) if m else 0
    sched = "по плану" if lag_n == 0 else (f"опережает на {-lag_n} дн." if lag_n < 0 else f"отстаёт на {lag_n} дн.")
    time_note = ""
    if w.minutes < 7 * 60 and upto == this + dt.timedelta(days=6):  # неделя закончилась (Вс или Пн)
        time_note = f"; занятий с ИИ {hours(w.minutes)} — меньше плановых 7 ч"
    out.append(f"- 🟡 График: {sched}{time_note}")
    issues = consistency(r)
    out += ["", "## Согласованность записей", ""]
    out += [f"- ⚠️ {x}" for x in issues] if issues else ["Расхождений нет."]
    return "\n".join(out) + "\n"


WEEK_HEAD = ("| Неделя | Часы с ИИ | Дней из 7 | С 1-й попытки | Удержание | Ошибок: новых / закрыто | Регрессий | "
             "Занятие с наставником | ДЗ: принято с попытки | Закрыто пунктов | Отставание, дн. | Режим |")


def weekly_rows(r: Repo) -> list[str]:
    days = [t.day for t in r.tasks if t.day] + [s.day for s in r.sessions]
    if not days:
        return []
    start = week_start(min(days))
    rows = []
    while start <= week_start(r.today):
        w = week(r, start)
        hw = [a for name, att in r.hw_attempts.items() if (d := date(name)) and start <= d <= start + dt.timedelta(days=6)
              for a in att]
        hw_s = (", ".join(str(a) for a in hw)) if hw else "—"
        lag = re.search(r"-?\d+", r.progress.get("Отставание от плана", "") or "")
        rows.append(f"| {fmt(start)} | {w.minutes / 60:.1f} | {w.days} | {pct(w.first, w.tasks)} | {pct(w.rev_ok, w.rev)} | "
                    f"{w.new_err} / {w.closed_err} | {w.reg} | {w.mentor} | {hw_s} | {w.closed_items} | "
                    f"{lag[0] if lag and start == week_start(r.today) else '—'} | "
                    f"{r.state.get('Режим подачи', '—').split('(')[0].strip() if start == week_start(r.today) else '—'} |")
        start += dt.timedelta(days=7)
    return rows


def write_weekly(root: Path, r: Repo) -> None:
    p = root / "PROGRESS.md"
    text = read(p)
    if WEEK_HEAD not in text:
        return
    lines = text.splitlines()
    i = lines.index(WEEK_HEAD)
    j = i + 2
    old: dict[str, str] = {}
    while j < len(lines) and lines[j].startswith("|"):
        cells = [c.strip() for c in lines[j].strip("|").split("|")]
        old[cells[0]] = lines[j]
        j += 1
    new = weekly_rows(r)
    # прошлые недели не переписываются: отставание и режим в них — на тот момент
    merged = [old.get(row.split("|")[1].strip(), row) if row.split("|")[1].strip() != fmt(week_start(r.today)) else row
              for row in new]
    lines[i + 2:j] = merged
    p.write_text("\n".join(lines) + "\n", encoding="utf-8")


def main(argv: list[str] | None = None) -> None:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--today", help="дата расчёта ДД.ММ.ГГГГ (по умолчанию — сегодня по МСК)")
    ap.add_argument("--root", default=str(ROOT), help="корень репозитория")
    a = ap.parse_args(argv)
    today = date(a.today) if a.today else dt.datetime.now(MSK).date()
    root = Path(a.root)
    r = load(root, today)
    state = read(root / "ai" / "STATE.md")
    m = re.search(r"^Открыто:.*$", section(state, "Ошибки"), re.M)
    if m:
        r.state["_errors"] = m[0]
    (root / "ai" / "METRICS.md").write_text(render(r), encoding="utf-8")
    write_weekly(root, r)
    md, _ = mode(r)
    print(f"METRICS на {fmt(today)}: режим {md}, заданий {len(r.tasks)}, ошибок {len(r.errors)}, "
          f"расхождений {len(consistency(r))}")


if __name__ == "__main__":
    main()
