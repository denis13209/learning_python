#!/bin/bash
cd "$(dirname "$0")"
if [ "$(uname -m)" = "arm64" ]; then BIN=./lessonbot-macos-m; else BIN=./lessonbot-macos-intel; fi
chmod +x "$BIN"
xattr -d com.apple.quarantine "$BIN" 2>/dev/null
"$BIN"
