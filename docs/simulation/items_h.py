"""Строит items.h для sim.c из ai/tools/program_data.py (только чтение программы).

Запуск из корня репозитория:
    python docs/simulation/items_h.py
    gcc -O3 -o /tmp/sim docs/simulation/sim.c -I docs/simulation -lm && /tmp/sim 400 > docs/simulation/result.csv
"""
import pathlib
import sys

root = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(root / "ai" / "tools"))
import program_data as p  # noqa: E402

rows = []
for ph in p.PHASES:
    for it in ph["items"]:
        rows.append('{"%s",%d,%d,%d}' % (it["id"], ph["num"], it["days"], max(1, len(it.get("blocks", [])))))
out = pathlib.Path(__file__).with_name("items.h")
out.write_text("typedef struct{const char*id;int phase;int days;int blocks;}Item;\n"
               "static const Item ITEMS[]={" + ",\n".join(rows) + "};\n#define NITEMS %d\n" % len(rows), encoding="utf-8")
print(out, len(rows), "пунктов")
