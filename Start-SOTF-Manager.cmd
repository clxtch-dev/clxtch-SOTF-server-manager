@echo off
setlocal
cd /d "%~dp0"
if not exist "clxtch-sotf-host.exe" (
  echo clxtch-sotf-host.exe is missing. Extract the complete Windows ZIP.
  pause
  exit /b 1
)
"clxtch-sotf-host.exe" -open %*
set "result=%errorlevel%"
if not "%result%"=="0" pause
exit /b %result%
