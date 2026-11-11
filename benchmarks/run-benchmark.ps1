$ErrorActionPreference = "Stop"

# Ensure k6 is on PATH
$env:Path = [System.Environment]::GetEnvironmentVariable("Path","Machine") + ";" + [System.Environment]::GetEnvironmentVariable("Path","User")
if (-not (Get-Command k6 -ErrorAction SilentlyContinue)) {
    throw "k6 is not found on PATH. Ensure GrafanaLabs.k6 is installed."
}

$RepoRoot = Resolve-Path (Join-Path $PSScriptRoot "..")
$ResultsDir = Join-Path $PSScriptRoot "results"
if (-not (Test-Path $ResultsDir)) {
    New-Item -ItemType Directory -Path $ResultsDir | Out-Null
}

Write-Host "=== 1. Building optimized Go production binary ===" -ForegroundColor Cyan
Push-Location (Join-Path $RepoRoot "backend-go")
go build -ldflags="-s -w" -o server.exe ./cmd/server
$GoBinaryMB = [math]::Round((Get-Item "server.exe").Length / 1MB, 2)
Pop-Location

$NodeModulesMB = [math]::Round(((Get-ChildItem -Path (Join-Path $RepoRoot "backend\node_modules") -Recurse -File | Measure-Object -Property Length -Sum).Sum / 1MB), 2)

Write-Host "=== 2. Generating real JWT token for benchmark user ===" -ForegroundColor Cyan
Push-Location (Join-Path $RepoRoot "backend")
$AuthToken = (node -r dotenv/config -e "import('mongoose').then(async m => { const mongoose = m.default; const jwt = (await import('jsonwebtoken')).default; await mongoose.connect(process.env.MONGODB_URI); const u = await mongoose.connection.collection('users').findOne({username: 'sourish'}); console.log(jwt.sign({ id: u._id.toString(), userId: u._id.toString(), username: u.username, email: u.email, role: u.role || 'user' }, process.env.JWT_SECRET, { expiresIn: '1d' })); process.exit(0); })").Trim()
Pop-Location
if (-not $AuthToken) {
    throw "Failed to generate JWT token."
}

function Run-TargetBenchmark {
    param(
        [string]$TargetName,
        [string]$WorkingDir,
        [string]$Executable,
        [string[]]$Arguments,
        [hashtable]$EnvVars,
        [string]$ProfileMode
    )

    Write-Host "`n=======================================================" -ForegroundColor Yellow
    Write-Host "  BENCHMARKING: $TargetName" -ForegroundColor Yellow
    Write-Host "=======================================================" -ForegroundColor Yellow

    # Apply temporary environment variables for child process
    $savedEnv = @{}
    foreach ($k in $EnvVars.Keys) {
        $savedEnv[$k] = [System.Environment]::GetEnvironmentVariable($k)
        [System.Environment]::SetEnvironmentVariable($k, $EnvVars[$k])
    }

    $logOut = Join-Path $ResultsDir "$TargetName-stdout.log"
    $logErr = Join-Path $ResultsDir "$TargetName-stderr.log"

    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    if ($Arguments -and $Arguments.Count -gt 0) {
        $proc = Start-Process -FilePath $Executable -ArgumentList $Arguments -WorkingDirectory $WorkingDir -RedirectStandardOutput $logOut -RedirectStandardError $logErr -PassThru -WindowStyle Hidden
    } else {
        $proc = Start-Process -FilePath $Executable -WorkingDirectory $WorkingDir -RedirectStandardOutput $logOut -RedirectStandardError $logErr -PassThru -WindowStyle Hidden
    }

    # Wait until ready
    $ready = $false
    for ($i = 0; $i -lt 150; $i++) {
        if ($proc.HasExited) {
            throw "$TargetName exited prematurely! Check $logOut and $logErr"
        }
        try {
            $resp = Invoke-WebRequest -Uri "http://localhost:3001/api/auth/user/sourish" -UseBasicParsing -TimeoutSec 2
            if ($resp.StatusCode -eq 200) {
                $ready = $true
                break
            }
        } catch {
            Start-Sleep -Milliseconds 50
        }
    }
    $sw.Stop()
    if (-not $ready) {
        Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue
        throw "$TargetName did not become ready within timeout."
    }
    $BootTimeMs = $sw.ElapsedMilliseconds

    # Measure idle RAM
    Start-Sleep -Milliseconds 500
    $proc.Refresh()
    $IdleRamMB = [math]::Round($proc.WorkingSet64 / 1MB, 2)
    Write-Host "[$TargetName] Ready in ${BootTimeMs}ms | Idle RAM: ${IdleRamMB} MB" -ForegroundColor Green

    function Run-K6WithRamSampling {
        param([string]$ScriptName, [string]$SuiteName, [string[]]$ExtraEnv)
        $summaryPath = Join-Path $ResultsDir "$TargetName-$SuiteName.json"
        $txtPath = Join-Path $ResultsDir "$TargetName-$SuiteName.txt"
        $scriptPath = Join-Path $PSScriptRoot $ScriptName

        $argList = @("run", "--summary-export=$summaryPath")
        foreach ($ev in $ExtraEnv) {
            $argList += "-e"
            $argList += $ev
        }
        $argList += $scriptPath

        Write-Host "[$TargetName] Running k6 suite: $SuiteName..." -ForegroundColor Cyan
        $k6Proc = Start-Process -FilePath "k6" -ArgumentList $argList -RedirectStandardOutput $txtPath -RedirectStandardError (Join-Path $ResultsDir "$TargetName-$SuiteName-err.txt") -PassThru -WindowStyle Hidden

        $samples = @()
        while (-not $k6Proc.HasExited) {
            $proc.Refresh()
            if (-not $proc.HasExited) {
                $samples += ($proc.WorkingSet64 / 1MB)
            }
            Start-Sleep -Milliseconds 500
        }
        $k6Proc.WaitForExit()
        $peakMB = if ($samples.Count -gt 0) { [math]::Round(($samples | Measure-Object -Maximum).Maximum, 2) } else { $IdleRamMB }
        $avgMB = if ($samples.Count -gt 0) { [math]::Round(($samples | Measure-Object -Average).Average, 2) } else { $IdleRamMB }
        Write-Host "[$TargetName] $SuiteName finished (Exit: $($k6Proc.ExitCode)) | Peak RAM: ${peakMB} MB | Avg RAM: ${avgMB} MB" -ForegroundColor Green
        return @{ PeakMB = $peakMB; AvgMB = $avgMB; SummaryPath = $summaryPath; TxtPath = $txtPath }
    }

    $cpuRes = Run-K6WithRamSampling -ScriptName "k6-runtime-cpu.js" -SuiteName "runtime-cpu" -ExtraEnv @("BASE_URL=http://localhost:3001")
    $apiRes = Run-K6WithRamSampling -ScriptName "k6-api-load.js" -SuiteName "api-load" -ExtraEnv @("BASE_URL=http://localhost:3001", "AUTH_TOKEN=$AuthToken")
    $profRes = Run-K6WithRamSampling -ScriptName "k6-profile-fetch.js" -SuiteName "profile-fetch" -ExtraEnv @("BASE_URL=http://localhost:3001", "AUTH_TOKEN=$AuthToken", "MODE=$ProfileMode")

    Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue

    # Restore env vars
    foreach ($k in $EnvVars.Keys) {
        [System.Environment]::SetEnvironmentVariable($k, $savedEnv[$k])
    }

    return @{
        TargetName = $TargetName
        BootTimeMs = $BootTimeMs
        IdleRamMB  = $IdleRamMB
        RuntimeCpu = $cpuRes
        ApiLoad    = $apiRes
        Profile    = $profRes
    }
}

# Run Node.js Benchmark
$nodeResult = Run-TargetBenchmark `
    -TargetName "node" `
    -WorkingDir (Join-Path $RepoRoot "backend") `
    -Executable "node" `
    -Arguments @("server.js") `
    -EnvVars @{ "NODE_ENV" = "production"; "PORT" = "3001" } `
    -ProfileMode "node"

Write-Host "`nCooling down 3 seconds before starting Go server..." -ForegroundColor Gray
Start-Sleep -Seconds 3

# Run Go Benchmark
$goResult = Run-TargetBenchmark `
    -TargetName "go" `
    -WorkingDir (Join-Path $RepoRoot "backend-go") `
    -Executable (Join-Path $RepoRoot "backend-go\server.exe") `
    -Arguments @() `
    -EnvVars @{ "GIN_MODE" = "release"; "PORT" = "3001" } `
    -ProfileMode "go"

# Helper to safely read k6 summary JSON metrics
function Get-K6Metric {
    param($jsonObj, [string]$metricName, [string]$stat)
    if ($jsonObj.metrics.$metricName) {
        $val = $jsonObj.metrics.$metricName.values.$stat
        if ($null -eq $val) { $val = $jsonObj.metrics.$metricName.$stat }
        return $val
    }
    return 0
}

$nCpuJson = Get-Content $nodeResult.RuntimeCpu.SummaryPath -Raw | ConvertFrom-Json
$gCpuJson = Get-Content $goResult.RuntimeCpu.SummaryPath -Raw | ConvertFrom-Json

$nApiJson = Get-Content $nodeResult.ApiLoad.SummaryPath -Raw | ConvertFrom-Json
$gApiJson = Get-Content $goResult.ApiLoad.SummaryPath -Raw | ConvertFrom-Json

$nProfJson = Get-Content $nodeResult.Profile.SummaryPath -Raw | ConvertFrom-Json
$gProfJson = Get-Content $goResult.Profile.SummaryPath -Raw | ConvertFrom-Json

$summaryObj = @{
    timestamp = (Get-Date).ToString("o")
    system = @{
        os = [System.Environment]::OSVersion.VersionString
        cores = [System.Environment]::ProcessorCount
        goVersion = (go version)
        nodeVersion = (node -v)
        k6Version = (k6 version)
    }
    footprints = @{
        nodeModulesMB = $NodeModulesMB
        goBinaryMB = $GoBinaryMB
    }
    node = @{
        bootTimeMs = $nodeResult.BootTimeMs
        idleRamMB = $nodeResult.IdleRamMB
        cpuPeakRamMB = $nodeResult.RuntimeCpu.PeakMB
        apiPeakRamMB = $nodeResult.ApiLoad.PeakMB
        runtimeCpu = $nCpuJson.metrics
        apiLoad = $nApiJson.metrics
        profileFetch = $nProfJson.metrics
    }
    go = @{
        bootTimeMs = $goResult.BootTimeMs
        idleRamMB = $goResult.IdleRamMB
        cpuPeakRamMB = $goResult.RuntimeCpu.PeakMB
        apiPeakRamMB = $goResult.ApiLoad.PeakMB
        runtimeCpu = $gCpuJson.metrics
        apiLoad = $gApiJson.metrics
        profileFetch = $gProfJson.metrics
    }
}

$summaryJsonPath = Join-Path $ResultsDir "comparison-summary.json"
$summaryObj | ConvertTo-Json -Depth 8 | Set-Content $summaryJsonPath -Encoding UTF8

Write-Host "`nBenchmark complete! Raw results saved to $ResultsDir" -ForegroundColor Green
