@echo off
chcp 65001 >nul
setlocal
cd /d "%~dp0"
title cqooc-cli menu
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0cqooc.ps1"
if errorlevel 1 pause
endlocal
