@echo off
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0teon-up.ps1"
exit /b %errorlevel%
