#!/bin/bash
cd "$(dirname "$0")"
rm -f state.json state.json.bak
rm -rf test-repo/mentor/lessons test-repo/homework
cp examples/clean/approval.md examples/clean/attendance.md test-repo/mentor/
echo "Состояние бота сброшено: можно проверять с начала."
