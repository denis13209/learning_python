"""Пересчёт прогноза и итогов в PROGRESS.md по фактическим датам.

Запуск из корня репозитория:  python ai/scripts/progress.py [--today ДД.ММ.ГГГГ]
ИИ-преподаватель заполняет только «Факт: начало», «Факт: конец» и «Статус»; остальное считает скрипт.

Отставание — большее из двух (минус — опережение):
- факт конца последнего закрытого пункта − его план конца;
- сегодня − план конца текущего пункта, если текущий пункт уже просрочен (застрял — отставание растёт каждый день,
  а не только в день закрытия).
Прогноз конца незакрытого пункта:
- пока закрыто меньше MIN_FOR_PACE пунктов — план конца + отставание;
- потом — по фактическому темпу: сколько календарных дней ушло на один день плана, от старта программы
  до последнего закрытого пункта. Так прогноз учитывает, что отставание растёт, а не только его сегодняшний размер.
Прогноз не бывает раньше, чем план + отставание.
"""
from __future__ import annotations

import argparse
import datetime as dt
import math
import re
from pathlib import Path

PATH = Path(__file__).resolve().parents[2] / "PROGRESS.md"
ROW = re.compile(r"^\| ([TAREPWKM]\d\d) \|")
MIN_FOR_PACE = 5  # закрытых пунктов, после которых прогноз — по темпу


def d(s: str) -> dt.date | None:
    s = s.strip()
    return dt.datetime.strptime(s, "%d.%m.%Y").date() if s else None


def f(x: dt.date) -> str:
    return x.strftime("%d.%m.%Y")


def compute(rows: list[list[str]], today: dt.date) -> tuple[int, float, dict[str, dt.date]]:
    """Отставание (дн.), темп (дней факта на день плана) и прогноз конца каждого незакрытого пункта."""
    closed = [c for c in rows if c[8] == "✅" and c[7]]
    lag = (d(closed[-1][7]) - d(closed[-1][4])).days if closed else 0
    cur = next((c for c in rows if c[8] != "✅"), None)
    if cur and d(cur[4]) and today > d(cur[4]):
        lag = max(lag, (today - d(cur[4])).days)
    pace = 1.0
    if len(closed) >= MIN_FOR_PACE:
        start_plan, start_fact = d(rows[0][3]), d(rows[0][6]) or d(rows[0][3])
        last = closed[-1]
        plan_days = (d(last[4]) - start_plan).days + 1
        fact_days = (d(last[7]) - start_fact).days + 1
        pace = fact_days / plan_days if plan_days > 0 else 1.0
    fc: dict[str, dt.date] = {}
    for c in rows:
        if c[8] == "✅" and c[7]:
            continue
        base = d(c[4]) + dt.timedelta(days=lag)
        if len(closed) >= MIN_FOR_PACE and pace > 1:
            last = closed[-1]
            by_pace = d(last[7]) + dt.timedelta(days=math.ceil((d(c[4]) - d(last[4])).days * pace))
            base = max(base, by_pace)
        fc[c[0]] = base
    return lag, pace, fc


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--today", help="ДД.ММ.ГГГГ; по умолчанию — сегодня по Москве")
    a = ap.parse_args()
    today = d(a.today) if a.today else (dt.datetime.now(dt.timezone.utc) + dt.timedelta(hours=3)).date()
    lines = PATH.read_text(encoding="utf-8").splitlines()
    rows = []
    for i, ln in enumerate(lines):
        if ROW.match(ln):
            c = [x.strip() for x in ln.strip().strip("|").split("|")]
            rows.append((i, c))  # ID, Название, Дней, План нач, План кон, Прогноз, Факт нач, Факт кон, Статус
    cells = [c for _, c in rows]
    lag, pace, fc = compute(cells, today)
    for i, c in rows:
        c[5] = c[7] if c[8] == "✅" and c[7] else f(fc[c[0]])
        lines[i] = "|" + "|".join(f" {x} " if x else " " for x in c) + "|"
    by_id = {c[0]: c for c in cells}
    closed = sum(1 for c in cells if c[8] == "✅" and c[7])
    summary = {
        "Закрыто пунктов": f"{closed} из {len(cells)}",
        "Отставание от плана": f"{lag} дн. (минус — опережение)",
        "Темп": (f"{pace:.1f} дн. на день плана (по {closed} закрытым пунктам)" if closed >= MIN_FOR_PACE
                 else f"считается после {MIN_FOR_PACE} закрытых пунктов"),
        "Готовность к junior: план / прогноз": f"{by_id['E08'][4]} / {by_id['E08'][5]}",
        "Финиш: план / прогноз": f"{cells[-1][4]} / {cells[-1][5]}",
    }
    seen = set()
    for i, ln in enumerate(lines):
        for k, v in summary.items():
            if ln.startswith(f"| {k} |"):
                lines[i] = f"| {k} | {v} |"
                seen.add(k)
    if "Темп" not in seen:  # строка появилась в v3.12 — вставить после «Отставание от плана»
        for i, ln in enumerate(lines):
            if ln.startswith("| Отставание от плана |"):
                lines.insert(i + 1, f"| Темп | {summary['Темп']} |")
                break
    PATH.write_text("\n".join(lines) + "\n", encoding="utf-8")
    print(f"закрыто {closed}/{len(cells)}, отставание {lag} дн., темп {pace:.2f}, финиш {summary['Финиш: план / прогноз']}")


if __name__ == "__main__":
    main()
