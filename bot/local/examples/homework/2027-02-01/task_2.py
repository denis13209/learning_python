from pathlib import Path

here = Path.cwd()
print(here)
for item in sorted(here.iterdir()):
    print(item.name)
