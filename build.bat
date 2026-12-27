@echo off
cd /d %~dp0
set CGO_ENABLED=0
go build -trimpath -ldflags "-s -w -H windowsgui" -o MynaQuill.exe .
if errorlevel 1 (echo BUILD FAILED) else (echo OK: MynaQuill.exe)
pause
