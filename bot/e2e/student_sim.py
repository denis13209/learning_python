"""Длинный прогон методики на разных типах учеников (исследование v3.12).

Связка: скрытая модель ученика (что он на самом деле знает) → эмулятор ИИ-преподавателя ai_teacher.py, который
ведёт НАСТОЯЩИЕ записи по PROMPT/ASSESSMENT → НАСТОЯЩИЕ progress.py, metrics.py, validate_brief.py → сводка
наставнику каждую неделю. Наставник-эмулятор раз в неделю проводит занятие, ставит оценку по скрытому знанию и
выдаёт ДЗ; файл занятия — в формате бота (bot/render.go).

Вопрос исследования: видят ли наставник и Денис по цифрам системы то, что происходит на самом деле, и что
методика даёт разным ученикам за полгода–год.

Запуск:  python3 -I student_sim.py --repo <копия репозитория> --profile average --weeks 46 --out out.json
"""
from __future__ import annotations

import argparse
import datetime as dt
import json
import math
import random
import re
import shutil
import sys
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import ai_teacher as ai  # noqa: E402

START = dt.date(2027, 2, 1)  # первое занятие с наставником (понедельник)

# Профили — в параметрах модели методики docs/simulation/sim.c (там она откалибрована): alpha — скорость
# освоения, S0 — начальная прочность памяти (дни), minutes — минут в день, skip — доля пропущенных дней,
# speed — множитель времени на задание, ceil — потолок «без описок», forget — множитель забывания,
# cats — вероятности видов ошибок, expl — доля ошибок на У3, где код верный, а объяснить не может.
PROFILES = {
    "fast": dict(title="Быстрый", alpha=0.34, S0=10, minutes=(80, 110), skip=0.03, speed=0.85, ceil=0.97, forget=1.0,
                 cats={"ATT": 3, "LOG": 2, "SYN": 1, "IDIOM": 2, "CONC": 1}, expl=0.05, breaks=[]),
    "average": dict(title="Средний", alpha=0.25, S0=7, minutes=(60, 90), skip=0.12, speed=1.0, ceil=0.97, forget=1.0,
                    cats={"ATT": 3, "LOG": 3, "SYN": 2, "TYPE": 2, "CONC": 2}, expl=0.1, breaks=[]),
    "slow_daily": dict(title="Медленный, но каждый день", alpha=0.16, S0=5, minutes=(60, 75), skip=0.0, speed=1.25,
                       ceil=0.97, forget=1.0, cats={"CONC": 4, "LOG": 3, "SYN": 3, "TYPE": 2, "ATT": 1}, expl=0.2, breaks=[]),
    "irregular": dict(title="Нерегулярный, с перерывами", alpha=0.25, S0=7, minutes=(40, 110), skip=0.35, speed=1.0,
                      ceil=0.97, forget=1.0, cats={"ATT": 3, "LOG": 3, "SYN": 2, "TYPE": 2, "CONC": 2}, expl=0.1,
                      breaks=[(9, 12), (27, 8)]),
    "careless": dict(title="Невнимательный", alpha=0.27, S0=7, minutes=(60, 90), skip=0.1, speed=0.9, ceil=0.9, forget=1.0,
                     cats={"ATT": 9, "LOG": 1, "SYN": 1}, expl=0.05, breaks=[]),
    "crammer": dict(title="Зубрила: решает сразу, быстро забывает", alpha=0.34, S0=2, minutes=(70, 100), skip=0.06,
                    speed=0.9, ceil=0.97, forget=2.5, cats={"CONC": 3, "LOG": 2, "ATT": 2}, expl=0.25, breaks=[]),
}
DIFF = {"У1": 0.2 * 0.8, "У2": 0.35 * 0.8, "У3": 0.5 * 0.8, "У4": 0.62 * 0.8, "У5": 0.72 * 0.8}
FLOOR, GAIN, SLOPE = 0.6, 3.0, 24
MIN = {"У1": 5, "У2": 8, "У3": 7, "У4": 20, "У5": 20}
DRILL_MIN = 23  # разбор ошибки и три задания проще (docs/simulation)
THEORY_MIN = 10
HW_MIN = 30


class Student:
    """Скрытое знание (как в sim.c): освоение m, прочность памяти S (дни), день последней практики."""

    def __init__(self, p: dict, rng: random.Random):
        self.p, self.rng = p, rng
        self.k: dict[tuple[str, int], list[float]] = {}
        self.cdiff: dict[tuple[str, int], float] = {}

    def state(self, key, day: int) -> list[float]:
        if key not in self.k:
            self.k[key] = [0.0, self.p["S0"] / self.p["forget"], day]
            self.cdiff[key] = -0.04 + 0.12 * self.rng.random()
        return self.k[key]

    def recall(self, key, day: int) -> float:
        m, s, last = self.state(key, day)
        return m * (FLOOR + (1 - FLOOR) * math.exp(-(day - last) / s))

    def p_ok(self, key, level: str, day: int) -> float:
        x = (self.recall(key, day) - DIFF[level] - self.cdiff[key]) * SLOPE
        return self.p["ceil"] / (1 + math.exp(-x)) + 0.01

    def attempt(self, key, level: str, day: int) -> bool:
        if key not in self.k or self.k[key][0] < 0.05:
            st = self.state(key, day)
            st[0], st[2] = max(st[0], 0.15), day  # теория
        ok = self.rng.random() < self.p_ok(key, level, day)
        m, s, last = self.k[key]
        gap = day - last
        if ok:
            m += GAIN * self.p["alpha"] * (1 - m) * 0.18
            s *= 2.2 if gap >= 2 else 1.12
        else:
            m += GAIN * self.p["alpha"] * (1 - m) * 0.35
            s *= 1.05
        self.k[key] = [min(m, 0.98), s, day]
        return ok

    def cat(self) -> str:
        c = self.p["cats"]
        return self.rng.choices(list(c), weights=list(c.values()))[0]


class Sim:
    def __init__(self, repo: Path, profile: str, seed: int, mentor_strict: float):
        self.repo, self.p, self.name = repo, PROFILES[profile], profile
        self.rng = random.Random(seed)
        self.st = Student(self.p, self.rng)
        self.strict = mentor_strict
        ai.ROOT = repo
        ai.load_truth()
        self.series: dict[tuple[str, int], list[str]] = {}   # понятие → уровни текущей серии без ошибок
        self.theory: set[tuple[str, int]] = set()
        self.pending_ctrl: list[tuple[str, tuple[str, int]]] = []  # (метка ошибки, понятие) — контроль в другой день
        self.exam_fails: dict[str, int] = {}
        self.exam_overrun: list[float] = []
        self.exam_minutes: list[int] = []
        self.time_week: dict[str, float] = {}
        self.special_done: dict[str, int] = {}  # R/E/P: сколько минут вложено
        self.weeks: list[dict] = []
        self.events: list[str] = []
        self.hw_open: list[dict] = []
        self.err_seq = 0
        self.lag_line = ""

    # ------------------------------------------------------------ программа
    def concepts(self, item: str) -> list[str]:
        return ai.item_concepts(item)

    def items(self) -> list[str]:
        return [i for i, _ in ai.program_items()]

    def phase_of(self, item: str) -> str:
        for p in sorted((self.repo / "program").glob("phase-*.md")):
            if re.search(rf"^## {item}\. ", p.read_text(encoding="utf-8"), re.M):
                return p.name
        return ""

    def next_item(self, item: str) -> str:
        ids = self.items()
        return ids[ids.index(item) + 1] if ids.index(item) + 1 < len(ids) else ""

    # ------------------------------------------------------------ задания
    def label(self) -> str:
        self.err_seq += 1
        return f"s{self.err_seq}"

    def task(self, item, ci, level, day_n, specs, kind="с нуля", review_of="", reg=False) -> bool:
        key = (item, ci)
        ok = self.st.attempt(key, level, day_n)
        spec = {"level": level, "kind": kind, "mark": "✅" if ok else "❌", "concept": ci if not review_of else 0}
        if review_of:
            spec["review_of"] = review_of
        if not ok:
            lab = self.label()
            flags = (["REG"] if reg else []) + (["EXPL"] if level == "У3" and self.rng.random() < self.p["expl"] * 3 else [])
            spec["err"] = {"label": lab, "cat": self.st.cat(), "summary": f"ошибка в «{(self.concepts(item) or ['задаче'])[max(ci - 1, 0)][:40]}»",
                           "flags": flags, "item": item}
            self.pending_ctrl.append((lab, key))
        specs.append(spec)
        return ok

    # ------------------------------------------------------------ день
    def day(self, date: dt.date) -> int:
        day_n = (date - START).days
        monday = date.weekday() == 0
        minutes = self.rng.randint(*self.p["minutes"])
        if not monday and self.rng.random() < self.p["skip"]:
            return 0
        for wk, length in self.p["breaks"]:
            b0 = START + dt.timedelta(weeks=wk)
            if b0 <= date < b0 + dt.timedelta(days=length):
                return 0
        budget = minutes / self.p["speed"]
        plan: dict = {"date": date.isoformat(), "minutes": minutes, "what": "", "tasks": []}
        specs = plan["tasks"]
        to_control, control_pass = [], []
        T = ai.TRUTH
        item = T["current"]
        spent = 0.0

        def cost(level):
            return MIN[level]

        # 1. Ошибки на контроле — контрольное задание в другой день, чем разбор.
        for lab, key in list(self.pending_ctrl):
            eid = ai.eid_of(lab)
            e = T["errors"].get(eid)
            if not e or e["status"] == "Закрыта" or e["opened"] == ai.dmy(date) or spent > budget:
                continue
            if e["status"] == "Открыта":
                continue
            ok = self.st.attempt(key, "У3", day_n)
            spent += cost("У3")
            if ok:
                control_pass.append(lab)
                if e["controls"] + 1 >= (2 if e["repeats"] else 1):
                    self.pending_ctrl.remove((lab, key))
                specs.append({"level": "У3", "kind": "контроль ошибки", "mark": "✅", "concept": key[1] if key[0] == item else 0})
            else:
                specs.append({"level": "У3", "kind": "контроль ошибки", "mark": "❌", "repeat": lab,
                              "concept": key[1] if key[0] == item else 0})
                spent += DRILL_MIN
                to_control.append(lab)
        # 2. Отложенная проверка.
        for it_id, dl in list(T["delayed"].items()):
            if ai.d(dl["due"]) <= date and not monday and spent < budget:
                cs = self.concepts(it_id) or [""]
                oks = [self.st.attempt((it_id, 1 + k % len(cs)), lv, day_n) for k, lv in enumerate(["У3", "У4", "У5"])]
                spent += 47
                if all(oks):
                    plan["delayed"] = it_id
                    plan["close"] = it_id
                    nxt = self.next_item(it_id)
                    if nxt:
                        plan["next"] = nxt
                    self.events.append(f"{date}: {it_id} закрыта")
                else:
                    # Провал отложенной проверки: ошибка, экзамен заново (ASSESSMENT, раздел 4).
                    T["delayed"].pop(it_id)
                    k = oks.index(False)
                    ci = 1 + k % len(cs)
                    lab = self.label()
                    specs.append({"level": ["У3", "У4", "У5"][k], "kind": "отложенная проверка", "mark": "❌", "concept": ci,
                                  "err": {"label": lab, "cat": self.st.cat(), "summary": "отложенная проверка", "item": it_id}})
                    self.pending_ctrl.append((lab, (it_id, ci)))
                    to_control.append(lab)
                    spent += DRILL_MIN
                    if it_id[0] in "TA":  # у R/E/P «понятия» — этапы, их провал проверки не отменяет
                        plan.setdefault("concepts_reopen", []).append(ci)
                        ai.item_info(it_id)["concepts"][str(ci)] = "🟡"  # сразу: новый материал ниже видит понятие в работе
                        self.series[(it_id, ci)] = []
                    self.events.append(f"{date}: {it_id} — отложенная проверка не пройдена")
        # 3. Повторение по графику: не больше трёх в день, сначала самые давние.
        for it_id in [i for i in T["spaced"] if i[0] not in "TA"]:
            T["spaced"].pop(it_id)  # по графику повторяются только темы T и A (ASSESSMENT, раздел 5)
        due = sorted((ai.d(sp["next"]), it_id) for it_id, sp in T["spaced"].items() if ai.d(sp["next"]) <= date)
        for _, it_id in due[:3]:
            if spent > budget:
                break
            cs = self.concepts(it_id) or [""]
            ci = self.rng.randint(1, len(cs))
            ok = self.st.attempt((it_id, ci), "У4", day_n)
            spent += cost("У4")
            spec = {"level": "У4", "kind": "повторение", "review_of": it_id, "mark": "✅" if ok else "❌"}
            if not ok:
                lab = self.label()
                spec["err"] = {"label": lab, "cat": self.st.cat(), "summary": f"ошибка в пройденной теме {it_id}", "flags": ["REG"],
                               "item": it_id}
                self.pending_ctrl.append((lab, (it_id, ci)))
                to_control.append(lab)
                spent += DRILL_MIN
            specs.append(spec)
        # 4. ДЗ наставника — первым делом после контроля.
        for hw in list(self.hw_open):
            if spent > budget:
                break
            accept = []
            for n in range(1, hw["n"] + 1):
                tries = 1
                while not self.st.attempt((item, 1), "У4", day_n) and tries < 3:
                    tries += 1
                accept.append({"n": n, "attempts": tries})
                spent += HW_MIN * tries / 1.5
            plan["hw"] = {"lesson": hw["date"], "at": f"{date:%d.%m} 19:{30 + len(self.hw_open):02d}", "accept": accept}
            self.hw_open.remove(hw)
            break
        # 5. Новый материал (не в понедельник и не после сданного экзамена до отложенной проверки).
        if not monday and item and item not in T["delayed"] and "close" not in plan:
            spent = self.new_material(item, date, day_n, plan, specs, to_control, spent, budget)
        plan["to_control"] = sorted(set(to_control + [lab for lab, _ in self.pending_ctrl
                                                       if ai.eid_of(lab) in T["errors"] and T["errors"][ai.eid_of(lab)]["status"] == "Открыта"
                                                       and not any(s.get("err", {}).get("label") == lab for s in specs)]))
        # Ошибки, разобранные сегодня, — на контроль (мини-лестница пройдена в тот же день).
        plan["to_control"] = sorted(set(plan["to_control"]) | {s["err"]["label"] for s in specs if s.get("err")})
        plan["control_pass"] = control_pass
        plan["what"] = f"{item}: {len(specs)} заданий"
        # Куда ушло время дня (для анализа нагрузки): по видам заданий, разбор ошибки — 23 мин.
        tw = self.time_week
        for sp in specs:
            k = sp.get("kind", "")
            cat = ("контроль ошибок" if k.startswith("контроль") else "повторение по графику" if sp.get("review_of")
                   else "отложенная проверка" if k.startswith("отложенная") else "R/E/P" if k.startswith(("практика", "экзамен фазы"))
                   else "новый материал")
            tw[cat] = tw.get(cat, 0) + MIN.get(sp.get("level", "У4"), 20) * self.p["speed"]
            if sp.get("err") or sp.get("repeat"):
                tw["разбор ошибок"] = tw.get("разбор ошибок", 0) + DRILL_MIN * self.p["speed"]
        if "exam" in plan:
            tw["экзамен"] = tw.get("экзамен", 0) + 20 * plan["exam"]["n"] * self.p["speed"]
        if "hw" in plan:
            tw["ДЗ наставника"] = tw.get("ДЗ наставника", 0) + sum(HW_MIN * a["attempts"] / 1.5 for a in plan["hw"]["accept"]) * self.p["speed"]
        if not specs and not any(k in plan for k in ("hw", "exam", "delayed", "close", "concepts_done", "concepts_reopen")):
            return 0
        ai.cmd_day(plan)
        return minutes

    def new_material(self, item, date, day_n, plan, specs, to_control, spent, budget) -> float:
        T = ai.TRUTH
        cs = self.concepts(item)
        kind = item[0]
        if not cs or kind in "REPWKM":
            # R/E/P и прочие: время по плану, итог — экзамен или результат (упрощение, см. отчёт).
            plan_days = int(re.search(rf"^\| {item} \|[^|]*\| (\d+) \|", (self.repo / "PROGRESS.md").read_text(encoding="utf-8"), re.M)[1])
            closed = [i for i, it in T["items"].items() if it["closed"]][-6:]
            while spent < budget:
                ref = self.rng.choice(closed) if closed else item
                ci = self.rng.randint(1, max(1, len(self.concepts(ref)) or 1))
                ok = self.st.attempt((ref, ci), "У4", day_n)
                spec = {"level": "У4", "kind": "практика " + item, "mark": "✅" if ok else "❌"}
                if not ok:
                    lab = self.label()
                    spec["err"] = {"label": lab, "cat": self.st.cat(), "summary": f"{item}: задача по {ref}", "item": item}
                    self.pending_ctrl.append((lab, (ref, ci)))
                    to_control.append(lab)
                    spent += DRILL_MIN
                specs.append(spec)
                spent += 20
                self.special_done[item] = self.special_done.get(item, 0) + 20
            open_here = [e for e in T["errors"].values() if e["item"] == item and e["status"] != "Закрыта"]
            # Этапы пункта («Понятия по порядку изучения» у R/E/P) отмечаются по мере вложенного времени.
            share = self.special_done.get(item, 0) / (plan_days * 75)
            for i in range(1, len(cs) + 1):
                if share >= i / max(len(cs), 1) and ai.concept_status(item, i) != "✅":
                    plan.setdefault("concepts_done", []).append(i)
            if share >= 1 and not open_here:
                if kind == "E":
                    # Экзамен фазы: по заданию на каждую тему фазы, все с первой попытки; ошибка — заново целиком.
                    phase = [i for i, it in T["items"].items() if it["closed"] and i[0] in "TA"
                             and self.phase_of(i) == self.phase_of(item)]
                    oks = [self.st.attempt((i, self.rng.randint(1, max(1, len(self.concepts(i))))), "У4", day_n) for i in phase]
                    self.exam_minutes.append(20 * len(phase))
                    if all(oks):
                        plan["exam"] = {"n": len(phase), "u5": 2, "mark": "✅"}
                        self.events.append(f"{date}: {item} — экзамен фазы сдан ({len(phase)} заданий)")
                    else:
                        self.exam_fails[item] = self.exam_fails.get(item, 0) + 1
                        bad = phase[oks.index(False)]
                        lab = self.label()
                        specs.append({"level": "У4", "kind": "экзамен фазы", "mark": "❌",
                                      "err": {"label": lab, "cat": self.st.cat(), "summary": f"экзамен фазы: {bad}", "item": item}})
                        self.pending_ctrl.append((lab, (bad, 1)))
                        to_control.append(lab)
                        self.special_done[item] = plan_days * 75 * 0.7  # проработка перед новым экзаменом
                        self.events.append(f"{date}: {item} — экзамен фазы не сдан ({self.exam_fails[item]})")
                else:
                    plan["exam"] = {"n": 4, "u5": 2, "mark": "✅"}
                    self.events.append(f"{date}: {item} — итог пункта")
            return spent
        # Темы T и A: серия У2 → У3 → У4 по каждому понятию, затем экзамен.
        for ci in range(1, len(cs) + 1):
            if spent >= budget:
                break
            key = (item, ci)
            if ai.concept_status(item, ci) == "✅":
                continue
            if key not in self.theory:
                self.theory.add(key)
                spent += THEORY_MIN + MIN["У1"]
                self.task(item, ci, "У1", day_n, specs, kind="по образцу")
            ser = self.series.setdefault(key, [])
            while spent < budget and len(ser) < 3:
                lv = ["У2", "У3", "У4"][len(ser)]
                spent += MIN[lv]
                if self.task(item, ci, lv, day_n, specs):
                    ser.append(lv)
                else:
                    ser.clear()
                    spent += DRILL_MIN
            if len(ser) == 3:
                plan.setdefault("concepts_done", []).append(ci)
                ai.item_info(item)["concepts"][str(ci)] = "✅"  # учитывается в этом же дне при проверке экзамена
            break  # одно понятие за раз
        open_here = [e for e in T["errors"].values() if e["item"] == item and e["status"] == "Открыта"
                     and not any(s.get("err", {}).get("label") == e["label"] for s in specs)]
        all_done = all(ai.concept_status(item, i + 1) == "✅" for i in range(len(cs)))
        exam_cost = 20 * (len(cs) + 2)
        # Экзамен — одним заходом; начинается, если на него осталось хотя бы 60 % его времени (день затянется).
        if all_done and not open_here and (budget - spent >= 0.6 * exam_cost or spent <= 15):
            self.exam_overrun.append(max(0, spent + exam_cost - budget))
            oks = [self.st.attempt((item, 1 + k % len(cs)), "У5" if k < 2 else "У4", day_n) for k in range(len(cs) + 2)]
            spent += 20 * (len(cs) + 2)
            if all(oks):
                plan["exam"] = {"n": len(cs) + 2, "u5": 2, "mark": "✅"}
                self.events.append(f"{date}: {item} — экзамен сдан")
            else:
                self.exam_fails[item] = self.exam_fails.get(item, 0) + 1
                plan["exam"] = {"n": len(cs) + 2, "u5": 2, "mark": "❌"}
                bad = 1 + oks.index(False) % len(cs)
                lab = self.label()
                specs.append({"level": "У4", "kind": "разбор экзамена", "mark": "✅", "concept": bad,
                              "err": {"label": lab, "cat": self.st.cat(), "summary": "ошибка на экзамене", "item": item}})
                self.pending_ctrl.append((lab, (item, bad)))
                plan.setdefault("concepts_reopen", []).append(bad)
                self.series[(item, bad)] = []
                self.events.append(f"{date}: {item} — экзамен не сдан ({self.exam_fails[item]})")
        return spent

    # ------------------------------------------------------------ наставник
    def lesson(self, date: dt.date, day_n: int) -> None:
        """Занятие с наставником: объясняет текущую тему, оценивает её по скрытому знанию, выдаёт ДЗ."""
        T = ai.TRUTH
        item = T["current"]
        cs = self.concepts(item)
        name = ai.item_name(item)
        started = [i for i in range(1, len(cs) + 1) if (item, i) in self.st.k]
        # Объяснение наставника — практика всех понятий темы.
        for i in range(1, len(cs) + 1):
            self.st.attempt((item, i), "У1", day_n)
            self.theory.add((item, i))
        diff, grade = [], "Освоено"
        if started and cs:
            rec = {i: self.st.recall((item, i), day_n) for i in started}
            worst = min(rec, key=rec.get)
            if rec[worst] < 0.45 and self.rng.random() < self.strict:
                grade = "Не освоено"
            elif rec[worst] < 0.65 and self.rng.random() < self.strict:
                grade = "Частично"
            if grade != "Освоено":
                diff.append(f"путается в «{cs[worst - 1][:50]}»")
        elif cs:
            grade = "Частично"  # тему только объяснили — освоенной её не назовёшь
        n_hw = 1 if self.p["title"].startswith("Медл") else 2
        tasks = "".join(f"\n### Задание {k}\n\nЗадача по теме {item}, часть {k}.\n\n**Критерии приёмки:**\n\n"
                        f"- [ ] Выполнено всё, что указано в задании\n" for k in range(1, n_hw + 1))
        due = (date + dt.timedelta(days=7)).isoformat()
        md = (f"# Занятие {date.isoformat()} · {item} {name}\n\n"
              "> Файл записал бот по анкете наставника. Изменения — только через бота (кнопка «Дополнить»).\n\n"
              "| Статус | Записано | Дополнено |\n|---|---|---|\n"
              f"| Состоялось | {date:%d.%m.%Y} 19:30 | — |\n\n"
              "## Что прошли\n\n" + "".join(f"- {c}\n" for c in (cs[:3] or [name])) +
              "\n## Сложности у Дениса\n\n" + ("".join(f"- {x}\n" for x in diff) or "- Сложностей не было\n") +
              "\n## План устранения\n\n- Отработать с ИИ-преподавателем до следующего занятия\n\n"
              f"## Оценка темы наставником\n\n{grade}\n\n## ДЗ\n\n**Срок:** {due} · **Заданий:** {n_hw}\n{tasks}")
        (self.repo / "mentor" / "lessons" / f"{date.isoformat()}.md").write_text(md, encoding="utf-8")
        self.hw_open.append({"date": date.isoformat(), "n": n_hw})
        self.last_grade = (date, item, grade, started)

    def after_lesson(self, date: dt.date) -> None:
        """Следующий день: ИИ читает анкету; «Частично»/«Не освоено» — понятие обратно в работу (PROMPT, раздел 8)."""
        g = getattr(self, "last_grade", None)
        if not g or g[0] != date - dt.timedelta(days=1):
            return
        _, item, grade, started = g
        if grade in ("Частично", "Не освоено") and item == ai.TRUTH["current"] and started:
            worst = min(started, key=lambda i: self.st.recall((item, i), (date - START).days))
            if ai.concept_status(item, worst) == "✅":
                ai.item_info(item)["concepts"][str(worst)] = "🟡"
                self.series[(item, worst)] = []
        for e in ai.TRUTH["errors"].values():
            if e["cat"] == "MENT" and e["status"] == "Открыта":
                self.pending_ctrl.append((e["label"], (e["item"], 1)))
                e["status"] = "На контроле"

    # ------------------------------------------------------------ неделя
    def brief(self, monday: dt.date) -> dict:
        today = monday - dt.timedelta(days=1)
        r = ai.cmd_brief({"monday": monday.isoformat(), "today": today.isoformat()})
        ai.save_truth()
        met = (self.repo / "ai" / "METRICS.md").read_text(encoding="utf-8")
        day_n = (today - START).days
        closed = [i for i, it in ai.TRUTH["items"].items() if it["closed"]]
        keys = [(i, c) for i in closed for c in range(1, len(self.concepts(i)) + 1)] or []
        hidden = {
            "closed": len(closed),
            "recall": round(sum(self.st.recall(k, day_n) for k in keys) / len(keys), 3) if keys else None,
            "interview": round(sum(self.st.p_ok(k, "У5", day_n) for k in keys) / len(keys), 3) if keys else None,
            "weak_closed": sum(1 for i in closed if min(self.st.recall((i, c), day_n) for c in range(1, len(self.concepts(i)) + 1) or [1]) < 0.45),
        }
        lag = re.search(r"Отставание от плана \| (-?\d+) дн", met)
        junior = re.search(r"Junior: план / прогноз \| ([\d.]+) / ([\d.]+)", met)
        ret = re.search(r"Удержание[^|]*\| ([^|]+) \|", met)
        # Прогноз по формуле до v3.12 (план + отставание по последнему закрытому пункту) — для сравнения.
        prog = (self.repo / "PROGRESS.md").read_text(encoding="utf-8")
        rows = [[x.strip() for x in ln.strip().strip("|").split("|")] for ln in prog.splitlines()
                if re.match(r"^\| [TAREPWKM]\d\d \|", ln)]
        cl = [c for c in rows if c[8] == "✅" and c[7]]
        old_lag = (ai.d(cl[-1][7]) - ai.d(cl[-1][4])).days if cl else 0
        e08 = next(c for c in rows if c[0] == "E08")
        old_junior = ai.dmy(ai.d(e08[4]) + dt.timedelta(days=old_lag))
        pace = re.search(r"\| Темп \| ([\d.]+) дн", met)
        time_week, self.time_week = self.time_week, {}
        tasks_w = [t for t in ai.TRUTH["tasks"] if monday - dt.timedelta(days=7) <= ai.d(t["date"]) < monday]
        return {
            "monday": monday.isoformat(), "valid": r["valid"], "validate": r.get("validate", ""), "oracle": r["oracle"],
            "lines": r["lines_before_days"], "chars": len(r["text"]), "signals": r["signals"], "week": r["week_lines"],
            "mode": ai.TRUTH.get("mode"), "lag": int(lag[1]) if lag else None,
            "junior": junior[2] if junior else None, "old_lag": old_lag, "old_junior": old_junior,
            "pace": float(pace[1]) if pace else None, "time_week": {k: round(v) for k, v in time_week.items()}, "retention": ret[1].strip() if ret else None,
            "current": ai.TRUTH["current"], "tasks": len(tasks_w),
            "first_try": round(sum(t["mark"] == "✅" for t in tasks_w) / len(tasks_w), 3) if tasks_w else None,
            "minutes": sum(s["minutes"] for s in ai.TRUTH["sessions"] if s["who"] == "ИИ" and monday - dt.timedelta(days=7) <= ai.d(s["date"]) < monday),
            "open_errors": sum(e["status"] != "Закрыта" for e in ai.TRUTH["errors"].values()),
            "consistency": re.search(r"## Согласованность записей\n\n(.*?)(?:\n## |\Z)", met, re.S)[1].strip(),
            "hidden": hidden, "text": r["text"] if monday.day <= 7 else "",
        }

    def run(self, weeks: int) -> dict:
        t0 = time.time()
        ai.cmd_day({"date": START.isoformat(), "minutes": 0, "start": "T01", "tasks": []})
        for w in range(weeks):
            monday = START + dt.timedelta(weeks=w)
            if w:
                self.weeks.append(self.brief(monday))
            day_n = (monday - START).days
            cancelled = w and self.rng.random() < 0.08
            if not cancelled:
                self.lesson(monday, day_n)
            for k in range(7):
                date = monday + dt.timedelta(days=k)
                if k == 1:
                    self.after_lesson(date)
                self.day(date)
        self.weeks.append(self.brief(START + dt.timedelta(weeks=weeks)))
        return {"profile": self.name, "title": self.p["title"], "weeks": self.weeks, "events": self.events,
                "exam_fails": self.exam_fails, "exam_overrun": self.exam_overrun, "phase_exam_minutes": self.exam_minutes, "errors": len(ai.TRUTH["errors"]), "tasks": len(ai.TRUTH["tasks"]),
                "seconds": round(time.time() - t0, 1)}


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--repo", required=True)
    ap.add_argument("--profile", required=True, choices=list(PROFILES))
    ap.add_argument("--weeks", type=int, default=26)
    ap.add_argument("--seed", type=int, default=1)
    ap.add_argument("--strict", type=float, default=0.85)
    ap.add_argument("--out", required=True)
    a = ap.parse_args()
    work = Path(a.repo)
    res = Sim(work, a.profile, a.seed, a.strict).run(a.weeks)
    Path(a.out).write_text(json.dumps(res, ensure_ascii=False, indent=1), encoding="utf-8")
    last = res["weeks"][-1]
    print(a.profile, "недель", a.weeks, "закрыто", last["hidden"]["closed"], "отставание", last["lag"], "сек", res["seconds"])
    return 0


if __name__ == "__main__":
    sys.exit(main())
