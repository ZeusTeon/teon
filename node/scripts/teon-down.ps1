$ErrorActionPreference = "Stop"

$TeonHome = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$DataDir = Join-Path $TeonHome "data"

function Stop-TeonProcess([string]$Label, [string]$PidFile) {
    if (-not (Test-Path $PidFile)) {
        Write-Host "${Label}: not running."
        return
    }
    $rawPid = Get-Content $PidFile -ErrorAction SilentlyContinue | Select-Object -First 1
    $process = if ($rawPid) { Get-Process -Id ([int]$rawPid) -ErrorAction SilentlyContinue } else { $null }
    if (-not $process) {
        Remove-Item $PidFile -Force -ErrorAction SilentlyContinue
        Write-Host "${Label}: stale PID file removed."
        return
    }
    Stop-Process -Id $process.Id
    $process.WaitForExit()
    Remove-Item $PidFile -Force -ErrorAction SilentlyContinue
    Write-Host "${Label}: stopped."
}

Stop-TeonProcess "CometBFT" (Join-Path $DataDir "cometbft.pid")
Stop-TeonProcess "TEON application" (Join-Path $DataDir "teon-app.pid")
Stop-TeonProcess "Legacy TEON node" (Join-Path $DataDir "teon-node.pid")
