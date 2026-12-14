@echo off
chcp 65001 >nul
cd /d "%~dp0"
del /q state.json state.json.bak 2>nul
rmdir /s /q test-repo\mentor\lessons 2>nul
rmdir /s /q test-repo\homework 2>nul
copy /y examples\clean\approval.md test-repo\mentor\approval.md >nul
copy /y examples\clean\attendance.md test-repo\mentor\attendance.md >nul
echo Состояние бота сброшено: можно проверять с начала.
pause
