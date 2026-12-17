"""Тесты validate_brief.py: python -m unittest ai/scripts/test_validate_brief.py (из корня репозитория)."""
from __future__ import annotations

import datetime as dt
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))
from validate_brief import check  # noqa: E402

METRICS = """# METRICS

> … Рассчитано на **21.03.2027 (вс)**. …

## Неделя в цифрах — для сводки наставнику

Неделя 15.03.2027–21.03.2027 (по 21.03.2027); в скобках — динамика к прошлой неделе.

- занимался 6 ч 10 мин при плане 7–10,5 ч, дней с занятиями: 5 из 7 (неделю назад 8 ч 00 мин, 6 из 7)
- задач решено: 24, с первой попытки — 14 (58 %) (↓ неделю назад было 79 %)
- повторение старых тем — задач: 5, без ошибок — 60 % (как неделю назад)
- ошибок: новых 6, разобрано и закрыто 3; ошибок в старых темах: 1

## Сигналы для «🔴 Знания»

> …

- REG — вернулись ошибки из уже пройденных тем (T06) — основание: E010
- CLUSTER-ATT — 3 ошибки за неделю одного вида: внимательность к требованиям — основание: E012, E013, E014

**Черновик двух строк сводки** — …
"""

GOOD = """# К занятию 2027-03-22

**Коротко:** T10 «Функции» идёт медленнее: на неделе больше ошибок, чем обычно.
**Что нужно от вас на занятии:** проверить вживую границы в условиях.

**🔴 Знания:**
- снова путает «не больше N» и «меньше N» — ошибка из пройденной темы T06 вернулась (E010): проверить вживую на одной задаче
- три ошибки за неделю из-за невнимательности к формату вывода (E012, E013, E014): действий не требуется, ИИ отрабатывает
**🟡 График:** по плану; занимался 6 ч при плане 7–10,5 ч (со слов Дениса — командировка)

**Неделя в цифрах**
- занимался 6 ч 10 мин при плане 7–10,5 ч, дней с занятиями: 5 из 7 (неделю назад 8 ч 00 мин, 6 из 7)
- задач решено: 24, с первой попытки — 14 (58 %) (↓ неделю назад было 79 %)
- повторение старых тем — задач: 5, без ошибок — 60 % (как неделю назад)
- ошибок: новых 6, разобрано и закрыто 3; ошибок в старых темах: 1
"""

DAY = dt.date(2027, 3, 22)


class ValidateBriefTest(unittest.TestCase):
    def test_good_brief_passes(self) -> None:
        self.assertEqual(check(GOOD, METRICS, DAY), [])

    def test_prettified_numbers_rejected(self) -> None:
        bad = GOOD.replace("14 (58 %) (↓ неделю назад было 79 %)", "20 (83 %) (↑ неделю назад было 79 %)")
        problems = check(bad, METRICS, DAY)
        self.assertTrue(any("не совпадает с METRICS.md" in p for p in problems), problems)

    def test_all_good_when_signals_rejected(self) -> None:
        bad = GOOD.replace("""**🔴 Знания:**
- снова путает «не больше N» и «меньше N» — ошибка из пройденной темы T06 вернулась (E010): проверить вживую на одной задаче
- три ошибки за неделю из-за невнимательности к формату вывода (E012, E013, E014): действий не требуется, ИИ отрабатывает""",
                           "**🔴 Знания:** проблем нет — действий не требуется, Денис молодец")
        problems = check(bad, METRICS, DAY)
        self.assertTrue(any("«проблем нет»" in p for p in problems), problems)
        self.assertTrue(any("сигнал REG не отражён" in p for p in problems), problems)
        self.assertTrue(any("сигнал CLUSTER-ATT не отражён" in p for p in problems), problems)

    def test_red_item_needs_action(self) -> None:
        bad = GOOD.replace(": проверить вживую на одной задаче", "")
        problems = check(bad, METRICS, DAY)
        self.assertTrue(any("без действия" in p for p in problems), problems)

    def test_forbidden_terms(self) -> None:
        bad = GOOD.replace("(E010)", "(регрессия E010, У4)").replace("формату вывода", "формату вывода, это ATT")
        problems = " ".join(check(bad, METRICS, DAY))
        for term in ("«регрессия»", "«У1–У5»", "коды категорий"):
            self.assertIn(term, problems)

    def test_stale_metrics_need_mark(self) -> None:
        stale = METRICS.replace("21.03.2027 (вс)", "18.03.2027 (чт)")
        problems = check(GOOD, stale, DAY)
        self.assertTrue(any("«Цифры на 18.03.2027»" in p for p in problems), problems)
        self.assertEqual(check(GOOD + "\nЦифры на 18.03.2027.\n", stale, DAY), [])

    def test_missing_required_line(self) -> None:
        problems = check(GOOD.replace("**🟡 График:**", "**График:**"), METRICS, DAY)
        self.assertIn("нет обязательной строки **🟡 График:**", problems)

    def test_line_limit_before_days(self) -> None:
        """ТЗ 6.6: до «По дням» не больше 30 строк; пустые строки не считаются."""
        base = GOOD.rstrip() + "\n\n**По дням**\n- 15.03 · 60 мин · T10 · —\n"
        n = sum(1 for ln in base.split("**По дням**")[0].splitlines() if ln.strip())
        fill = lambda k: base.replace("**По дням**", "".join(f"строка {i}\n" for i in range(k)) + "**По дням**")  # noqa: E731
        self.assertEqual(check(fill(30 - n), METRICS, DAY), [])
        problems = check(fill(31 - n), METRICS, DAY)
        self.assertTrue(any("до «По дням» 31 строк" in p for p in problems), problems)
        self.assertEqual(check(fill(30 - n).replace("\n\n", "\n\n\n\n"), METRICS, DAY), [])  # пустые строки не в счёт

    def test_real_examples_pass(self) -> None:
        root = Path(__file__).resolve().parents[2]
        first = (root / "mentor/briefs/2027-02-01.md").read_text(encoding="utf-8")
        empty = METRICS.replace("занимался 6 ч 10 мин", "занимался 0 ч 00 мин").replace("задач решено: 24", "задач решено: 0")
        empty = empty.split("## Сигналы")[0] + "## Сигналы для «🔴 Знания»\n\nСигналов нет.\n"
        self.assertEqual(check(first, empty, dt.date(2027, 2, 1)), [])


if __name__ == "__main__":
    unittest.main()
