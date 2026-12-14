#!/bin/bash
# Собирает архив для локальной проверки бота: программы под Windows, macOS и Linux, настройки, сценарии, тестовая папка.
# Запуск: bash bot/local/build.sh  →  lessonbot-local.zip в текущей папке.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT="$(pwd)/lessonbot-local"
rm -rf "$OUT" "$OUT.zip"
mkdir -p "$OUT/test-repo/mentor/briefs" "$OUT/test-repo/ai"
cd "$ROOT/bot"
for t in "windows amd64 lessonbot-windows.exe" "darwin arm64 lessonbot-macos-m" "darwin amd64 lessonbot-macos-intel" "linux amd64 lessonbot-linux"; do
  set -- $t
  CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -trimpath -ldflags "-s -w" -o "$OUT/$3" .
done
L="$ROOT/bot/local"
cp "$L"/{ПРОВЕРКА.md,run-windows.bat,run-macos.command,run-linux.sh,reset-windows.bat,reset-macos-linux.sh} "$OUT/"
cp "$L/lessonbot.env.example" "$OUT/lessonbot.env"
cp -r "$L/examples" "$OUT/"
cp "$ROOT/ai/STATE.md" "$OUT/test-repo/ai/"
cp "$ROOT/PROGRESS.md" "$OUT/test-repo/"
cp "$ROOT/mentor/briefs/2027-02-01.md" "$L/examples/brief-2027-02-08.md" "$OUT/test-repo/mentor/briefs/"
mv "$OUT/test-repo/mentor/briefs/brief-2027-02-08.md" "$OUT/test-repo/mentor/briefs/2027-02-08.md"
cp "$L/examples/clean/"*.md "$OUT/test-repo/mentor/"
chmod +x "$OUT"/*.command "$OUT"/*.sh "$OUT"/lessonbot-linux "$OUT"/lessonbot-macos-*
cd "$(dirname "$OUT")" && zip -qr lessonbot-local.zip lessonbot-local
echo "готово: $(dirname "$OUT")/lessonbot-local.zip"
