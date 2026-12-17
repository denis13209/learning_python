"""Граничные значения аналитики (ai/scripts/metrics.py, validate_brief.py) — техника «анализ граничных значений».

Запуск из корня репозитория:  python -m unittest bot/e2e/test_metrics_boundaries.py
Каждый порог ТЗ проверяется по обе стороны границы: 53/60 и 80/87 % (режим подачи), 2/3 ошибки (кластер),
9/10 задач (тренд), 4/5 повторений (тренд повторения), 13/14 дней (удержание), Вс/Пн/Вт (неделя сводки),
30/31 строка сводки.
"""
from __future__ import annotations

import datetime as dt
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "ai" / "scripts"))
import metrics  # noqa: E402
import validate_brief  # noqa: E402

TODAY = dt.date(2027, 3, 7)  # воскресенье


def repo(first_try: int, total: int, errors: list[metrics.Error] | None = None) -> metrics.Repo:
    r = metrics.Repo(today=TODAY)
    for i in range(total):
        r.tasks.append(metrics.Task(f"T05-{i + 1:02d}", "T05", TODAY - dt.timedelta(days=i % 6), "У2", "с нуля",
                                    "✅" if i < first_try else "🟡", "—", i))
    r.errors = errors or []
    return r


def err(n: int, cat: str = "ATT", status: str = "Закрыта", opened: dt.date = TODAY, repeats: int = 0) -> metrics.Error:
    return metrics.Error(f"E{n:03d}", cat, False, status, "T05", opened, TODAY if status == "Закрыта" else None, repeats)


class Mode(unittest.TestCase):
    """ASSESSMENT.md, раздел 9: Крупный ≥ 85 % без открытых ошибок, Обычный 60–84 %, Мелкий < 60 %."""

    def test_59_percent_is_small_step(self):
        # 59 % из 100 нельзя получить на 15 заданиях — берём ближайшие точки: 8/15 = 53 %, 9/15 = 60 %
        self.assertEqual(metrics.mode(repo(8, 15))[0], "Мелкий шаг")

    def test_60_percent_is_normal(self):
        self.assertEqual(metrics.mode(repo(9, 15))[0], "Обычный")

    def test_84_percent_is_normal(self):
        # 12/15 = 80 %, 13/15 = 86,7 % — граница 85 % лежит между ними
        self.assertEqual(metrics.mode(repo(12, 15))[0], "Обычный")

    def test_85_percent_is_big_step(self):
        self.assertEqual(metrics.mode(repo(13, 15))[0], "Крупный шаг")

    def test_85_percent_with_open_error_is_normal(self):
        self.assertEqual(metrics.mode(repo(13, 15, [err(1, status="Открыта")]))[0], "Обычный")

    def test_repeated_error_forces_small_step(self):
        self.assertEqual(metrics.mode(repo(15, 15, [err(1, status="На контроле", repeats=1)]))[0], "Мелкий шаг")

    def test_only_last_15_tasks_count(self):
        r = repo(0, 15)
        for i in range(15):  # 15 более поздних заданий с первой попытки вытесняют старые
            r.tasks.append(metrics.Task(f"T06-{i:02d}", "T06", TODAY, "У2", "с нуля", "✅", "—", 100 + i))
        self.assertEqual(metrics.mode(r)[0], "Крупный шаг")


class Cluster(unittest.TestCase):
    """Три ошибки одного вида за неделю — сигнал; две — нет."""

    def test_two_errors_no_signal(self):
        self.assertEqual([c for c, _, _ in metrics.signals(repo(1, 1, [err(1), err(2)]))], [])

    def test_three_errors_signal(self):
        self.assertEqual([c for c, _, _ in metrics.signals(repo(1, 1, [err(1), err(2), err(3)]))], ["CLUSTER-ATT"])

    def test_three_errors_previous_week_no_signal(self):
        last_week = TODAY - dt.timedelta(days=7)
        self.assertEqual(metrics.signals(repo(1, 1, [err(i, opened=last_week) for i in (1, 2, 3)])), [])

    def test_mentor_remarks_are_not_a_cluster(self):
        codes = [c for c, _, _ in metrics.signals(repo(1, 1, [err(i, "MENT") for i in (1, 2, 3)]))]
        self.assertNotIn("CLUSTER-MENT", codes)


class TopCategory(unittest.TestCase):
    """«Чаще всего ошибается»: от 2 ошибок; при равенстве — все лидеры в постоянном порядке, а не случайный;
    замечания наставника (MENT) не считаются; окно — 4 недели (28 дней, включая сегодня)."""

    def line(self, cats, opened=TODAY):
        r = metrics.Repo(today=TODAY)
        r.errors = [metrics.Error(f"E{i:03d}", c, False, "Закрыта", "T05", opened) for i, c in enumerate(cats, 1)]
        return [ln for ln in metrics.render(r).splitlines() if "чаще всего" in ln]

    def test_one_error_is_not_a_pattern(self):
        self.assertEqual(self.line(["ATT", "LOG"]), [])

    def test_tie_is_stable_and_lists_both(self):
        self.assertEqual(self.line(["LOG", "ATT", "LOG", "ATT", "CONC"]),
                         ["- чаще всего ошибается за 4 недели: внимательность к требованиям и логика — по 2 из 5"])

    def test_mentor_remarks_not_counted(self):
        self.assertEqual(self.line(["MENT", "MENT", "MENT", "ATT", "ATT", "CONC"]),
                         ["- чаще всего ошибается за 4 недели: внимательность к требованиям — 2 из 3"])
        self.assertEqual(self.line(["MENT", "MENT", "ATT"]), [])

    def test_every_other_category_counts(self):
        for c in [k for k in metrics.CATEGORIES if k != "MENT"]:
            self.assertEqual(len(self.line([c, c])), 1, c)

    def test_window_is_4_weeks(self):
        self.assertEqual(len(self.line(["ATT", "ATT"], TODAY - dt.timedelta(days=27))), 1)
        self.assertEqual(self.line(["ATT", "ATT"], TODAY - dt.timedelta(days=28)), [])

    def test_tie_same_across_hash_seeds(self):
        import os
        import subprocess
        code = ("import sys,datetime as dt; sys.path.insert(0, %r); import metrics as m; r=m.Repo(today=dt.date(2027,3,7)); "
                "r.errors=[m.Error('E%%d'%%i,c,False,'Закрыта','T05',dt.date(2027,3,7)) for i,c in enumerate(['LOG','ATT','LOG','ATT'])]; "
                "print([l for l in m.render(r).splitlines() if 'чаще' in l])") % str(ROOT / "ai" / "scripts")
        outs = {subprocess.run([sys.executable, "-c", code], capture_output=True, text=True,
                               env={**os.environ, "PYTHONHASHSEED": str(seed)}).stdout for seed in range(8)}
        self.assertEqual(len(outs), 1, outs)


class Trend(unittest.TestCase):
    """Стрелка динамики — только от 10 задач (повторений — от 5) на обеих неделях."""

    def test_9_tasks_no_trend(self):
        self.assertEqual(metrics.trend(9, 9, 5, 10), "")

    def test_10_tasks_trend(self):
        self.assertIn("↑", metrics.trend(10, 10, 5, 10))

    def test_prev_week_9_tasks_no_trend(self):
        self.assertEqual(metrics.trend(10, 10, 5, 9), "")

    def test_reviews_4_no_trend_5_trend(self):
        self.assertEqual(metrics.trend(4, 4, 0, 5, metrics.MIN_REVIEWS_FOR_TREND), "")
        self.assertIn("↑", metrics.trend(5, 5, 0, 5, metrics.MIN_REVIEWS_FOR_TREND))

    def test_difference_under_5_points_is_same(self):
        self.assertEqual(metrics.trend(8, 10, 79, 100), " (как неделю назад)")  # 80 % против 79 %


class BriefWeek(unittest.TestCase):
    """Неделя для сводки: Вс — текущая, Пн — прошедшая (неделя сегодняшней сводки), Вт — уже новая."""

    def test_sunday_monday_tuesday(self):
        sun, mon, tue = dt.date(2027, 3, 7), dt.date(2027, 3, 8), dt.date(2027, 3, 9)
        self.assertEqual(metrics.brief_week(sun), dt.date(2027, 3, 1))
        self.assertEqual(metrics.brief_week(mon), dt.date(2027, 3, 1))
        self.assertEqual(metrics.brief_week(tue), dt.date(2027, 3, 8))


class Retention(unittest.TestCase):
    """Удержание за 14 дней: окно — сегодня и 13 дней до него."""

    def test_window_boundary(self):
        r = metrics.Repo(today=TODAY)
        r.tasks = [metrics.Task("a", "T05", TODAY - dt.timedelta(days=13), "У3", "повторение T01", "✅", "—", 1),
                   metrics.Task("b", "T05", TODAY - dt.timedelta(days=14), "У3", "повторение T01", "❌", "—", 2)]
        self.assertEqual(metrics.retention(r, TODAY - dt.timedelta(days=13), TODAY), (1, 1))


class BriefChecks(unittest.TestCase):
    """validate_brief.py на границах: «проблем нет» при сигнале, пункт без действия, внутренний термин."""

    METRICS = ("Рассчитано на **07.03.2027 (вс)**\n\n## Неделя в цифрах — для сводки наставнику\n\n- задач решено: 3\n\n"
               "## Сигналы для «🔴 Знания»\n\n- REPEAT — одна и та же ошибка повторилась — основание: E007\n\n**Черновик\n")

    def brief(self, red: str) -> str:
        return (f"**Коротко:** x\n**Что нужно от вас на занятии:** x\n**🔴 Знания:**\n{red}\n**🟡 График:** по плану\n\n"
                "**Неделя в цифрах**\n- задач решено: 3\n")

    def test_signal_with_action_ok(self):
        self.assertEqual(validate_brief.check(self.brief("- повтор (E007) — спросить на занятии"), self.METRICS,
                                              dt.date(2027, 3, 8)), [])

    def test_signal_without_action(self):
        self.assertTrue(validate_brief.check(self.brief("- повтор (E007)"), self.METRICS, dt.date(2027, 3, 8)))

    def test_signal_missing_id(self):
        self.assertTrue(validate_brief.check(self.brief("- повтор — спросить"), self.METRICS, dt.date(2027, 3, 8)))

    def test_metrics_two_days_old_needs_mark(self):
        probs = validate_brief.check(self.brief("- повтор (E007) — спросить"), self.METRICS, dt.date(2027, 3, 9))
        self.assertTrue(any("Цифры на 07.03.2027" in p for p in probs))

    def test_31_lines_before_days(self):
        """ТЗ 6.6: до «По дням» не больше 30 строк. Проверяет ли это validate_brief.py?"""
        long = self.brief("- повтор (E007) — спросить") + "".join(f"- строка {i}\n" for i in range(30)) + "**По дням**\n"
        probs = validate_brief.check(long, self.METRICS, dt.date(2027, 3, 8))
        self.assertTrue(any("30" in p for p in probs), "сводка с 40+ строками до «По дням» признана готовой")


if __name__ == "__main__":
    unittest.main()
