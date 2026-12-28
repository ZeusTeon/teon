$ErrorActionPreference = "Stop"

$TeonHome = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$EnvFile = Join-Path $TeonHome ".env"
$EnvExample = Join-Path $TeonHome "env.example"
$DataDir = Join-Path $TeonHome "data"
$AppPidFile = Join-Path $DataDir "teon-app.pid"
$CometPidFile = Join-Path $DataDir "cometbft.pid"
$AppLog = Join-Path $DataDir "teon-app.log"
$AppErrorLog = Join-Path $DataDir "teon-app.err.log"
$CometLog = Join-Path $DataDir "cometbft.log"
$CometErrorLog = Join-Path $DataDir "cometbft.err.log"

function Read-TeonEnv {
    $result = @{}
    if (-not (Test-Path $EnvFile)) {
        return $result
    }
    foreach ($line in Get-Content $EnvFile) {
        $trimmed = $line.Trim()
        if ($trimmed -eq "" -or $trimmed.StartsWith("#") -or -not $trimmed.Contains("=")) {
            continue
        }
        $parts = $trimmed.Split("=", 2)
        $result[$parts[0].Trim()] = $parts[1].Trim().Trim('"').Trim("'")
    }
    return $result
}

function New-RandomHex([int]$Bytes) {
    $buffer = New-Object byte[] $Bytes
    $generator = [Security.Cryptography.RandomNumberGenerator]::Create()
    try {
        $generator.GetBytes($buffer)
    } finally {
        $generator.Dispose()
    }
    return -join ($buffer | ForEach-Object { $_.ToString("x2") })
}

function Get-RunningProcessFromFile([string]$Path) {
    if (-not (Test-Path $Path)) {
        return $null
    }
    $rawPid = (Get-Content $Path -ErrorAction SilentlyContinue | Select-Object -First 1)
    if (-not $rawPid) {
        Remove-Item $Path -Force -ErrorAction SilentlyContinue
        return $null
    }
    $process = Get-Process -Id ([int]$rawPid) -ErrorAction SilentlyContinue
    if (-not $process) {
        Remove-Item $Path -Force -ErrorAction SilentlyContinue
    }
    return $process
}

if (-not (Test-Path $EnvExample)) {
    $EnvExample = Join-Path $TeonHome ".env.example"
}
$BundledNetwork = Join-Path $TeonHome "networks\teon-mainnet\network.json"
if (-not (Test-Path $EnvFile) -and (Test-Path (Join-Path $TeonHome "VERSION")) -and (Test-Path $BundledNetwork)) {
    & (Join-Path $TeonHome "bin\teonctl.exe") join-network --network $BundledNetwork --output $TeonHome
    if ($LASTEXITCODE -ne 0) { throw "Mainnet initialization failed" }
}
if (-not (Test-Path $EnvFile)) {
    if (-not (Test-Path $EnvExample)) {
        throw "env.example is missing"
    }
    $adminToken = New-RandomHex 32
    $nodeId = "node-$env:COMPUTERNAME-$([Guid]::NewGuid().ToString('N'))"
    $content = Get-Content $EnvExample -Raw
    $content = $content -replace "(?m)^TEON_ADMIN_TOKEN=.*$", "TEON_ADMIN_TOKEN=$adminToken"
    $content = $content -replace "(?m)^TEON_NODE_ID=.*$", "TEON_NODE_ID=$nodeId"
    $content = $content -replace "(?m)^TEON_SERVER_URL=.*$", "TEON_SERVER_URL=http://localhost:8080"
    Set-Content -Path $EnvFile -Value $content -Encoding ASCII
    Write-Host "Created $EnvFile with generated local secrets."
}

New-Item -ItemType Directory -Force -Path $DataDir | Out-Null
$settings = Read-TeonEnv
$consensusMode = if ($env:TEON_CONSENSUS_MODE) { $env:TEON_CONSENSUS_MODE } elseif ($settings["TEON_CONSENSUS_MODE"]) { $settings["TEON_CONSENSUS_MODE"] } else { "legacy" }
$port = if ($env:TEON_PORT) { $env:TEON_PORT } elseif ($settings["TEON_PORT"]) { $settings["TEON_PORT"] } else { "8080" }

$appProcess = Get-RunningProcessFromFile $AppPidFile
$cometProcess = Get-RunningProcessFromFile $CometPidFile
if ($appProcess -and ($consensusMode -ne "cometbft" -or $cometProcess)) {
    Write-Host "TEON node is already running."
    exit 0
}
if ($appProcess -or $cometProcess) {
    throw "Only one TEON process is running. Run teon-down.cmd before restarting."
}

$cometHomeValue = if ($env:TEON_COMETBFT_HOME) { $env:TEON_COMETBFT_HOME } elseif ($settings["TEON_COMETBFT_HOME"]) { $settings["TEON_COMETBFT_HOME"] } else { ".\data\cometbft" }
$cometHome = if ([IO.Path]::IsPathRooted($cometHomeValue)) { $cometHomeValue } else { Join-Path $TeonHome $cometHomeValue }
if ($consensusMode -eq "cometbft" -and -not (Test-Path (Join-Path $cometHome "config\genesis.json"))) {
    $production = if ($env:TEON_PRODUCTION) { $env:TEON_PRODUCTION } else { $settings["TEON_PRODUCTION"] }
    if ($production -eq "true") {
        throw "Production startup refused: deploy this validator's generated data\cometbft bundle first."
    }
    $networkId = if ($env:TEON_NETWORK_ID) { $env:TEON_NETWORK_ID } elseif ($settings["TEON_NETWORK_ID"]) { $settings["TEON_NETWORK_ID"] } else { "teon-localnet" }
    & (Join-Path $TeonHome "bin\teonctl.exe") init-local --home $cometHome --network-id $networkId
    if ($LASTEXITCODE -ne 0) {
        throw "teonctl init-local failed"
    }
}

try {
    $appProcess = Start-Process -FilePath (Join-Path $TeonHome "bin\teon-server.exe") -WorkingDirectory $TeonHome -RedirectStandardOutput $AppLog -RedirectStandardError $AppErrorLog -PassThru
    Set-Content -Path $AppPidFile -Value $appProcess.Id -Encoding ASCII

    if ($consensusMode -eq "cometbft") {
        Start-Sleep -Milliseconds 250
        if ($appProcess.HasExited) {
            throw "TEON application exited during startup. See $AppErrorLog"
        }
        $quotedCometHome = '"' + $cometHome + '"'
        $cometProcess = Start-Process -FilePath (Join-Path $TeonHome "bin\cometbft.exe") -ArgumentList @("start", "--home", $quotedCometHome) -WorkingDirectory $TeonHome -RedirectStandardOutput $CometLog -RedirectStandardError $CometErrorLog -PassThru
        Set-Content -Path $CometPidFile -Value $cometProcess.Id -Encoding ASCII
    }

    for ($attempt = 0; $attempt -lt 120; $attempt++) {
        if ($appProcess.HasExited -or ($cometProcess -and $cometProcess.HasExited)) {
            throw "A TEON process exited during startup. Check logs in $DataDir"
        }
        try {
            Invoke-WebRequest -UseBasicParsing -TimeoutSec 1 -Uri "http://127.0.0.1:$port/health/ready" | Out-Null
            Write-Host "TEON node is ready on http://127.0.0.1:$port."
            Write-Host "Application PID: $($appProcess.Id)"
            if ($cometProcess) {
                Write-Host "CometBFT PID: $($cometProcess.Id)"
            }
            Write-Host "Stop: $PSScriptRoot\teon-down.cmd"
            exit 0
        } catch {
            Start-Sleep -Milliseconds 250
        }
    }
    throw "Startup timed out before readiness was confirmed."
} catch {
    if ($cometProcess -and -not $cometProcess.HasExited) {
        Stop-Process -Id $cometProcess.Id -ErrorAction SilentlyContinue
    }
    if ($appProcess -and -not $appProcess.HasExited) {
        Stop-Process -Id $appProcess.Id -ErrorAction SilentlyContinue
    }
    Remove-Item $CometPidFile, $AppPidFile -Force -ErrorAction SilentlyContinue
    throw
}
