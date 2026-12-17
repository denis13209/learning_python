"""Тесты metrics.py: python -m unittest ai/scripts/test_metrics.py (из корня репозитория)."""
from __future__ import annotations

import shutil
import sys
import tempfile
import datetime as dt
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))
import metrics  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]

JOURNAL = """# T10. Функции

## Понятия

| № | Понятие | Статус | Серия (ID заданий) |
|---|---|---|---|
| 1 | def | ✅ | T10-02, T10-03, T10-04 |
| 2 | умолчания | 🟡 | — |

## Занятия

| Дата | Минут | С кем | Что пройдено |
|---|---|---|---|
| 01.03.2027 | 60 | наставник | разбор |
| 02.03.2027 | 90 | ИИ | понятие 1 |
| 09.03.2027 | 80 | ИИ | понятие 2 |
| 10.03.2027 | 70 | ИИ | понятие 2 |

## Задания

| ID | Дата | Уровень | Тип | Отметка | Ошибки |
|---|---|---|---|---|---|
| T10-01 | 02.03.2027 | У1 | по образцу | ✅ | — |
| T10-02 | 02.03.2027 | У2 | с нуля | ✅ | — |
| T10-03 | 02.03.2027 | У3 | предсказать вывод | ✅ | — |
| T10-04 | 02.03.2027 | У4 | рабочая задача | ✅ | — |
| T10-05 | 09.03.2027 | У3 | повторение T09 | ✅ | — |
| T10-06 | 09.03.2027 | У2 | с нуля | ❌ | E001 |
| T10-06.1 | 09.03.2027 | У1 | с нуля | ✅ | — |
| T10-07 | 10.03.2027 | У3 | повторение A01 | 🟡 | E002 |
| T10-08 | 10.03.2027 | У2 | с нуля | ✅ | — |
"""

OPEN = """# Ошибки в работе

## Открытые

### E002 · REG · LOG · Открыта
- **Пункт / задание:** T10 / T10-07
- **Тема-источник:** A01
- **Дата:** 10.03.2027
- **Суть:** граница «от 500» как `> 500`
- **Повторов:** 1

## На контроле

### E001 · ATT · На контроле
- **Пункт / задание:** T10 / T10-06
- **Дата:** 09.03.2027
- **Суть:** опечатка в имени
- **Повторов:** 0
"""


class MetricsTest(unittest.TestCase):
    def setUp(self) -> None:
        self.dir = Path(tempfile.mkdtemp())
        for rel in ["ai/STATE.md", "ai/STUDENT.md", "ai/errors/CLOSED.md", "PROGRESS.md", "mentor/attendance.md"]:
            (self.dir / rel).parent.mkdir(parents=True, exist_ok=True)
            shutil.copy(ROOT / rel, self.dir / rel)
        (self.dir / "ai/topics").mkdir(parents=True, exist_ok=True)
        (self.dir / "ai/topics/T10.md").write_text(JOURNAL, encoding="utf-8")
        (self.dir / "ai/errors/OPEN.md").write_text(OPEN, encoding="utf-8")
        state = (self.dir / "ai/STATE.md").read_text(encoding="utf-8")
        state = state.replace(
            "| Пункт | Закрыт | Следующая проверка | Шаг графика | Результаты (3д / 7д / 21д / 60д) |\n|---|---|---|---|---|",
            "| Пункт | Закрыт | Следующая проверка | Шаг графика | Результаты (3д / 7д / 21д / 60д) |\n|---|---|---|---|---|\n"
            "| T09 | 05.03.2027 | 12.03.2027 | 7д | ✅ / · / · / · |\n| T08 | 01.03.2027 | 22.03.2027 | 21д | ✅ / ✅ / · / · |")
        (self.dir / "ai/STATE.md").write_text(state, encoding="utf-8")
        student = (self.dir / "ai/STUDENT.md").read_text(encoding="utf-8")
        student = student.replace("| Слабое место | Ошибки | С | Последняя тренировка | Чистых подряд | Статус |\n|---|---|---|---|---|---|",
                                  "| Слабое место | Ошибки | С | Последняя тренировка | Чистых подряд | Статус |\n|---|---|---|---|---|---|\n"
                                  "| граница «от N» | E002 | 10.03.2027 | 03.03.2027 | 1/3 | активно |\n"
                                  "| срезы | E000 | 01.02.2027 | 20.02.2027 | 3/3 | преодолено 20.02.2027 |")
        (self.dir / "ai/STUDENT.md").write_text(student, encoding="utf-8")

    def tearDown(self) -> None:
        shutil.rmtree(self.dir)

    def run_on(self, today: str) -> str:
        metrics.main(["--root", str(self.dir), "--today", today])
        return (self.dir / "ai/METRICS.md").read_text(encoding="utf-8")

    def test_numbers_are_exact(self) -> None:
        r = metrics.load(self.dir, metrics.date("12.03.2027"))
        w = metrics.week(r, metrics.date("08.03.2027"))
        self.assertEqual(w.minutes, 150)  # только занятия с ИИ, без наставника
        self.assertEqual(w.days, 2)
        self.assertEqual((w.tasks, w.first), (5, 3))
        self.assertEqual((w.rev, w.rev_ok), (2, 1))
        self.assertEqual((w.new_err, w.reg), (2, 1))

    def test_mode_small_step_when_error_repeated(self) -> None:
        r = metrics.load(self.dir, metrics.date("12.03.2027"))
        mode, why = metrics.mode(r)
        self.assertEqual(mode, "Мелкий шаг")  # E002 повторилась — правило ASSESSMENT.md, раздел 9
        self.assertIn("E002", why)

    def test_due_list_has_overdue_control_and_weak_spot(self) -> None:
        text = self.run_on("12.03.2027")
        self.assertIn("ошибка E001 на контроле", text)
        self.assertIn("повторение T09 по графику", text)
        self.assertIn("слабое место «граница «от N»»", text)
        self.assertIn("просрочено с 10.03.2027", text)  # тренировка была 03.03 → положена 10.03
        self.assertNotIn("«срезы»", text.split("## Слабые места")[0])  # преодолённое не назначается
        self.assertNotIn("повторение T08", text)  # 22.03 — за горизонтом 7 дней

    def test_brief_lines_and_trend(self) -> None:
        text = self.run_on("14.03.2027")
        self.assertIn("с первой попытки — 3 (60 %)\n", text)  # 5 и 4 задачи — меньше 10: без стрелки и без оговорки
        self.assertNotIn("мало данных", text)
        self.assertIn("- REG — вернулись ошибки из уже пройденных тем (A01) — основание: E002", text)
        self.assertIn("- REPEAT — одна и та же ошибка повторилась — основание: E002", text)
        self.assertIn("🟡 График: по плану; занятий с ИИ 2 ч 30 мин — меньше плановых 7 ч", text)
        self.assertNotIn("чаще всего ошибается", text)  # по одной ошибке каждого вида — это не паттерн

    def test_monday_shows_last_week_for_todays_brief(self) -> None:
        """В понедельник «Неделя в цифрах» — прошедшая неделя: это неделя сегодняшней сводки (пересчёт в 00:01
        не должен обнулять цифры сводки, которую наставник получает в тот же день)."""
        sunday = self.run_on("14.03.2027")
        monday = self.run_on("15.03.2027")
        week = lambda t: t.split("## Неделя в цифрах")[1].split("## Сигналы")[0]  # noqa: E731
        lines = lambda t: [ln for ln in week(t).splitlines() if ln.startswith("- ")]  # noqa: E731
        self.assertEqual(lines(sunday), lines(monday))
        self.assertIn("для сводки к 15.03.2027", monday)
        self.assertIn("(по 14.03.2027)", monday)
        self.assertEqual(self.run_on("16.03.2027").count("занимался 0 ч 00 мин"), 1)  # со вторника — новая неделя

    def test_empty_lines_are_not_printed(self) -> None:
        """Нет прошлой недели — нет скобки «неделю назад 0 ч»; не было повторения — нет строки «нет данных»."""
        text = self.run_on("07.03.2027")  # неделя 01.03–07.03: одно занятие, повторений нет, неделя до неё пустая
        week = text.split("## Неделя в цифрах")[1].split("## Сигналы")[0]
        self.assertNotIn("неделю назад 0 ч 00 мин", week)
        self.assertNotIn("повторение старых тем", week)
        self.assertNotIn("нет данных", week)

    def test_pipe_inside_concept_name(self) -> None:
        """T23: «X | None» в названии понятия не ломает таблицу — ни без экранирования, ни с «\\|»."""
        for name in ("Аннотации: X | None, Optional", "Аннотации: X \\| None, Optional"):
            text = f"| № | Понятие | Статус | Серия (ID заданий) |\n|---|---|---|---|\n| 1 | {name} | ✅ | T23-03 |\n"
            rows = metrics.table(text)
            self.assertEqual(rows[0]["Статус"], "✅", name)
            self.assertEqual(rows[0]["Понятие"], "Аннотации: X | None, Optional", name)

    def test_empty_week_has_no_placeholder(self) -> None:
        """Неделя без занятий (перерыв): «задач решено: 0» — без «с первой попытки — 0 (нет данных)»."""
        text = self.run_on("21.02.2027")  # в учебном репозитории занятий ещё нет
        week = text.split("## Неделя в цифрах")[1].split("## Сигналы")[0]
        self.assertIn("- задач решено: 0\n", week)
        self.assertNotIn("нет данных", week)

    def test_student_observations_limit_and_evidence(self) -> None:
        """STUDENT.md, «Наблюдения»: не больше 15 строк, у каждой — доказательство; «Термины наставника» не ограничены."""
        r = metrics.Repo(today=dt.date(2027, 3, 7))
        ok = {"Дата": "01.03.2027", "Наблюдение": "читает traceback сверху", "Доказательство": "E004, T03-07"}
        r.observations = [dict(ok) for _ in range(15)]
        self.assertFalse(any("STUDENT.md" in m for m in metrics.consistency(r)))
        r.observations.append(dict(ok))
        self.assertTrue(any("16 строк, можно не больше 15" in m for m in metrics.consistency(r)))
        r.observations = [dict(ok, **{"Доказательство": "сам сказал"})]
        self.assertTrue(any("нет доказательства" in m for m in metrics.consistency(r)))
        for proof in ("E012", "T05-03", "занятие 2027-02-22", "22.02.2027"):
            r.observations = [dict(ok, **{"Доказательство": proof})]
            self.assertFalse(any("STUDENT.md" in m for m in metrics.consistency(r)), proof)

    def test_consistency_catches_broken_records(self) -> None:
        j = self.dir / "ai/topics/T10.md"
        j.write_text(j.read_text(encoding="utf-8").replace("| T10-08 | 10.03.2027 | У2 | с нуля | ✅ | — |",
                                                            "| T10-08 | | У2 | с нуля | ❌ | E009 |"), encoding="utf-8")
        text = self.run_on("12.03.2027")
        self.assertIn("ссылается на ошибку E009", text)
        self.assertIn("нет даты", text)
        self.assertIn("STATE.md: «Открыто: 0 · на контроле: 0», а в OPEN.md 1 и 1", text)

    def test_weekly_table_written_and_past_weeks_kept(self) -> None:
        self.run_on("12.03.2027")
        prog = (self.dir / "PROGRESS.md").read_text(encoding="utf-8")
        self.assertIn("| 01.03.2027 | 1.5 | 1 | 100 % |", prog)
        self.assertIn("| 08.03.2027 | 2.5 | 2 | 60 % | 50 % | 2 / 0 | 1 |", prog)
        # прошлая неделя не переписывается при следующем расчёте
        p = self.dir / "PROGRESS.md"
        p.write_text(p.read_text(encoding="utf-8").replace("| 01.03.2027 | 1.5 |", "| 01.03.2027 | 9.9 |"), encoding="utf-8")
        self.run_on("13.03.2027")
        self.assertIn("| 01.03.2027 | 9.9 |", (self.dir / "PROGRESS.md").read_text(encoding="utf-8"))

    def add_tasks(self, day: str, n: int, ok: int, prefix: str) -> None:
        j = self.dir / "ai/topics/T10.md"
        rows = "".join(f"| {prefix}-{i:02d} | {day} | У2 | с нуля | {'✅' if i < ok else '❌'} | — |\n" for i in range(n))
        j.write_text(j.read_text(encoding="utf-8").rstrip() + "\n" + rows, encoding="utf-8")

    def test_trend_only_with_enough_data(self) -> None:
        self.add_tasks("03.03.2027", 10, 5, "T10-P")   # прошлая неделя: 14 задач, 9 с первой попытки
        self.add_tasks("11.03.2027", 10, 10, "T10-N")  # эта неделя: 15 задач, 13 с первой попытки
        text = self.run_on("14.03.2027")
        self.assertIn("задач решено: 15, с первой попытки — 13 (87 %) (↑ неделю назад было 64 %)", text)

    def test_signals_cluster_and_illusion(self) -> None:
        extra = "".join(f"""
### E01{i} · ATT · Открыта
- **Пункт / задание:** T10 / T10-0{i}
- **Дата:** 11.03.2027
- **Суть:** не тот формат вывода
- **Повторов:** 0
""" for i in range(3)) + """
### E020 · EXPL · CONC · Открыта
- **Пункт / задание:** T10 / T10-04
- **Дата:** 12.03.2027
- **Суть:** код принят, объяснить, почему default-список общий, не смог
- **Повторов:** 0
"""
        p = self.dir / "ai/errors/OPEN.md"
        p.write_text(p.read_text(encoding="utf-8") + extra, encoding="utf-8")
        text = self.run_on("14.03.2027")
        self.assertIn("- CLUSTER-ATT — 4 ошибки за неделю одного вида: внимательность к требованиям — основание: E001, E010, E011, E012", text)
        self.assertIn("- EXPL — код верный, а объяснить, почему он работает, не может — риск на собеседовании — основание: E020", text)
        r = metrics.load(self.dir, metrics.date("14.03.2027"))
        self.assertEqual(next(e for e in r.errors if e.id == "E020").category, "CONC")  # EXPL — отметка, не категория

    def test_fast_on_big_history(self) -> None:
        import time
        topics = self.dir / "ai/topics"
        for k in range(100):
            rows = "".join(f"| X{k:02d}-{i:03d} | {1 + i % 28:02d}.02.2027 | У3 | с нуля | {'✅' if i % 4 else '❌'} | — |\n"
                           for i in range(100))
            (topics / f"T{k:02d}.md").write_text(
                f"# T{k:02d}\n\n## Задания\n\n| ID | Дата | Уровень | Тип | Отметка | Ошибки |\n|---|---|---|---|---|---|\n{rows}",
                encoding="utf-8")
        closed = "".join(f"| E{n:04d} | LOG | T01 | x | 01.02.2027 | 02.02.2027 | 0 |\n" for n in range(100, 1100))
        c = self.dir / "ai/errors/CLOSED.md"
        c.write_text(c.read_text(encoding="utf-8").rstrip() + "\n" + closed, encoding="utf-8")
        t = time.perf_counter()
        self.run_on("01.03.2027")
        self.assertLess(time.perf_counter() - t, 5.0)  # 10 000 заданий и 1000 ошибок

    def test_empty_repo_works(self) -> None:
        (self.dir / "ai/topics/T10.md").unlink()
        (self.dir / "ai/errors/OPEN.md").write_text("# Ошибки\n", encoding="utf-8")
        text = self.run_on("01.02.2027")
        self.assertIn("Ошибок пока нет", text)
        self.assertIn("заданий с датами ещё нет", text)


if __name__ == "__main__":
    unittest.main()
