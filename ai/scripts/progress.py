"""Пересчёт прогноза и итогов в PROGRESS.md по фактическим датам.

Запуск из корня репозитория:  python ai/scripts/progress.py
ИИ-преподаватель заполняет только «Факт: начало», «Факт: конец» и «Статус»; остальное считает скрипт.
Отставание = факт конца последнего закрытого пункта − его план конца (минус — опережение).
Прогноз конца каждого незакрытого пункта = план конца + отставание.
"""
from __future__ import annotations

import datetime as dt
import re
from pathlib import Path

PATH = Path(__file__).resolve().parents[2] / "PROGRESS.md"
ROW = re.compile(r"^\| ([TAREPWKM]\d\d) \|")


def d(s: str) -> dt.date | None:
    s = s.strip()
    return dt.datetime.strptime(s, "%d.%m.%Y").date() if s else None


def f(x: dt.date) -> str:
    return x.strftime("%d.%m.%Y")


def main() -> None:
    lines = PATH.read_text(encoding="utf-8").splitlines()
    rows = []
    for i, ln in enumerate(lines):
        if ROW.match(ln):
            c = [x.strip() for x in ln.strip().strip("|").split("|")]
            rows.append((i, c))  # ID, Название, Дней, План нач, План кон, Прогноз, Факт нач, Факт кон, Статус
    closed = [(i, c) for i, c in rows if c[8] == "✅" and c[7]]
    lag = (d(closed[-1][1][7]) - d(closed[-1][1][4])).days if closed else 0
    for i, c in rows:
        c[5] = c[7] if c[8] == "✅" and c[7] else f(d(c[4]) + dt.timedelta(days=lag))
        lines[i] = "|" + "|".join(f" {x} " if x else " " for x in c) + "|"
    by_id = {c[0]: c for _, c in rows}
    total = len(rows)
    summary = {
        "Закрыто пунктов": f"{len(closed)} из {total}",
        "Отставание от плана": f"{lag} дн. (минус — опережение)",
        "Готовность к junior: план / прогноз": f"{by_id['E08'][4]} / {by_id['E08'][5]}",
        "Финиш: план / прогноз": f"{rows[-1][1][4]} / {rows[-1][1][5]}",
    }
    for i, ln in enumerate(lines):
        for k, v in summary.items():
            if ln.startswith(f"| {k} |"):
                lines[i] = f"| {k} | {v} |"
    PATH.write_text("\n".join(lines) + "\n", encoding="utf-8")
    print(f"закрыто {len(closed)}/{total}, отставание {lag} дн., финиш {summary['Финиш: план / прогноз']}")


if __name__ == "__main__":
    main()
