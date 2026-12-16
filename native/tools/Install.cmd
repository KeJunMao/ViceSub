@echo off
setlocal
"%~dp0runtime\python.exe" -B -X utf8 -m tools.setup %*
set "result=%errorlevel%"
if "%~1"=="" pause
exit /b %result%
