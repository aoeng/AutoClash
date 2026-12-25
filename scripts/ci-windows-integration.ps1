# Disposable GitHub-hosted Windows runner only. Never target a developer host.
$ErrorActionPreference = 'Stop'
if (!$IsWindows -or $env:GITHUB_ACTIONS -ne 'true' -or $env:AUTOCLASH_RUNNER -ne 'github-hosted' -or
    $env:GITHUB_REF -ne 'refs/heads/main' -or $env:GITHUB_REPOSITORY -ne 'aoeng/AutoClash') {
    throw 'Requires the isolated AutoClash main-branch Windows Actions job.'
}
$principal = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (!$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'Runner must be elevated.' }
$work = Join-Path $env:RUNNER_TEMP 'isolated-client'
$report = Join-Path $env:RUNNER_TEMP 'integration'
$install = Join-Path $work 'client'
$setup = Join-Path $install 'install-tun-service.ps1'
$installer = @(Get-ChildItem -LiteralPath "$env:RUNNER_TEMP/candidate" -Filter '*-windows-x64.exe' -File)
if ($installer.Count -ne 1) { throw 'Expected one Windows installer' }
$installer = $installer[0]
$hash = (Get-FileHash -LiteralPath $installer.FullName -Algorithm SHA256).Hash
if ((Get-Content -LiteralPath "$($installer.FullName).sha256" -Raw).Trim() -ne "$hash  $($installer.Name)") {
    throw 'Installer digest mismatch'
}
if ((Test-Path -LiteralPath $work) -or (Test-Path -LiteralPath "$env:LOCALAPPDATA/AutoClash") -or
    (Test-Path -LiteralPath "$env:ProgramFiles/AutoClash Tun") -or
    (Get-Service AutoClashTun -ErrorAction SilentlyContinue) -or
    (Get-Process autoclash,mihomo,autoclash-proxy -ErrorAction SilentlyContinue)) {
    throw 'Refusing to use an existing installation or profile'
}
New-Item -ItemType Directory -Path $work,$report -Force | Out-Null
$cases = [Collections.Generic.List[object]]::new()
$metrics = [ordered]@{}
$proxyKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings'
function Get-ProxySnapshot {
    Get-ItemProperty -LiteralPath $proxyKey | Select-Object ProxyEnable,ProxyServer,ProxyOverride,AutoConfigURL | ConvertTo-Json -Compress
}
$before = Get-ProxySnapshot
function Invoke-Scenario([string]$Name, [scriptblock]$Test) {
    $clock = [Diagnostics.Stopwatch]::StartNew()
    $status = 'PASS'
    try {
        & $Test
    } catch {
        $status = 'FAIL'
        # Keep test fixtures, connection strings and runner paths out of artifacts.
        Write-Host "::error::$Name failed at script line $($_.InvocationInfo.ScriptLineNumber) ($($_.Exception.GetType().Name))"
    }
    $cases.Add([ordered]@{scenario=$Name; status=$status; ms=$clock.ElapsedMilliseconds})
    Write-Host "$status $Name"
}
function Invoke-Setup([string]$Path, [string]$Extra = '') {
    $process = Start-Process -FilePath $Path -WindowStyle Hidden -PassThru -ArgumentList "/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /SP- $Extra"
    if (!$process.WaitForExit(90000)) {
        $process.Kill($true)
        throw 'Installer timed out'
    }
    if ($process.ExitCode -ne 0) { throw "Setup exit $($process.ExitCode)" }
}
function Invoke-CheckedTests([string]$Package, [string[]]$Names) {
    $pattern = '^(' + ($Names -join '|') + ')$'
    $lines = @(& go test -count=1 -timeout=100s -v -run $pattern $Package 2>&1)
    $code = $LASTEXITCODE
    foreach ($line in $lines) {
        if ($line -match 'metric ([a-z0-9_]+) ([0-9]+)$') { $metrics[$Matches[1]] = [long]$Matches[2] }
        if ($line -match '^\s*([a-z_]+_test\.go:[0-9]+):') { Write-Host $Matches[1] }
        if ($line -match '^--- (FAIL|SKIP|PASS): Test\w+') { Write-Host $Matches[0] }
    }
    foreach ($name in $Names) {
        if (!($lines -match "^--- PASS: $name ")) { throw "Missing pass for $name" }
    }
    if ($code) { throw 'Go integration failed' }
}
$serviceOwned = $false
Push-Location "$PSScriptRoot/../apps/desktop"
try {
    Invoke-Scenario 'Controlled HTTPS subscription, deduplication, 503 and recovery' {
        Invoke-CheckedTests './internal/subscription' @('TestControlledHTTPSRefresh')
    }
    Invoke-Scenario 'Cold scan, cache, network change, retry and rollback' {
        Invoke-CheckedTests './cmd/autoclash-proxy' @(
            'TestFirstScanDropsUnfinishedProbes','TestFirstScanBudgetAndCachedBypass','TestRecoveryBridge',
            'TestFastRecoveryRequiresVerifiedAlternative','TestBackgroundChallengerRespectsManualSelectionAndHold',
            'TestWaitForStableRouteAndCancel','TestResumeInvalidatesPreviousSession','TestRuleRollbackRequiresConfirmation'
        )
    }
    Invoke-Scenario 'Clean installation and same-version reinstall' {
        foreach ($attempt in 1,2) {
            Invoke-Setup $installer.FullName ('/DIR="' + $install + '"')
            foreach ($file in 'autoclash.exe','autoclash-proxy.exe','mihomo.exe','wintun.dll','unins000.exe') {
                if (!(Test-Path -LiteralPath (Join-Path $install $file))) { throw 'Missing installation payload' }
            }
        }
    }
    Invoke-Scenario 'Installed Flutter client startup and idle sample' {
        $clock = [Diagnostics.Stopwatch]::StartNew()
        $app = Start-Process -FilePath "$install/autoclash.exe" -WorkingDirectory $install -WindowStyle Hidden -PassThru
        try {
            if (!$app.WaitForInputIdle(30000) -or $app.HasExited) { throw 'No GUI message loop' }
            $metrics.gui_input_idle_ms = $clock.ElapsedMilliseconds
            Start-Sleep -Seconds 4
            $app.Refresh()
            $cpu = $app.TotalProcessorTime.TotalMilliseconds
            $sample = [Diagnostics.Stopwatch]::StartNew()
            Start-Sleep -Seconds 10
            $app.Refresh()
            if ($app.HasExited -or !$app.Responding) { throw 'Application not responding' }
            $metrics.ui_idle_cpu_pct = [math]::Round(100 * ($app.TotalProcessorTime.TotalMilliseconds - $cpu) / $sample.Elapsed.TotalMilliseconds / [Environment]::ProcessorCount, 2)
            $metrics.ui_working_set_mib = [math]::Round($app.WorkingSet64 / 1MB, 1)
            $metrics.ui_private_mib = [math]::Round($app.PrivateMemorySize64 / 1MB, 1)
            if ((Get-ProxySnapshot) -ne $before) { throw 'Unexpected system proxy on first launch' }
        } finally {
            if (!$app.HasExited) { $app.Kill($true); $app.WaitForExit() }
        }
    }
    $env:AUTOCLASH_SMOKE_ENGINE = Join-Path $install 'mihomo.exe'
    Invoke-Scenario 'Mihomo direct, proxy, game, download and primary failure' {
        Invoke-CheckedTests './cmd/autoclash-proxy' @('TestMihomoRoutingSmoke')
    }
    Invoke-Scenario 'Windows system proxy, HTTPS, stop and engine crash' {
        Invoke-CheckedTests './cmd/autoclash-proxy' @('TestWindowsSystemProxySmoke')
    }
    $env:AUTOCLASH_SMOKE_ENGINE = ''
    $serviceOwned = $true
    Invoke-Scenario 'Service install, handshake and service upgrade' {
        & $setup | Out-Null
        & $setup | Out-Null
    }
    Invoke-Scenario 'Wintun, DNS, stop, reconnect and pipe disconnect' {
        if ((Get-Service AutoClashTun).Status -ne 'Running') { throw 'Service not running' }
        $env:AUTOCLASH_SMOKE_TUN = '1'
        Invoke-CheckedTests './cmd/autoclash-proxy' @('TestInstalledTunServiceSmoke')
    }
} finally {
    $env:AUTOCLASH_SMOKE_TUN = ''
    $env:AUTOCLASH_SMOKE_ENGINE = ''
    Pop-Location
    Invoke-Scenario 'Remove runner service and confirm network cleanup' {
        if ($serviceOwned -and (Get-Service AutoClashTun -ErrorAction SilentlyContinue)) {
            & $setup -Uninstall | Out-Null
        }
        if ((Get-Service AutoClashTun -ErrorAction SilentlyContinue) -or (Get-ProxySnapshot) -ne $before) {
            throw 'Proxy or service not restored'
        }
    }
    Invoke-Scenario 'Uninstall application' {
        Invoke-Setup "$install/unins000.exe"
        if (Test-Path -LiteralPath "$install/autoclash.exe") { throw 'Application still present' }
    }
    [ordered]@{commit=$env:GITHUB_SHA; installer_sha256=$hash; cases=$cases; metrics=$metrics} |
        ConvertTo-Json -Depth 5 | Set-Content "$report/windows.json" -Encoding utf8
    $rows = @(
        '### AutoClash Windows integration'
        ''
        '| Scenario | Result | Wall time (ms) |'
        '| --- | --- | ---: |'
        foreach ($case in $cases) { "| $($case.scenario) | $($case.status) | $($case.ms) |" }
        ''
        '| Measurement | Value |'
        '| --- | ---: |'
        foreach ($key in $metrics.Keys) { "| $key | $($metrics[$key]) |" }
        ''
        'Synthetic inputs. Idle CPU is normalized to the runner over 10 seconds. No public proxy services.'
    )
    $rows | Set-Content "$report/windows.md" -Encoding utf8
    $rows | Add-Content $env:GITHUB_STEP_SUMMARY -Encoding utf8
    $rows | Write-Host
}
if ($cases.status -contains 'FAIL') { throw 'Check the Windows integration report' }
