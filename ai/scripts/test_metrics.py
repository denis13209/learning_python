"""Тесты metrics.py: python -m unittest ai/scripts/test_metrics.py (из корня репозитория)."""
from __future__ import annotations

import shutil
import sys
import tempfile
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
        self.assertIn("с первой попытки — 3 (60 %) (↓ неделю назад было 100 %)", text)
        self.assertIn("🔴 Знания: вернулись ошибки из закрытых тем: E002 (A01)", text)
        self.assertIn("ошибка повторилась: E002", text)
        self.assertIn("🟡 График: по плану; занятий с ИИ 2 ч 30 мин — меньше плановых 7 ч", text)
        self.assertIn("чаще всего ошибается за 4 недели", text)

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

    def test_empty_repo_works(self) -> None:
        (self.dir / "ai/topics/T10.md").unlink()
        (self.dir / "ai/errors/OPEN.md").write_text("# Ошибки\n", encoding="utf-8")
        text = self.run_on("01.02.2027")
        self.assertIn("Ошибок пока нет", text)
        self.assertIn("заданий с датами ещё нет", text)


if __name__ == "__main__":
    unittest.main()
