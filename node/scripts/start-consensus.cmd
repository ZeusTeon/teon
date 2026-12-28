@echo off
setlocal

set "TEON_HOME=%~dp0.."
for /f "tokens=1,* delims==" %%A in ('findstr /B "TEON_COMETBFT_HOME=" "%TEON_HOME%\.env" 2^>nul') do set "COMET_HOME=%%B"
if "%COMET_HOME%"=="" set "COMET_HOME=.\data\cometbft"

pushd "%TEON_HOME%"
"%TEON_HOME%\bin\cometbft.exe" start --home "%COMET_HOME%"
set "RESULT=%errorlevel%"
popd
exit /b %RESULT%
