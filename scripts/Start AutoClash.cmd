@echo off
setlocal
powershell.exe -NoLogo -NoProfile -ExecutionPolicy RemoteSigned -File "%~dp0run-windows-proxy.ps1"
set "result=%errorlevel%"
if not "%result%"=="0" pause
exit /b %result%
