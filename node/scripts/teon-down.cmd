@echo off
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0teon-down.ps1"
exit /b %errorlevel%
