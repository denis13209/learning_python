"""Тесты progress.py: отставание при застревании и прогноз по темпу (исследование v3.12)."""
from __future__ import annotations

import datetime as dt
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import progress  # noqa: E402

D = dt.date


def plan(n: int, days: int = 3, start: D = D(2027, 2, 1)) -> list[list[str]]:
    """n пунктов по days дней подряд; последний — E08 (точка junior)."""
    rows = []
    for k in range(n):
        s = start + dt.timedelta(days=k * days)
        e = s + dt.timedelta(days=days - 1)
        rows.append([f"T{k + 1:02d}" if k < n - 1 else "E08", "", str(days), progress.f(s), progress.f(e), "", "", "", "⬜"])
    return rows


def close(rows: list[list[str]], k: int, start: D, end: D) -> None:
    rows[k][6], rows[k][7], rows[k][8] = progress.f(start), progress.f(end), "✅"


class Lag(unittest.TestCase):
    def test_on_plan(self) -> None:
        rows = plan(10)
        lag, pace, fc = progress.compute(rows, D(2027, 2, 2))
        self.assertEqual((lag, pace), (0, 1.0))
        self.assertEqual(fc["E08"], D(2027, 3, 2))

    def test_stuck_current_item_grows_lag_every_day(self) -> None:
        """Первый пункт по плану до 03.02, закрыт вовремя; второй (план до 06.02) не закрыт и 20.02 —
        отставание 14 дней, хотя ни один пункт не закрылся с опозданием."""
        rows = plan(10)
        close(rows, 0, D(2027, 2, 1), D(2027, 2, 3))
        self.assertEqual(progress.compute(rows, D(2027, 2, 6))[0], 0)
        self.assertEqual(progress.compute(rows, D(2027, 2, 20))[0], 14)
        self.assertEqual(progress.compute(rows, D(2027, 2, 21))[0], 15)

    def test_nothing_closed_and_stuck(self) -> None:
        rows = plan(10)
        self.assertEqual(progress.compute(rows, D(2027, 3, 1))[0], 26)  # план T01 — до 03.02

    def test_closed_lag_kept_when_current_on_time(self) -> None:
        rows = plan(10)
        close(rows, 0, D(2027, 2, 1), D(2027, 2, 13))  # +10 дней
        self.assertEqual(progress.compute(rows, D(2027, 2, 14))[0], 10)


class Forecast(unittest.TestCase):
    def test_before_min_closed_is_plan_plus_lag(self) -> None:
        rows = plan(10)
        for k in range(4):  # 4 пункта по 6 дней вместо 3
            close(rows, k, D(2027, 2, 1) + dt.timedelta(days=6 * k), D(2027, 2, 6) + dt.timedelta(days=6 * k))
        lag, pace, fc = progress.compute(rows, D(2027, 2, 25))
        self.assertEqual(lag, 12)
        self.assertEqual(pace, 1.0)
        self.assertEqual(fc["E08"], D(2027, 3, 2) + dt.timedelta(days=12))

    def test_pace_forecast_after_five_closed(self) -> None:
        """5 пунктов по 6 дней вместо 3 — темп 2,0: оставшиеся 15 дней плана займут 30."""
        rows = plan(10)
        for k in range(5):
            close(rows, k, D(2027, 2, 1) + dt.timedelta(days=6 * k), D(2027, 2, 6) + dt.timedelta(days=6 * k))
        lag, pace, fc = progress.compute(rows, D(2027, 3, 3))
        self.assertAlmostEqual(pace, 2.0)
        self.assertEqual(lag, 15)
        self.assertEqual(fc["E08"], D(2027, 3, 2) + dt.timedelta(days=30))  # 02.03 — конец T05 по факту
        self.assertGreater(fc["E08"], D(2027, 3, 2) + dt.timedelta(days=lag))

    def test_faster_than_plan_not_earlier_than_plan_plus_lag(self) -> None:
        rows = plan(10)
        for k in range(5):  # по 2 дня вместо 3
            close(rows, k, D(2027, 2, 1) + dt.timedelta(days=2 * k), D(2027, 2, 2) + dt.timedelta(days=2 * k))
        lag, pace, fc = progress.compute(rows, D(2027, 2, 11))
        self.assertLess(lag, 0)
        self.assertLess(pace, 1)
        self.assertEqual(fc["E08"], D(2027, 3, 2) + dt.timedelta(days=lag))


if __name__ == "__main__":
    unittest.main()
