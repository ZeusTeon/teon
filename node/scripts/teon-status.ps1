$ErrorActionPreference = "Stop"

$TeonHome = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$DataDir = Join-Path $TeonHome "data"
$EnvFile = Join-Path $TeonHome ".env"
$port = "8080"

if (Test-Path $EnvFile) {
    $portLine = Get-Content $EnvFile | Where-Object { $_ -match "^TEON_PORT=" } | Select-Object -First 1
    if ($portLine) {
        $port = $portLine.Split("=", 2)[1].Trim()
    }
}

function Show-TeonProcess([string]$Label, [string]$PidFile) {
    if (-not (Test-Path $PidFile)) {
        Write-Host "${Label}: not running"
        return
    }
    $rawPid = Get-Content $PidFile -ErrorAction SilentlyContinue | Select-Object -First 1
    $process = if ($rawPid) { Get-Process -Id ([int]$rawPid) -ErrorAction SilentlyContinue } else { $null }
    if ($process) {
        Write-Host "${Label}: running (PID $($process.Id))"
    } else {
        Write-Host "${Label}: not running (stale PID file)"
    }
}

Show-TeonProcess "TEON application" (Join-Path $DataDir "teon-app.pid")
Show-TeonProcess "CometBFT" (Join-Path $DataDir "cometbft.pid")
try {
    $response = Invoke-WebRequest -UseBasicParsing -TimeoutSec 2 -Uri "http://127.0.0.1:$port/health/ready"
    Write-Host $response.Content
} catch {
    Write-Host "Readiness endpoint is unavailable."
}
