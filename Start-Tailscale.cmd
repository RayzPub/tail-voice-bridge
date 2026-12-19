@echo off
setlocal
cd /d "%~dp0"
set "PATH=%ProgramFiles%\Tailscale;%PATH%"
if not exist "TailVoiceBridge.exe" (
  echo Build TailVoiceBridge.exe first. See README.md.
  pause
  exit /b 1
)
powershell.exe -NoProfile -Command "$ErrorActionPreference='Stop'; $s = tailscale.exe status --json | ConvertFrom-Json; $domain = $s.Self.DNSName.TrimEnd('.'); if ($s.BackendState -ne 'Running' -or $domain -notlike '*.ts.net') { throw 'Connect to Tailscale and enable MagicDNS first.' }; & '.\TailVoiceBridge.exe' -listen '127.0.0.1:18765' -host $domain -serve-port 9445; exit $LASTEXITCODE"
if errorlevel 1 pause
