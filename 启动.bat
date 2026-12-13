@echo off
chcp 65001 >nul
setlocal
cd /d "%~dp0"
title cqooc-cli
echo.
echo   === cqooc-cli : run with cqooc.json ===
echo.
echo   3 seconds to start, press Ctrl+C to cancel...
timeout /t 3 /nobreak >nul 2>nul
echo.
cqooc-cli.exe run
echo.
pause
endlocal
