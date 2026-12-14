#!/bin/sh
# Собирает браузерный эмулятор бота: настоящий код бота в WebAssembly.
# Запуск: sh bot/emu/build.sh, затем открыть bot/emu/index.html через любой локальный сервер:
#   cd bot/emu && python3 -m http.server 8765  →  http://localhost:8765
set -e
cd "$(dirname "$0")/.."
GOOS=js GOARCH=wasm go build -trimpath -ldflags "-s -w" -o emu/bot.wasm .
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" emu/ 2>/dev/null || cp "$(go env GOROOT)/misc/wasm/wasm_exec.js" emu/
echo "Готово: bot/emu/bot.wasm"
