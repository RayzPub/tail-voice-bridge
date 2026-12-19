@echo off
setlocal
cd /d "%~dp0"
if not exist "TailVoiceBridge.exe" (
  echo Build TailVoiceBridge.exe first. See README.md.
  pause
  exit /b 1
)
start "" "%~dp0TailVoiceBridge.exe"
if errorlevel 1 pause
