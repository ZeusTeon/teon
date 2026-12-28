@echo off
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0teon-status.ps1"
exit /b %errorlevel%
