@echo off
setlocal
cd /d "%~dp0"
if not exist "dist\windows\TailVoiceBridge.exe" (
  echo Build TailVoiceBridge.exe first. See README.md.
  pause
  exit /b 1
)
start "" "%~dp0dist\windows\TailVoiceBridge.exe"
if errorlevel 1 pause
