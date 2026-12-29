# Only for fresh, disposable GitHub-hosted Windows machines.
$ErrorActionPreference = 'Stop'
if (!$IsWindows -or $env:GITHUB_ACTIONS -ne 'true' -or $env:AUTOCLASH_RUNNER -ne 'github-hosted' -or
    $env:GITHUB_EVENT_NAME -ne 'workflow_dispatch' -or $env:GITHUB_REPOSITORY -ne 'aoeng/AutoClash' -or
    $env:GITHUB_REF -ne 'refs/heads/main' -or $env:AUTOCLASH_IDLE_MINUTES -notin '1','180') {
    throw 'Requires the isolated AutoClash standby job'
}
$principal = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (!$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'Runner must be elevated' }
$work = Join-Path $env:RUNNER_TEMP 'idle-client'
$install = Join-Path $work 'client'
$setup = Join-Path $install 'install-tun-service.ps1'
$report = Join-Path $env:RUNNER_TEMP 'idle'
$minutes = [int]$env:AUTOCLASH_IDLE_MINUTES
$proxyKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings'
function Get-ProxyState {
    Get-ItemProperty -LiteralPath $proxyKey | Select-Object ProxyEnable,ProxyServer,ProxyOverride,AutoConfigURL | ConvertTo-Json -Compress
}
$before = Get-ProxyState
$prefs = $before | ConvertFrom-Json
if ($prefs.ProxyEnable -or $prefs.AutoConfigURL -or (Test-Path -LiteralPath $work) -or
    (Test-Path -LiteralPath "$env:LOCALAPPDATA/Programs/AutoClash") -or
    (Test-Path -LiteralPath 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\AutoClash.Client.Windows_is1') -or
    (Test-Path -LiteralPath "$env:LOCALAPPDATA/AutoClash") -or (Test-Path -LiteralPath "$env:ProgramFiles/AutoClash Tun") -or
    (Get-Service AutoClashTun -ErrorAction SilentlyContinue) -or
    (Get-Process autoclash,mihomo,autoclash-proxy -ErrorAction SilentlyContinue)) { throw 'Not a clean runner' }
$bundle = @(Get-ChildItem -LiteralPath "$env:RUNNER_TEMP/candidate" -Filter '*-windows-x64.exe' -File)
if ($bundle.Count -ne 1) { throw 'Expected one Windows installer' }
$installer = $bundle[0]
$hash = (Get-FileHash -LiteralPath $installer.FullName -Algorithm SHA256).Hash
if ((Get-Content -LiteralPath "$($installer.FullName).sha256" -Raw).Trim() -ne "$hash  $($installer.Name)") {
    throw 'Installer digest mismatch'
}
New-Item -ItemType Directory -Path $work,$report | Out-Null
$metrics = [ordered]@{minutes=$minutes; samples=0}
function Invoke-IdleInstaller([string]$Path, [string]$Extra = '') {
    $process = Start-Process -FilePath $Path -WindowStyle Hidden -PassThru -ArgumentList "/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /SP- $Extra"
    if (!$process.WaitForExit(90000)) {
        $process.Kill($true)
        throw 'Installer timed out'
    }
    if ($process.ExitCode) { throw 'Setup failed' }
}
function Write-IdleSample([long]$Milliseconds) {
    if ($app.HasExited -or $service.HasExited -or (Get-Process mihomo -ErrorAction SilentlyContinue) -or
        (Get-ProxyState) -ne $before) { throw 'Unexpected process or proxy state during standby' }
    foreach ($process in @($app,$service)) {
        $process.Refresh()
        [pscustomobject]@{
            elapsed_ms = $Milliseconds
            process = $process.ProcessName
            private_mib = [math]::Round($process.PrivateMemorySize64 / 1MB, 2)
            working_mib = [math]::Round($process.WorkingSet64 / 1MB, 2)
            handles = $process.HandleCount
            threads = $process.Threads.Count
            cpu_seconds = $process.TotalProcessorTime.TotalSeconds
        } | Export-Csv "$report/windows.csv" -Append -NoTypeInformation
    }
    $metrics.samples++
    if ($metrics.samples -eq 1 -or $metrics.samples % 30 -eq 0) {
        Write-Host "Standby verified at $Milliseconds ms, $($metrics.samples) samples"
    }
}
function Invoke-IdleCheck([string]$TestName) {
    $check = @{started=$false; passed=$false}
    $pattern = '^' + $TestName + '$'
    Push-Location "$PSScriptRoot/../apps/desktop"
    try {
        # Stream test2json events so samples are taken while Wintun is idle.
        # Use the explicit per-test result, never the package exit code alone.
        & go test -json -count=1 '-timeout=190m' -run $pattern ./cmd/autoclash-proxy | ForEach-Object {
            $eventData = ConvertFrom-Json -InputObject $_
            if ($eventData.Test -eq $TestName) {
                if ($eventData.Action -eq 'run') { $check.started = $true }
                if ($eventData.Action -eq 'pass') { $check.passed = $true }
                if ($eventData.Action -in 'run','skip','pass','fail') {
                    Write-Host "$TestName $($eventData.Action)"
                }
                if ($eventData.Action -eq 'output') {
                    $line = $eventData.Output.Trim()
                    if ($line -match '^idle_sample ([0-9]+)$') { Write-IdleSample ([long]$Matches[1]) }
                    elseif ($line -match '^metric ([a-z_]+) ([0-9]+)$') {
                        $metrics[$Matches[1]] = [long]$Matches[2]
                        Write-Host $Matches[0]
                    }
                    elseif ($line -match 'idle_standby_windows_test.go:[0-9]+: [a-zA-Z0-9 -]+$') { Write-Host $Matches[0] }
                }
            }
        }
        if ($LASTEXITCODE -or !$check.started -or !$check.passed) {
            throw "Incomplete $TestName (exit=$LASTEXITCODE, started=$($check.started), passed=$($check.passed))"
        }
    } finally { Pop-Location }
}

$passed = $false
$app = $null
try {
    Invoke-IdleInstaller $installer.FullName ('/DIR="' + $install + '"')
    & $setup | Out-Null
    $serviceId = (Get-CimInstance Win32_Service -Filter "Name='AutoClashTun'").ProcessId
    if (!$serviceId) { throw 'Service is not running' }
    $service = Get-Process -Id $serviceId
    Invoke-IdleCheck 'TestHostedIdleReleased'
    # No existing settings: TUN mode, automatic connection off, no enabled sources.
    $app = Start-Process -FilePath "$install/autoclash.exe" -WorkingDirectory $install -WindowStyle Hidden -PassThru
    Invoke-IdleCheck 'TestHostedIdleStandby'
    if ($app.HasExited -or $service.HasExited -or $metrics.idle_ms -lt $minutes * 60000 -or
        $metrics.samples -lt $minutes * 5) { throw 'Insufficient uninterrupted standby time' }
    # Close the UI abruptly to exercise owner loss without a graceful shutdown command.
    $app.Kill()
    if (!$app.WaitForExit(10000)) { throw 'Client still running' }
    Invoke-IdleCheck 'TestHostedIdleOwnerExit'
    if ($service.HasExited -or (Get-Process mihomo -ErrorAction SilentlyContinue) -or
        (Get-ProxyState) -ne $before) { throw 'Unexpected owner exit state' }
    $app = Start-Process -FilePath "$install/autoclash.exe" -WorkingDirectory $install -WindowStyle Hidden -PassThru
    Invoke-IdleCheck 'TestHostedIdleReopen'
    if ($app.HasExited) { throw 'Restarted UI exited early' }
    $app.Kill()
    if (!$app.WaitForExit(10000)) { throw 'Restarted client still running' }
    Invoke-IdleCheck 'TestHostedIdleReopenExit'
    if ($service.HasExited -or (Get-Process mihomo -ErrorAction SilentlyContinue) -or
        (Get-ProxyState) -ne $before) { throw 'Unexpected final network or process state' }
    $metrics.owner_exit_cleanup = 1
    $data = Import-Csv "$report/windows.csv"
    foreach ($name in 'autoclash','autoclash-proxy') {
        $samples = @($data | Where-Object process -EQ $name)
        if ($samples.Count -ne $metrics.samples) { throw 'Sample mismatch' }
        $window = [math]::Min(90, [int][math]::Floor($samples.Count / 4))
        $early = $samples[$window..(2 * $window - 1)]
        $late = $samples[(-$window)..-1]
        foreach ($key in 'private_mib','working_mib','handles','threads') {
            $delta = ($late | Measure-Object $key -Average).Average - ($early | Measure-Object $key -Average).Average
            $metrics["${name}_steady_delta_$key"] = [math]::Round($delta, 2)
        }
        $cpu = [double]$samples[-1].cpu_seconds - [double]$samples[0].cpu_seconds
        $metrics["${name}_cpu_seconds"] = [math]::Round($cpu, 2)
    }
    $passed = $true
} finally {
    $clean = $false
    try {
        if ($app -and !$app.HasExited) { $app.Kill(); [void]$app.WaitForExit(10000) }
        if (Get-Service AutoClashTun -ErrorAction SilentlyContinue) { & $setup -Uninstall | Out-Null }
        if (Test-Path -LiteralPath "$install/unins000.exe") { Invoke-IdleInstaller "$install/unins000.exe" }
        if ((Get-Service AutoClashTun -ErrorAction SilentlyContinue) -or (Test-Path -LiteralPath "$install/autoclash.exe") -or
            (Get-ProxyState) -ne $before) { throw 'Clean-up incomplete' }
        $clean = $true
    } finally {
        $status = if ($passed -and $clean) { 'PASS' } else { 'FAIL' }
        [ordered]@{commit=$env:GITHUB_SHA; installer_sha256=$hash; status=$status; metrics=$metrics} |
            ConvertTo-Json -Depth 4 | Set-Content "$report/windows.json"
        @(
            "### Windows idle standby ($minutes min) — $status"
            '| Metric | Observed |'
            '| --- | ---: |'
            foreach ($key in $metrics.Keys) { "| $key | $($metrics[$key]) |" }
        ) | Add-Content $env:GITHUB_STEP_SUMMARY
    }
}
