"""Анализ длинных прогонов (REPORT.md): метрики, бэктест прогноза, графики → charts/.

Нужны: runs/<профиль>_<сид>.json от bot/e2e/student_sim.py и копии репозитория прогонов в /tmp/simrun_<профиль>_<сид>
(бэктест читает их PROGRESS.md), model_profiles.csv — вывод sim_profiles.c (модель методики с типами учеников).
"""
from __future__ import annotations

import csv
import datetime as dt
import glob
import json
import statistics as S
import sys
from pathlib import Path

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt  # noqa: E402

sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "ai" / "scripts"))
import progress  # noqa: E402

OUT = Path(__file__).parent / "charts"
OUT.mkdir(exist_ok=True)
plt.rcParams.update({"font.family": "DejaVu Sans", "font.size": 9, "axes.spines.top": False, "axes.spines.right": False,
                     "axes.grid": True, "grid.alpha": 0.25, "figure.dpi": 150})
ORDER = ["fast", "average", "careless", "crammer", "slow_daily", "irregular"]
COL = {"fast": "#2E7D32", "average": "#1F4E79", "careless": "#E08E0B", "crammer": "#8E24AA", "slow_daily": "#C62828",
       "irregular": "#6D6D6D"}
START = dt.date(2027, 2, 1)
D = lambda s: dt.datetime.strptime(s, "%d.%m.%Y").date() if "." in s else dt.date.fromisoformat(s)  # noqa: E731


def load():
    runs = {}
    for f in glob.glob(str(Path(__file__).parent / "runs" / "*.json")):
        name, seed = Path(f).stem.rsplit("_", 1)
        r = json.load(open(f))
        r["seed"] = int(seed)
        r["repo"] = f"/tmp/simrun_{name}_{seed}"
        runs.setdefault(name, []).append(r)
    return runs


def rows_of(repo: str) -> list[list[str]]:
    out = []
    for ln in Path(repo, "PROGRESS.md").read_text(encoding="utf-8").splitlines():
        if progress.ROW.match(ln):
            out.append([x.strip() for x in ln.strip().strip("|").split("|")])
    return out


def backtest(repo: str) -> dict:
    """Прогноз конца каждого пункта, сделанный в понедельник w, против фактической даты закрытия."""
    rows = rows_of(repo)
    closed = [(i, D(c[7])) for i, c in enumerate(rows) if c[8] == "✅" and c[7]]
    errs = {"old": [], "new": []}
    for w in range(8, 70, 2):
        day = START + dt.timedelta(weeks=w)
        snap = [list(c) for c in rows]
        for c in snap:
            if c[7] and D(c[7]) >= day:
                c[7], c[8] = "", "🟡"
            if c[6] and D(c[6]) >= day:
                c[6] = ""
        cl = [c for c in snap if c[8] == "✅" and c[7]]
        old_lag = (D(cl[-1][7]) - D(cl[-1][4])).days if cl else 0
        _, _, fc = progress.compute(snap, day)
        for i, actual in closed:
            if actual < day + dt.timedelta(days=28):  # горизонт не меньше 4 недель
                continue
            old = D(rows[i][4]) + dt.timedelta(days=old_lag)
            errs["old"].append((actual - old).days)
            errs["new"].append((actual - fc[rows[i][0]]).days)
    return errs


def main() -> None:
    runs = load()
    summary = {}
    for name in ORDER:
        rs = runs.get(name, [])
        if not rs:
            continue
        agg = {"title": rs[0]["title"], "n": len(rs)}
        W = [r["weeks"] for r in rs]
        last = [w[-1] for w in W]
        agg["closed"] = S.mean(l["hidden"]["closed"] for l in last)
        agg["current"] = [l["current"] for l in last]
        agg["lag"] = S.mean(l["lag"] for l in last)
        agg["recall"] = S.mean(l["hidden"]["recall"] for l in last)
        agg["interview"] = S.mean(l["hidden"]["interview"] for l in last)
        agg["weak_closed"] = S.mean(l["hidden"]["weak_closed"] for l in last)
        agg["hours_week"] = S.mean(sum(w["minutes"] for w in ws) / 60 / len(ws) for ws in W)
        agg["first_try"] = S.mean(S.mean(x["first_try"] for x in ws if x["first_try"] is not None) for ws in W)
        rv = []
        for ws in W:
            ok = tot = 0
            for x in ws:
                for ln in x["week"]:
                    if "повторение старых тем — задач:" in ln:
                        n = int(ln.split("задач: ")[1].split(",")[0])
                        p = int(ln.split("без ошибок — ")[1].split(" %")[0])
                        tot += n
                        ok += n * p / 100
            rv.append(ok / tot if tot else None)
        agg["review_ok"] = S.mean(x for x in rv if x is not None)
        agg["invalid_briefs"] = sum(sum(not x["valid"] for x in ws) for ws in W)
        agg["briefs"] = sum(len(ws) for ws in W)
        agg["oracle"] = sum(sum(1 for x in ws for o in x["oracle"] if "истин" in o) for ws in W)
        agg["consistency_weeks"] = sum(sum(x["consistency"] != "Расхождений нет." for x in ws) for ws in W)
        agg["mode_switches"] = S.mean(sum(ws[i]["mode"] != ws[i - 1]["mode"] for i in range(1, len(ws))) for ws in W)
        agg["signals_week"] = S.mean(sum(len(x["signals"]) for x in ws) / len(ws) for ws in W)
        agg["quiet_weeks"] = S.mean(sum(1 for x in ws if not x["signals"]) / len(ws) for ws in W)
        agg["lines_max"] = max(x["lines"] for ws in W for x in ws)
        agg["chars_median"] = S.median(x["chars"] for ws in W for x in ws)
        tw = {}
        for ws in W:
            for x in ws:
                for k, v in x["time_week"].items():
                    tw[k] = tw.get(k, 0) + v
        tot = sum(tw.values())
        agg["time_share"] = {k: v / tot for k, v in tw.items()}
        agg["exam_fails"] = S.mean(sum(r["exam_fails"].values()) for r in rs)
        agg["phase_exam_fails"] = S.mean(sum(v for k, v in r["exam_fails"].items() if k[0] == "E") for r in rs)
        agg["phase_exam_minutes"] = S.mean(S.mean(r["phase_exam_minutes"]) for r in rs if r["phase_exam_minutes"])
        agg["errors"] = S.mean(r["errors"] for r in rs)
        agg["tasks"] = S.mean(r["tasks"] for r in rs)
        bt = {"old": [], "new": []}
        for r in rs:
            e = backtest(r["repo"])
            for k in bt:
                bt[k] += e[k]
        agg["bt_old_mae"] = S.mean(abs(x) for x in bt["old"]) if bt["old"] else None
        agg["bt_new_mae"] = S.mean(abs(x) for x in bt["new"]) if bt["new"] else None
        agg["bt_old_bias"] = S.mean(bt["old"]) if bt["old"] else None
        agg["bt_new_bias"] = S.mean(bt["new"]) if bt["new"] else None
        agg["bt_n"] = len(bt["old"])
        summary[name] = agg
    json.dump(summary, open(OUT / "summary.json", "w"), ensure_ascii=False, indent=1)
    charts(runs, summary)
    for k, a in summary.items():
        print(k, {x: (round(v, 3) if isinstance(v, float) else v) for x, v in a.items() if x != "time_share"})


def charts(runs, summary):
    names = [n for n in ORDER if n in runs]
    titles = {"fast": "Быстрый", "average": "Средний", "careless": "Невнимательный", "crammer": "Зубрила",
              "slow_daily": "Медленный ежедневный", "irregular": "Нерегулярный"}
    # 1. Закрытые пункты по неделям против плана.
    rows = rows_of(runs["average"][0]["repo"])
    plan_closed = []
    for w in range(1, 71):
        day = START + dt.timedelta(weeks=w)
        plan_closed.append(sum(1 for c in rows if D(c[4]) < day))
    fig, ax = plt.subplots(figsize=(7.2, 3.6))
    ax.plot(range(1, 71), plan_closed, color="black", lw=2, ls="--", label="план")
    for n in names:
        for i, r in enumerate(runs[n]):
            ax.plot(range(1, len(r["weeks"]) + 1), [x["hidden"]["closed"] for x in r["weeks"]], color=COL[n], lw=1.4,
                    alpha=1 if i == 0 else 0.45, label=titles[n] if i == 0 else None)
    ax.set_xlabel("неделя обучения (от 01.02.2027)")
    ax.set_ylabel("закрыто пунктов программы")
    ax.set_title("Темп: закрытые пункты против базового плана", loc="left", fontweight="bold")
    ax.legend(fontsize=7, ncol=2, frameon=False)
    fig.tight_layout()
    fig.savefig(OUT / "01_pace.png")
    plt.close(fig)
    # 2. Отставание: новое (по текущему пункту) и старое.
    fig, ax = plt.subplots(figsize=(7.2, 3.4))
    for n in ["slow_daily", "irregular"]:
        if n not in runs:
            continue
        r = runs[n][0]
        ax.plot(range(1, 41), [x["lag"] for x in r["weeks"][:40]], color=COL[n], lw=1.6, label=f"{titles[n]} — v3.12")
        ax.plot(range(1, 41), [x["old_lag"] for x in r["weeks"][:40]], color=COL[n], lw=1.2, ls=":", drawstyle="steps-post",
                label=f"{titles[n]} — до v3.12")
    ax.set_xlabel("неделя")
    ax.set_ylabel("отставание, дн.")
    ax.set_title("Отставание, которое видит наставник: первые 40 недель", loc="left", fontweight="bold")
    ax.legend(fontsize=7, frameon=False)
    fig.tight_layout()
    fig.savefig(OUT / "02_lag.png")
    plt.close(fig)
    # 3. Прогноз junior по неделям: старый и новый, плюс медиана модели методики.
    simc = {}
    for row in csv.reader(open(str(Path(__file__).parent / "model_profiles.csv")), delimiter=";"):
        if row[0] != "ученик":
            simc[row[0]] = START + dt.timedelta(days=int(row[7]))
    fig, ax = plt.subplots(figsize=(7.2, 3.6))
    for n, sn in [("average", "средний"), ("fast", "быстрый"), ("slow_daily", "медленный, каждый день")]:
        if n not in runs:
            continue
        r = runs[n][0]
        xs = range(1, len(r["weeks"]) + 1)
        ax.plot(xs, [D(x["junior"]) for x in r["weeks"]], color=COL[n], lw=1.6, label=f"{titles[n]}: прогноз v3.12")
        ax.plot(xs, [D(x["old_junior"]) for x in r["weeks"]], color=COL[n], lw=1.1, ls=":", label=f"{titles[n]}: прогноз до v3.12")
        if sn in simc:
            ax.axhline(simc[sn], color=COL[n], lw=0.8, ls="-.", alpha=0.7)
    ax.axhline(dt.date(2027, 12, 20), color="black", lw=1, ls="--", label="план: 20.12.2027")
    ax.set_xlabel("неделя, когда сделан прогноз")
    ax.set_ylabel("дата готовности к junior")
    ax.set_title("Прогноз junior: что видит наставник (штрих-пунктир — модель методики, 400 прогонов)", loc="left",
                 fontweight="bold", fontsize=8.5)
    ax.legend(fontsize=6.5, frameon=False, ncol=3, loc="upper center", bbox_to_anchor=(0.5, -0.17))
    fig.set_size_inches(7.2, 4.1)
    fig.tight_layout()
    fig.savefig(OUT / "03_forecast.png")
    plt.close(fig)
    # 4. Знание на деле: помнит и решит задачу собеседования.
    fig, ax = plt.subplots(figsize=(7.2, 3.0))
    x = range(len(names))
    ax.bar([i - 0.2 for i in x], [100 * summary[n]["recall"] for n in names], 0.4, color="#1F4E79", label="помнит закрытые темы")
    ax.bar([i + 0.2 for i in x], [100 * summary[n]["interview"] for n in names], 0.4, color="#E08E0B",
           label="решит задачу собеседования по закрытой теме")
    for i, n in enumerate(names):
        ax.text(i - 0.2, 100 * summary[n]["recall"] + 1, f"{100 * summary[n]['recall']:.0f}", ha="center", fontsize=7)
        ax.text(i + 0.2, 100 * summary[n]["interview"] + 1, f"{100 * summary[n]['interview']:.0f}", ha="center", fontsize=7)
    ax.set_xticks(list(x), [titles[n].replace(" ", "\n") for n in names], fontsize=7.5)
    ax.set_ylim(0, 112)
    ax.set_ylabel("%, скрытая модель ученика")
    ax.set_title("Качество знаний через 70 недель (по закрытым темам)", loc="left", fontweight="bold")
    ax.legend(fontsize=7, frameon=False, loc="upper center", ncol=2)
    fig.tight_layout()
    fig.savefig(OUT / "04_quality.png")
    plt.close(fig)
    # 5. Куда уходит время.
    cats = ["новый материал", "экзамен", "разбор ошибок", "повторение по графику", "контроль ошибок", "отложенная проверка",
            "R/E/P", "ДЗ наставника"]
    cc = ["#1F4E79", "#C62828", "#E08E0B", "#2E7D32", "#8E24AA", "#6D6D6D", "#4FA3D1", "#B8860B"]
    fig, ax = plt.subplots(figsize=(7.2, 3.4))
    left = [0] * len(names)
    for c, colr in zip(cats, cc):
        vals = [100 * summary[n]["time_share"].get(c, 0) for n in names]
        ax.barh([titles[n] for n in names], vals, left=left, color=colr, label=c)
        for i, v in enumerate(vals):
            if v >= 7:
                ax.text(left[i] + v / 2, i, f"{v:.0f}", ha="center", va="center", color="white", fontsize=7)
        left = [a + b for a, b in zip(left, vals)]
    ax.set_xlim(0, 100)
    ax.set_xlabel("% учебного времени за 70 недель")
    ax.set_title("Куда уходит время: экзамены — самая большая статья", loc="left", fontweight="bold")
    ax.legend(fontsize=6.5, frameon=False, ncol=4, loc="upper center", bbox_to_anchor=(0.45, -0.18))
    ax.invert_yaxis()
    fig.tight_layout()
    fig.savefig(OUT / "05_time.png")
    plt.close(fig)
    # 6. Модель методики: junior по типам учеников (медиана и P10–P90).
    rows_s = [r for r in csv.reader(open(str(Path(__file__).parent / "model_profiles.csv")), delimiter=";") if r[0] != "ученик"]
    fig, ax = plt.subplots(figsize=(7.2, 3.2))
    for i, r in enumerate(rows_s):
        med, p10, p90 = (START + dt.timedelta(days=int(r[k])) for k in (7, 2, 3))
        ax.plot([p10, p90], [i, i], color="#1F4E79", lw=5, alpha=0.35, solid_capstyle="butt")
        ax.plot(med, i, "o", color="#1F4E79")
        ax.text(p90 + dt.timedelta(days=12), i, med.strftime("%m.%Y"), va="center", fontsize=7)
    ax.axvline(dt.date(2027, 12, 20), color="black", ls="--", lw=1)
    ax.text(dt.date(2027, 12, 25), len(rows_s) - 0.6, "план 20.12.2027", fontsize=7)
    ax.set_yticks(range(len(rows_s)), [r[0] for r in rows_s], fontsize=7.5)
    ax.invert_yaxis()
    ax.set_title("Junior по модели методики: точка — медиана, полоса — 80 % прогонов",
                 loc="left", fontweight="bold", fontsize=8.5)
    import matplotlib.dates as mdates
    ax.xaxis.set_major_locator(mdates.MonthLocator(bymonth=[1, 7]))
    ax.xaxis.set_major_formatter(mdates.DateFormatter("%m.%Y"))
    fig.tight_layout()
    fig.savefig(OUT / "06_junior_model.png")
    plt.close(fig)
    # 7. Что видит наставник против правды: повторение без ошибок и «помнит».
    fig, ax = plt.subplots(figsize=(5.2, 3.4))
    for n in names:
        ax.scatter(100 * summary[n]["review_ok"], 100 * summary[n]["interview"], s=60, color=COL[n])
        ax.annotate(titles[n], (100 * summary[n]["review_ok"], 100 * summary[n]["interview"]), fontsize=7,
                    xytext=(4, 3), textcoords="offset points")
    ax.set_xlabel("видит наставник: «повторение старых тем без ошибок», %")
    ax.set_ylabel("на деле: решит задачу собеседования, %")
    ax.set_title("Видна ли слабость ученика по цифрам сводки", loc="left", fontweight="bold")
    fig.tight_layout()
    fig.savefig(OUT / "07_visibility.png")
    plt.close(fig)


if __name__ == "__main__":
    main()
