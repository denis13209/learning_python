// Вариант docs/simulation/sim.c для исследования v3.12: типы учеников из REPORT.md, только «все правила».
// Сборка: python docs/simulation/items_h.py && gcc -O3 -o /tmp/simp sim_profiles.c -I docs/simulation -lm && /tmp/simp 400
// Модель методики обучения: 120 пунктов программы, правила ai/ASSESSMENT.md, занятия с наставником.
// Это модель с принятыми допущениями, а не прогноз: она показывает, как каждое правило влияет на результат.
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "items.h"

#define MAXC 700
#define NLEV 6
typedef struct { double m, S, last; int topic, open, lev; } Concept;   // lev: 1 — нужно ✅ на У1, 2–4 — серия   // освоение, стабильность памяти (дни), последняя практика
typedef struct { int c0, nc, closed, closedDay, reviews, delayedDue, examDone; double minAtClose; int reopened, weakAtClose; } Topic;

typedef struct {               // ученик
    double alpha, S0, mins, skip, breakP, projF;
    const char *name;
} Student;
typedef struct {               // правила
    int mentor;                // 0 — нет обратной связи, 1 — строгий, 2 — мягкий
    int exam, delayed, spaced, series;  // series: 3 — серия У2-У3-У4 без ошибок; 1 — «одна верная задача»
    const char *name;
} Rules;

static unsigned long long rs;
static double rnd(void) { rs ^= rs << 13; rs ^= rs >> 7; rs ^= rs << 17; return (rs >> 11) * (1.0 / 9007199254740992.0); }

static Concept C[MAXC];
static Topic T[NITEMS];
static int nC;
static double day, budget, spent;
static const Student *st;
static const Rules *ru;
static long tasks, fails, regressions, reopenedByMentor;
static int DEBUG, CAT; static double catMin[8]; static long catN[8]; static double itemStart[NITEMS+1];

static double DIFFK = 0.8;
static const double DIFF0[NLEV] = {0, .20, .35, .50, .62, .72};
#define DIFF(l) (DIFF0[l] * DIFFK)   // трудность уровней У1–У5
static const double MIN[NLEV] = {0, 5, 8, 7, 20, 20};             // минут на задание
static double cdiff[MAXC];

static double TIMEK = 1.0;
static double FLOOR = 0.6, GAIN = 3.0, SLOPE = 24;   // выученное не исчезает до нуля: часть остаётся надолго
static double recall(int c) { return C[c].m * (FLOOR + (1 - FLOOR) * exp(-(day - C[c].last) / C[c].S)); }
static double pSolve(int c, int lev) {
    double x = (recall(c) - DIFF(lev) - cdiff[c]) * SLOPE;
    double p = 1.0 / (1.0 + exp(-x));
    return p * 0.97 + 0.01;  // описки и угадывание
}
// Одно задание: возвращает 1, если ✅. Ошибка — разбор, переобъяснение, лестница попроще (время и прирост).
static int task(int c, int lev, int review) {
    tasks++;
    double gap = day - C[c].last;
    int ok = rnd() < pSolve(c, lev);
    spent += MIN[lev] * TIMEK; catMin[CAT] += MIN[lev]; catN[CAT]++;
    if (ok) {
        C[c].m += GAIN * st->alpha * (1 - C[c].m) * 0.18;
        if (review && gap >= 2) C[c].S *= 2.2;   // вспомнил через паузу — память крепнет сильнее
        else C[c].S *= 1.12;
    } else {
        fails++;
        spent += (3 * MIN[1] + 8) * TIMEK; catMin[CAT] += 23;  // разбор + 3 задания проще
        C[c].m += GAIN * st->alpha * (1 - C[c].m) * 0.35;
        C[c].S *= 1.05;
    }
    if (C[c].m > 0.98) C[c].m = 0.98;
    C[c].last = day;
    return ok;
}

// Один шаг к ✅ по понятию: серия У2, У3, У4 подряд без ошибок (или ослабленное правило). Возвращает 1, когда освоено.
static int step(int c) {
    if (C[c].m < 0.05) { C[c].m = 0.15; spent += 10 * TIMEK; C[c].last = day; }  // теория
    if (C[c].lev <= 1) { if (task(c, 1, 0)) C[c].lev = 2; return 0; }
    if (ru->series == 1) { if (task(c, 3, 0)) { C[c].open = 0; return 1; } C[c].lev = 1; return 0; }
    if (task(c, C[c].lev, 0)) { if (++C[c].lev > 4) { C[c].open = 0; return 1; } }
    else C[c].lev = 1;          // ошибка обнуляет серию
    return 0;
}
static void reopen(int c) { C[c].open = 1; C[c].lev = 1; }

static void regress(int c) {   // регрессия: мини-откат по понятию — сразу лестница до серии
    regressions++;
    reopen(c); C[c].lev = 2;
    int g = 0; while (C[c].open && g++ < 40 && spent < budget * 1.5) step(c);
}

static int examTopic(int t) {  // экзамен темы: каждое понятие У4 + два У5, всё ✅
    int ok = 1, sv = CAT; CAT = 1;
    for (int i = 0; i < T[t].nc; i++) {
        int c = T[t].c0 + i;
        if (!task(c, 4, 0)) { ok = 0; reopen(c); }
    }
    for (int k = 0; k < 2; k++) {
        int c = T[t].c0 + (int)(rnd() * T[t].nc);
        if (!task(c, 5, 0)) { ok = 0; reopen(c); }
    }
    CAT = sv; return ok;
}

static double minRecall(int t) {
    double mn = 1;
    for (int i = 0; i < T[t].nc; i++) { double r = recall(T[t].c0 + i); if (r < mn) mn = r; }
    return mn;
}

static const int REV[4] = {3, 7, 21, 60};
static int revIdx[NITEMS]; static double revBase[NITEMS];

static void closeTopic(int t) {
    T[t].closed = 1; T[t].closedDay = (int)day;
    T[t].minAtClose = minRecall(t);
    if (T[t].minAtClose < 0.6) T[t].weakAtClose = 1;
    revIdx[t] = 0; revBase[t] = day;
}

// Повторение по графику 3/7/21/60 — одно задание У3–У5 в разминке.
static void dueReviews(int limit) {
    if (!ru->spaced) return;
    CAT = 2;
    for (int t = 0; t < NITEMS && limit > 0; t++) {
        if (!T[t].closed || T[t].nc == 0 || revIdx[t] >= 4 || day < revBase[t] + REV[revIdx[t]]) continue;
        int c = T[t].c0 + (int)(rnd() * T[t].nc);
        limit--;
        if (task(c, 3 + (int)(rnd() * 3), 1)) revIdx[t]++;
        else { regress(c); revIdx[t] = 0; revBase[t] = day; }
    }
}

// Практика в проектах и R: случайные закрытые понятия, задачи У3–У5.
static void practice(int upto, int n) {
    CAT = 3;
    for (int k = 0; k < n; k++) {
        int t = (int)(rnd() * upto);
        if (!T[t].closed || T[t].nc == 0) continue;
        int c = T[t].c0 + (int)(rnd() * T[t].nc);
        if (!task(c, 3 + (int)(rnd() * 3), 1)) regress(c);
    }
}

// Занятие с наставником: объясняет текущую тему и оценивает тему прошлой недели по тому, что видит вживую.
static void mentorLesson(int cur, int lastTopic) {
    if (cur < NITEMS && T[cur].nc > 0)
        for (int i = 0; i < T[cur].nc; i++) { int c = T[cur].c0 + i; if (C[c].m < 0.05) C[c].m = 0.15; C[c].m += 0.12 * (1 - C[c].m); C[c].last = day; }
    if (!ru->mentor || lastTopic < 0 || T[lastTopic].nc == 0) return;
    double sens = ru->mentor == 1 ? 0.85 : 0.40;   // насколько наставник замечает слабое понятие
    int weak = 0;
    for (int i = 0; i < T[lastTopic].nc; i++) {
        int c = T[lastTopic].c0 + i;
        if (!C[c].open && recall(c) < 0.55 && rnd() < sens) { reopen(c); weak = 1; }   // возвращается только уже «освоенное»
    }
    if (weak) {   // «Частично»: тема возвращается в работу
        reopenedByMentor++;
        if (T[lastTopic].closed) T[lastTopic].reopened = 1;
        T[lastTopic].closed = 0; T[lastTopic].examDone = 0; T[lastTopic].delayedDue = 0;
    }
}

typedef struct { double finish, junior, falseClose, falseLeft, firmJunior, firmEnd, p5End, tasks, fails, regr, reopened, hoursWeek; } Res;

static Res run(void) {
    Res r = {0};
    nC = 0;
    for (int t = 0; t < NITEMS; t++) {
        memset(&T[t], 0, sizeof T[t]);
        char k = ITEMS[t].id[0];
        if (k == 'T' || k == 'A') {
            T[t].c0 = nC; T[t].nc = ITEMS[t].blocks;
            for (int i = 0; i < T[t].nc; i++) {
                C[nC] = (Concept){0, st->S0, 0, t, 1, 1};
                cdiff[nC] = -0.04 + 0.12 * rnd() + 0.0006 * t;   // поздние темы чуть труднее
                nC++;
            }
        }
    }
    tasks = fails = regressions = reopenedByMentor = 0;
    day = 0; int cur = 0, lastTopic = -1, juniorDay = -1, closedTopics = 0, falseClose = 0;
    double projLeft = -1, totalMin = 0; int breakLeft = 0;
    int e08 = 0; for (int t = 0; t < NITEMS; t++) if (!strcmp(ITEMS[t].id, "E08")) e08 = t;
    while (cur < NITEMS && day < 2500) {
        int dow = ((int)day) % 7;   // 0 — понедельник (старт 01.02.2027)
        if (dow == 0) { mentorLesson(cur, lastTopic); lastTopic = cur < NITEMS && T[cur].nc ? cur : lastTopic; }
        if (breakLeft > 0) { breakLeft--; day++; continue; }
        if (dow == 0 && rnd() < st->breakP) { breakLeft = 7 + (int)(rnd() * 8); day++; continue; }
        if (rnd() < st->skip) { day++; continue; }
        budget = st->mins * (0.6 + 0.8 * rnd()); spent = 0;
        dueReviews(3);
        if (dow == 0) {   // понедельник: только повторение и ДЗ, новый материал не берём
            practice(cur, (int)(budget / 20)); totalMin += budget; day++; continue;
        }
        CAT = 4; // отложенная проверка: в другой день, три задания У3–У5
        for (int t = 0; t < cur; t++) if (T[t].delayedDue && day > T[t].delayedDue) {
            int ok = 1;
            for (int k = 0; k < 3; k++) { int c = T[t].c0 + (int)(rnd() * T[t].nc); if (!task(c, 3 + k, 1)) { ok = 0; reopen(c); } }
            if (ok) { T[t].delayedDue = 0; closeTopic(t); closedTopics++; if (T[t].weakAtClose) falseClose++; }
            else T[t].delayedDue = (int)day;
        }
        CAT = 5; // вернувшиеся темы и открытые понятия прошлых тем прорабатываются первыми, по шагу
        for (int t = 0; t < cur && spent < budget; t++) if (T[t].nc) {
            for (int i = 0; i < T[t].nc && spent < budget; i++) while (C[T[t].c0 + i].open && spent < budget) step(T[t].c0 + i);
            int open = 0; for (int i = 0; i < T[t].nc; i++) open |= C[T[t].c0 + i].open;
            if (!open && !T[t].closed && !T[t].delayedDue && spent < budget) {
                if (!ru->exam || examTopic(t)) { if (ru->delayed) T[t].delayedDue = (int)day; else { closeTopic(t); closedTopics++; if (T[t].weakAtClose) falseClose++; } }
            }
        }
        while (spent < budget && cur < NITEMS) {
            CAT = 0;
            char k = ITEMS[cur].id[0];
            if (T[cur].nc) {
                int c = -1;
                for (int i = 0; i < T[cur].nc; i++) if (C[T[cur].c0 + i].open) { c = T[cur].c0 + i; break; }
                if (c >= 0) { step(c); continue; }
                if (!ru->exam || examTopic(cur)) {
                    if (ru->delayed) T[cur].delayedDue = (int)day;
                    else { closeTopic(cur); closedTopics++; if (T[cur].weakAtClose) falseClose++; }
                    cur++; itemStart[cur] = day;   // следующий пункт — после отложенной проверки в модели не ждём: она идёт в разминке
                }
                continue;
            }
            // R, E, P, W, K, M — по времени, с практикой по закрытым темам
            if (projLeft < 0) {
                double f = (k == 'P' || k == 'W' || k == 'M' || k == 'K') ? st->projF : 1.0;
                projLeft = ITEMS[cur].days * 70.0 * f;
                if (k == 'E') {   // экзамен фазы: по заданию на каждую тему фазы, при ошибке — заново целиком
                    int again = 1, guard = 0;
                    while (again && guard++ < 10) {
                        again = 0;
                        for (int t = 0; t < cur; t++) if (ITEMS[t].phase == ITEMS[cur].phase && T[t].nc) {
                            int c = T[t].c0 + (int)(rnd() * T[t].nc);
                            if (!task(c, 4 + (int)(rnd() * 2), 1)) { again = 1; regress(c); }
                        }
                    }
                }
            }
            double chunk = budget - spent;
            if (chunk > projLeft) chunk = projLeft;
            practice(cur, k == 'R' ? (int)(chunk / 20) : (int)(chunk / 60));
            spent += chunk; projLeft -= chunk;
            if (projLeft <= 0.5) { projLeft = -1; if (cur == e08) juniorDay = (int)day; cur++; itemStart[cur] = day; }
        }
        if (cur > e08 && juniorDay < 0) juniorDay = (int)day;
        if (juniorDay == (int)day) {   // срез знаний в точке junior
            int firm = 0, all = 0;
            for (int c = 0; c < nC; c++) if (T[C[c].topic].closed) { all++; if (recall(c) >= 0.6) firm++; }
            r.firmJunior = all ? (double)firm / all : 0;
        }
        totalMin += spent;
        day++;
    }
    if (DEBUG) { const char *nm[] = {"новое", "экзамены", "повторение", "практика", "отлож.", "доработка"}; for (int i = 0; i < 6; i++) printf("%s: %.0f ч, заданий %ld\n", nm[i], catMin[i] / 60, catN[i]); }
    if (DEBUG > 1) for (int t = 0; t < cur; t++) printf("%s %.0f (план %d)\n", ITEMS[t].id, itemStart[t+1]-itemStart[t], ITEMS[t].days);
    int firm = 0, all = 0; double p5 = 0;
    for (int c = 0; c < nC; c++) { all++; if (recall(c) >= 0.6) firm++; p5 += pSolve(c, 5); }
    int left = 0;
    for (int t = 0; t < NITEMS; t++) if (T[t].weakAtClose && !T[t].reopened) left++;
    r.finish = day; r.junior = juniorDay; r.firmEnd = (double)firm / all; r.p5End = p5 / all;
    r.falseClose = closedTopics ? (double)falseClose / closedTopics : 0;
    r.falseLeft = closedTopics ? (double)left / closedTopics : 0;
    r.tasks = tasks; r.fails = tasks ? (double)fails / tasks : 0; r.regr = regressions; r.reopened = reopenedByMentor;
    r.hoursWeek = totalMin / 60.0 / (day / 7.0);
    return r;
}

static int cmpd(const void *a, const void *b) { double x = *(double *)a, y = *(double *)b; return (x > y) - (x < y); }

int main(int argc, char **argv) {
    int N = argc > 1 ? atoi(argv[1]) : 400;
    if (getenv("TIMEK")) TIMEK = atof(getenv("TIMEK"));
    if (argc > 4) DEBUG = atoi(argv[4]);
    if (argc > 5) GAIN = atof(argv[5]);
    if (argc > 6) SLOPE = atof(argv[6]);
    if (argc > 3) { DIFFK = atof(argv[2]); FLOOR = atof(argv[3]); }
    Student S[] = {
        {0.34, 10, 95, 0.03, 0.02, 0.85, "быстрый"},
        {0.25, 7, 75, 0.12, 0.03, 1.00, "средний"},
        {0.16, 5, 68, 0.00, 0.00, 1.25, "медленный, каждый день"},
        {0.25, 7, 75, 0.35, 0.08, 1.00, "нерегулярный"},
        {0.34, 2, 85, 0.06, 0.03, 0.90, "зубрила (быстро забывает)"},
        {0.25, 7, 120, 0.12, 0.03, 1.00, "средний, 2 ч в день"},
        {0.16, 5, 120, 0.00, 0.00, 1.25, "медленный, 2 ч каждый день"},
        {0.25, 7, 150, 0.12, 0.03, 1.00, "средний, 2,5 ч в день"},
        {0.34, 10, 150, 0.03, 0.02, 0.85, "быстрый, 2,5 ч в день"},
    };
    Rules R[] = {
        {1, 1, 1, 1, 3, "все правила, наставник строгий"},
    };
    int NS = sizeof S / sizeof *S, NR = sizeof R / sizeof *R;
    printf("ученик;правила;junior P10;junior P90;финиш (медиана, дн.);финиш P10;финиш P90;junior (медиана, дн.);часов в неделю;"
           "ложных закрытий ИИ, %%;осталось незамеченными, %%;возвратов наставником;регрессий;доля ошибок, %%;"
           "твёрдо помнит в точке junior, %%;твёрдо помнит в конце, %%;решит задачу уровня собеседования, %%\n");
    for (int s = 0; s < NS; s++) for (int q = 0; q < NR; q++) {
        st = &S[s]; ru = &R[q];
        double *fin = malloc(N * sizeof *fin), *jun = malloc(N * sizeof *jun);
        Res a = {0};
        for (int i = 0; i < N; i++) {
            rs = 0x9E3779B97F4A7C15ULL ^ (unsigned long long)(i * 7919 + 1);
            Res r = run();
            fin[i] = r.finish; jun[i] = r.junior;
            a.falseClose += r.falseClose; a.falseLeft += r.falseLeft; a.reopened += r.reopened; a.regr += r.regr;
            a.fails += r.fails; a.firmJunior += r.firmJunior; a.firmEnd += r.firmEnd; a.p5End += r.p5End; a.hoursWeek += r.hoursWeek;
        }
        qsort(fin, N, sizeof *fin, cmpd); qsort(jun, N, sizeof *jun, cmpd);
        printf("%s;%s;%.0f;%.0f;%.0f;%.0f;%.0f;%.0f;%.1f;%.1f;%.1f;%.1f;%.0f;%.1f;%.0f;%.0f;%.0f\n", st->name, ru->name, jun[N / 10], jun[N * 9 / 10],
               fin[N / 2], fin[N / 10], fin[N * 9 / 10], jun[N / 2], a.hoursWeek / N, 100 * a.falseClose / N, 100 * a.falseLeft / N,
               a.reopened / N, a.regr / N, 100 * a.fails / N, 100 * a.firmJunior / N, 100 * a.firmEnd / N, 100 * a.p5End / N);
        free(fin); free(jun);
    }
    return 0;
}
