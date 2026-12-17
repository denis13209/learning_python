"""Проверка сводки наставнику по ai/METRICS.md: python ai/scripts/validate_brief.py mentor/briefs/ГГГГ-ММ-ДД.md

Сводка готова, только если:
1. есть обязательные строки: «Коротко», «Что нужно от вас», «🔴 Знания», «🟡 График»;
2. «Неделя в цифрах» совпадает с METRICS.md строка в строку — ИИ не может приукрасить или ошибиться в цифрах;
3. каждый сигнал из METRICS.md («Сигналы для «🔴 Знания»») отражён: номера его ошибок есть в сводке,
   а «🔴 Знания» не говорит «проблем нет», когда сигналы есть;
4. каждый пункт «🔴 Знания» заканчивается действием для наставника или словами «действий не требуется»;
5. нет внутренних терминов;
6. если METRICS.md посчитан раньше, чем накануне занятия, в сводке есть пометка «Цифры на ДД.ММ.ГГГГ»;
7. до блока «По дням» не больше 30 строк (пустые строки не считаются) — сводку читают в Telegram (ТЗ 6.6).

Код выхода 0 — сводка готова; 1 — список того, что исправить. Запускает ИИ перед коммитом сводки,
а GitHub — после push (.github/workflows/metrics.yml).
"""
from __future__ import annotations

import argparse
import datetime as dt
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]

FORBIDDEN = [
    (r"\bУ[1-5]\b", "уровни «У1–У5»"), (r"(?i)удержани", "«удержание»"), (r"(?i)режим подачи", "«режим подачи»"),
    (r"\bMENT\b", "«MENT»"), (r"\bREG\b", "«REG»"), (r"\bEXPL\b", "«EXPL»"), (r"(?i)регресси", "«регрессия»"),
    (r"(?i)интервальн\w* повторени", "«интервальное повторение»"), (r"(?i)когнитивн", "«когнитивная нагрузка»"),
    (r"(?i)\bCLUSTER\b", "«CLUSTER»"), (r"\b(?:ATT|SYN|TYPE|LOG|CONC|IDIOM|ERR|TEST|TOOL|PROC)\b", "коды категорий ошибок"),
]
ACTIONS = re.compile(r"(?i)(спросит|провер|обрати\w* внимани|разобрат|разберит|дайте|дать |предлага|рекоменд|"
                     r"действий не требуется|ничего не нужно|на ваше усмотрение|покажит|попросит)")
REQUIRED = ["**Коротко:**", "**Что нужно от вас", "**🔴 Знания:**", "**🟡 График:**"]
NO_PROBLEMS = re.compile(r"(?i)проблем нет")
MAX_LINES = 30  # до «По дням»: ТЗ 6.6, ai/PROMPT.md раздел 8


def block(text: str, start: str, stop: re.Pattern[str]) -> str:
    i = text.find(start)
    if i < 0:
        return ""
    rest = text[i + len(start):]
    m = stop.search(rest)
    return rest[: m.start()] if m else rest


def metrics_parts(metrics: str) -> tuple[dt.date | None, list[str], list[tuple[str, list[str]]]]:
    m = re.search(r"Рассчитано на \*\*(\d{2})\.(\d{2})\.(\d{4})", metrics)
    calc = dt.date(int(m[3]), int(m[2]), int(m[1])) if m else None
    week = block(metrics, "## Неделя в цифрах — для сводки наставнику", re.compile(r"^## ", re.M))
    lines = [ln.strip() for ln in week.splitlines() if ln.strip().startswith("- ")]
    sig_text = block(metrics, "## Сигналы для «🔴 Знания»", re.compile(r"^\*\*Черновик|^## ", re.M))
    sigs = []
    for ln in sig_text.splitlines():
        if ln.startswith("- "):
            code = ln[2:].split(" — ", 1)[0]
            ids = re.findall(r"E\d+", ln.split("основание:", 1)[-1])
            sigs.append((code, ids))
    return calc, lines, sigs


def red_items(brief: str) -> list[str]:
    """Пункты «🔴 Знания»: подпункты списка под строкой или части строки через «;»."""
    i = brief.find("**🔴 Знания:**")
    if i < 0:
        return []
    first, _, tail = brief[i + len("**🔴 Знания:**"):].partition("\n")
    subs = []
    for ln in tail.split("\n"):
        if not ln.strip().startswith("- "):  # список кончается на пустой строке или следующем блоке
            break
        subs.append(ln.strip()[2:])
    if subs:
        return ([first.strip()] if first.strip() else []) + subs
    return [x.strip() for x in first.split(";") if x.strip()]


def check(brief: str, metrics: str, brief_date: dt.date | None) -> list[str]:
    problems: list[str] = []
    for req in REQUIRED:
        if req not in brief:
            problems.append(f"нет обязательной строки {req}")
    calc, week_lines, sigs = metrics_parts(metrics)

    no_activity = any("задач решено: 0" in ln for ln in week_lines) and any("занимался 0 ч 00 мин" in ln for ln in week_lines)
    if "**Неделя в цифрах**" in brief or not no_activity:
        for ln in week_lines:
            if ln not in brief:
                problems.append(f"«Неделя в цифрах» не совпадает с METRICS.md — нет строки: {ln}")

    red = " ".join(red_items(brief))
    if sigs and NO_PROBLEMS.search(red):
        problems.append("в «🔴 Знания» написано «проблем нет», а в METRICS.md есть сигналы: "
                        + ", ".join(code for code, _ in sigs))
    for code, ids in sigs:
        missing = [i for i in ids if not re.search(rf"\b{i}\b", brief)]
        if missing:
            problems.append(f"сигнал {code} не отражён: в сводке нет {', '.join(missing)} (номер — основание для наставника)")

    for item in red_items(brief):
        if not ACTIONS.search(item):
            problems.append(f"пункт «🔴 Знания» без действия для наставника: «{item[:80]}» — "
                            "допишите «спросить…», «проверить вживую…» или «действий не требуется»")

    for pattern, name in FORBIDDEN:
        m = re.search(pattern, brief)
        if m:
            problems.append(f"внутренний термин {name}: «…{brief[max(0, m.start() - 20): m.end() + 20].strip()}…»")

    if "**Неделя в цифрах**" in brief and calc and brief_date and calc < brief_date - dt.timedelta(days=1):
        mark = f"Цифры на {calc.strftime('%d.%m.%Y')}"
        if mark not in brief:
            problems.append(f"METRICS.md посчитан {calc.strftime('%d.%m.%Y')}, раньше чем накануне занятия — "
                            f"добавьте в сводку пометку «{mark}»")
    head = brief.split("**По дням**", 1)[0]
    n = sum(1 for ln in head.splitlines() if ln.strip())
    if n > MAX_LINES:
        problems.append(f"до «По дням» {n} строк, а можно не больше {MAX_LINES} — сократите: сводку читают в Telegram")
    return problems


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Проверка сводки наставнику по ai/METRICS.md")
    ap.add_argument("brief", nargs="+", help="файлы mentor/briefs/ГГГГ-ММ-ДД.md")
    ap.add_argument("--metrics", default=str(ROOT / "ai" / "METRICS.md"))
    a = ap.parse_args(argv)
    metrics = Path(a.metrics).read_text(encoding="utf-8")
    bad = 0
    for name in a.brief:
        p = Path(name)
        if p.name.startswith("_"):
            continue
        m = re.match(r"(\d{4})-(\d{2})-(\d{2})", p.name)
        d = dt.date(int(m[1]), int(m[2]), int(m[3])) if m else None
        problems = check(p.read_text(encoding="utf-8"), metrics, d)
        if problems:
            bad += 1
            print(f"{p}: сводка не готова")
            for x in problems:
                print(f"  - {x}")
        else:
            print(f"{p}: сводка готова")
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
