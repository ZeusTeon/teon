@echo off
setlocal

set "TEON_HOME=%~dp0.."
cd /d "%TEON_HOME%"

if not defined TEON_PROJECT_DIR set "TEON_PROJECT_DIR=%TEON_HOME%"

"%TEON_HOME%\bin\teon-server.exe"
