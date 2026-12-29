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
$minutes = [int]$env:AUTOCLASH_SOAK_MINUTES
if ($minutes -ne 0 -and ($minutes -lt 10 -or $minutes -gt 180)) { throw 'Invalid soak duration' }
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
        $source = Split-Path -Leaf $_.InvocationInfo.ScriptName
        $base = $_.Exception.GetBaseException()
        $code = $base.HResult -band 0xffff
        Write-Host "::error::$Name failed in ${source}:$($_.InvocationInfo.ScriptLineNumber) ($($base.GetType().Name), code $code)"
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
    $timeout = if ($Names -contains 'TestInstalledTunServiceSmoke') { $minutes * 60 + 100 } else { 100 }
    $lines = @(& go test -count=1 "-timeout=${timeout}s" -v -run $pattern $Package 2>&1)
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
    if ($Names -contains 'TestInstalledTunServiceSmoke') {
        $cycles = @('tun_reconnect','tun_reconnect_2','tun_reconnect_3','tun_reconnect_4','tun_reconnect_5')
        foreach ($label in ($cycles + @('tun_ready','tun_recovery_service'))) {
            foreach ($stage in 'ms','control_ms','enable_ms','routes_ms') {
                if (!$metrics.Contains("${label}_$stage")) { throw "Missing TUN metric for $label" }
            }
        }
        $ordered = @($cycles | ForEach-Object { $metrics["${_}_ms"] } | Sort-Object)
        $metrics.tun_reconnect_median_ms = $ordered[2]
        $metrics.tun_reconnect_max_ms = $ordered[4]
    }
}
$serviceOwned = $false
Push-Location "$PSScriptRoot/../apps/desktop"
try {
    Invoke-Scenario 'Controlled HTTPS subscription, deduplication, 503 and recovery' {
        Invoke-CheckedTests './internal/subscription' @('TestControlledHTTPSRefresh')
    }
    Invoke-Scenario 'Stalled HTTPS refresh, snapshot retention, backoff and recovery' {
        Invoke-CheckedTests './cmd/autoclash-proxy' @('TestWeakSubscriptionRecovery','TestSourceBackoffAndQuality')
    }
    Invoke-Scenario 'Cold scan, cache, network change, retry and rollback' {
        Invoke-CheckedTests './cmd/autoclash-proxy' @(
            'TestFirstScanDropsUnfinishedProbes','TestFirstScanBudgetAndCachedBypass','TestRecoveryBridge',
            'TestFastRecoveryRequiresVerifiedAlternative','TestBackgroundChallengerRespectsManualSelectionAndHold',
            'TestWaitForStableRouteAndCancel','TestResumeInvalidatesPreviousSession','TestRuleRollbackRequiresConfirmation',
            'TestWakeInvalidatesPendingMeasurements'
        )
    }
    Invoke-Scenario 'Quick cache recovery, pending DNS and zero-route rescue' {
        Invoke-CheckedTests './cmd/autoclash-proxy' @(
            'TestQuickRecoveryKeepsFullInventoryAndRespectsPolicy','TestQuickRecoveryRejectsStaleOrInvalidSelections',
            'TestOfflineRefreshPreservesOnlyHealthyLiveChoices','TestQuickRecoveryCancelsSlowBackups',
            'TestQuickRecoveryUsesPinnedBackupWhenPrimaryStalls',
            'TestFirstWaveDefersUnresolvedWithoutFailure','TestRescueUsesNewNodesAndStopsOnConnect'
        )
    }
    Invoke-Scenario 'Priority review during a 20k backlog, refresh and deferred game reload' {
        Invoke-CheckedTests './cmd/autoclash-proxy' @(
            'TestStandbySourceDiversityPreservesTopRank','TestReviewPreemptsManualSweepDuringDeferredReload',
            'TestVerifiedStandbyCancelsUnneededChecks','TestRefreshPreservesInFlightReview',
            'TestPreemptionDetachesBufferedBackgroundAndRespectsCancel','TestPreemptedSweepRetainsOnlyDownloadsAndCommittedWork',
            'TestSelectorFailoverKeepsGameAndManualChoice','TestShortlistReservationsWithBacklogAndManualProgress',
            'TestUpkeepDefersHeavyProbes'
        )
    }
    Invoke-Scenario 'Dual HTTPS targets, adaptive timeouts, inconclusive samples and stable ranking' {
        Invoke-CheckedTests './cmd/autoclash-proxy' @(
            'TestVerifyHTTPSFallbackKeepsNamedOutbound','TestVerifyTargetsOneBudgetAndCancellation',
            'TestInconclusiveSampleRecheckedOnlyOnce','TestStabilityScoreUsesOnlyRecentEvidence',
            'TestStabilityRankingUsesLiveHistoryWithoutOverridingGroupPolicy','TestStabilityImprovementRequiresMargin'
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
        # Measure both the default surface and the previous window dimensions.
        # A hidden process may have no MainWindowHandle on a hosted runner.
        Add-Type -Namespace AutoClashCI -Name Window -MemberDefinition @'
            [System.Runtime.InteropServices.DllImport("user32.dll", CharSet = System.Runtime.InteropServices.CharSet.Unicode)]
            static extern IntPtr FindWindow(string cls, string title);
            [System.Runtime.InteropServices.DllImport("user32.dll")]
            static extern uint GetWindowThreadProcessId(IntPtr window, out uint pid);
            [System.Runtime.InteropServices.DllImport("user32.dll")]
            static extern bool SetWindowPos(IntPtr window, IntPtr after, int x, int y, int w, int h, uint flags);
            [System.Runtime.InteropServices.DllImport("user32.dll")]
            static extern bool GetWindowRect(IntPtr window, out Rect rect);
            [System.Runtime.InteropServices.StructLayout(System.Runtime.InteropServices.LayoutKind.Sequential)]
            struct Rect { public int left, top, right, bottom; }
            public static bool Size(int expected, bool expand) {
                IntPtr window = FindWindow("FLUTTER_RUNNER_WIN32_WINDOW", "AutoClash");
                if (window == IntPtr.Zero || GetWindowThreadProcessId(window, out uint owner) == 0 ||
                    owner != (uint)expected) return false;
                if (expand) return SetWindowPos(window, IntPtr.Zero, 0, 0, 1280, 720, 0x16);
                return GetWindowRect(window, out Rect rect) && rect.right - rect.left == 1280 &&
                    rect.bottom - rect.top == 720;
            }
'@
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
            if ([AutoClashCI.Window]::Size($app.Id, $true)) {
                Start-Sleep -Seconds 4
                $app.Refresh()
                if ($app.HasExited -or !$app.Responding) { throw 'Application exited after resize' }
                if ([AutoClashCI.Window]::Size($app.Id, $false)) {
                    $metrics.ui_resized_working_set_mib = [math]::Round($app.WorkingSet64 / 1MB, 1)
                    $metrics.ui_resized_private_mib = [math]::Round($app.PrivateMemorySize64 / 1MB, 1)
                }
            }
            if ((Get-ProxySnapshot) -ne $before) { throw 'Unexpected system proxy on first launch' }
            # Explorer may be absent on a hosted runner. Only record a tray
            # sample if the same process actually hides and remains alive.
            $metrics.tray_sample_available = 0
            $metrics.ui_window_visible = [int]($app.MainWindowHandle -ne [IntPtr]::Zero)
            if ($app.CloseMainWindow()) {
                Start-Sleep -Seconds 6
                $app.Refresh()
                if (!$app.HasExited -and $app.MainWindowHandle -eq [IntPtr]::Zero) {
                    $metrics.tray_sample_available = 1
                    $metrics.tray_working_set_mib = [math]::Round($app.WorkingSet64 / 1MB, 1)
                    $metrics.tray_private_mib = [math]::Round($app.PrivateMemorySize64 / 1MB, 1)
                }
            }
        } finally {
            if (!$app.HasExited) { $app.Kill($true); $app.WaitForExit() }
        }
    }
    $env:AUTOCLASH_SMOKE_ENGINE = Join-Path $install 'mihomo.exe'
    Invoke-Scenario 'Mihomo direct, proxy, game, download and primary failure' {
        Invoke-CheckedTests './cmd/autoclash-proxy' @('TestMihomoRoutingSmoke')
    }
    Invoke-Scenario 'Game UDP selector, delayed datagrams, jitter, loss, outage and recovery' {
        Invoke-CheckedTests './cmd/autoclash-proxy' @(
            'TestGameUDPWeakLink','TestGameGroupRequiresRecentStableUDP','TestProbeSTUNControl',
            'TestUDPShortlistPrioritiesAndBudget','TestValidSTUNResponseFramingAndIdentity','TestExchangeSTUNDiscardsUnrelatedReplies'
        )
    }
    Invoke-Scenario 'Windows system proxy, HTTPS, stop and engine crash' {
        Invoke-CheckedTests './cmd/autoclash-proxy' @('TestWindowsSystemProxySmoke')
    }
    $env:AUTOCLASH_SMOKE_ENGINE = ''
    $serviceOwned = $true
    Invoke-Scenario 'Service installation and handshake' {
        & $setup | Out-Null
    }
    Invoke-Scenario 'Immediate service upgrade and handshake' {
        & $setup | Out-Null
    }
    Invoke-Scenario 'Service upgrade with a delayed file release' {
        # A reader allows the initial backup but prevents overwriting until
        # 600 ms after the service stops. Only touch the VM's installed copy.
        $ready = [Threading.ManualResetEventSlim]::new()
        $path = Join-Path $env:ProgramFiles 'AutoClash Tun/Wintun-LICENSE.txt'
        $reader = Start-ThreadJob -ArgumentList $path,$ready -ScriptBlock {
            param($Path, $Ready)
            $ErrorActionPreference = 'Stop'
            $stream = [IO.File]::Open($Path, 'Open', 'Read', 'Read')
            try {
                $service = Get-Service AutoClashTun
                if ($service.Status -ne 'Running') { throw 'Service is not ready' }
                $Ready.Set()
                $service.WaitForStatus('Stopped', [TimeSpan]::FromSeconds(12))
                Start-Sleep -Milliseconds 600
            } finally {
                $stream.Dispose()
            }
        }
        try {
            if (!$ready.Wait(5000)) { throw 'Could not prepare shared file' }
            & $setup | Out-Null
            Wait-Job $reader -Timeout 15 | Out-Null
            if ($reader.State -ne 'Completed') { throw 'Upgrade did not stop service under lock' }
            if ((Get-Service AutoClashTun).Status -ne 'Running') { throw 'Service did not restart' }
        } finally {
            Remove-Job -Job $reader -Force
            $ready.Dispose()
        }
    }
    Invoke-Scenario 'Busy service file times out and restores original service' {
        $path = Join-Path $env:ProgramFiles 'AutoClash Tun/Wintun-LICENSE.txt'
        $stream = [IO.File]::Open($path, 'Open', 'Read', 'Read')
        $blocked = $false
        try {
            try { & $setup | Out-Null } catch {
                if (($_.Exception.GetBaseException().HResult -band 0xffff) -ne 32) { throw }
                $blocked = $true
            }
        } finally {
            $stream.Dispose()
        }
        if (!$blocked -or (Get-Service AutoClashTun).Status -ne 'Running') { throw 'Busy-file rollback failed' }
    }
    Invoke-Scenario 'Wintun, DNS, GitHub HTTPS, stop, reconnect and pipe disconnect' {
        if ((Get-Service AutoClashTun).Status -ne 'Running') { throw 'Service not running' }
        $env:AUTOCLASH_SMOKE_TUN = '1'
        $env:AUTOCLASH_SMOKE_TUN_URL = "https://raw.githubusercontent.com/aoeng/AutoClash/$env:GITHUB_SHA/README.md"
        if (!$minutes) {
            Invoke-CheckedTests './cmd/autoclash-proxy' @('TestInstalledTunServiceSmoke')
            return
        }
        $app = Start-Process -FilePath "$install/autoclash.exe" -WorkingDirectory $install -WindowStyle Hidden -PassThru
        $sampler = $null
        try {
            $sampler = Start-ThreadJob -ArgumentList $app.Id,$report -ScriptBlock {
                param($AppId, $ReportDir)
                $ErrorActionPreference = 'Stop'
                $clock = [Diagnostics.Stopwatch]::StartNew()
                while ($clock.Elapsed.TotalSeconds -lt [int]$env:AUTOCLASH_SOAK_MINUTES * 60 - 10) {
                    Start-Sleep -Seconds 10
                    $ui = Get-Process -Id $AppId
                    $engine = @(Get-Process -Name mihomo -ErrorAction SilentlyContinue)
                    if (!$engine.Count) { continue }
                    $service = Get-Process -Name autoclash-proxy | Where-Object Path -Like '*\AutoClash Tun\autoclash-proxy.exe'
                    foreach ($process in @($ui,$service,$engine[0])) {
                        [pscustomobject]@{
                            seconds = [int]$clock.Elapsed.TotalSeconds
                            process = $process.ProcessName
                            pid = $process.Id
                            private_mib = [math]::Round($process.PrivateMemorySize64 / 1MB, 2)
                            working_mib = [math]::Round($process.WorkingSet64 / 1MB, 2)
                            handles = $process.HandleCount
                            threads = $process.Threads.Count
                            cpu_seconds = $process.CPU
                        } | Export-Csv "$ReportDir/windows.csv" -Append -NoTypeInformation
                    }
                }
            }
            Invoke-CheckedTests './cmd/autoclash-proxy' @('TestInstalledTunServiceSmoke')
            if ($app.HasExited -or !$app.Responding -or $sampler.State -notin 'Running','Completed') { throw 'Endurance observer stopped' }
        } finally {
            if ($sampler) { Remove-Job -Job $sampler -Force }
            if (!$app.HasExited) { $app.Kill($true); $app.WaitForExit() }
        }
        foreach ($name in 'autoclash','autoclash-proxy','mihomo') {
            $samples = @(Import-Csv "$report/windows.csv" | Where-Object process -EQ $name)
            if ($samples.Count -lt $minutes * 5 -or @($samples.pid | Select-Object -Unique).Count -ne 1) {
                throw 'Missing samples or process restarted during endurance test'
            }
            $metrics["${name}_samples"] = $samples.Count
            $metrics["${name}_private_growth_mib"] = [math]::Round([double]$samples[-1].private_mib - [double]$samples[0].private_mib, 2)
            $metrics["${name}_handle_delta"] = [int]$samples[-1].handles - [int]$samples[0].handles
            $metrics["${name}_thread_delta"] = [int]$samples[-1].threads - [int]$samples[0].threads
            # Compare equal windows after warm-up rather than just two points.
            $window = [math]::Min(90, [int][math]::Floor($samples.Count / 4))
            $early = $samples[$window..(2 * $window - 1)]
            $late = $samples[(-$window)..-1]
            foreach ($key in 'private_mib','working_mib','handles','threads') {
                $difference = ($late | Measure-Object $key -Average).Average - ($early | Measure-Object $key -Average).Average
                $metrics["${name}_steady_delta_$key"] = [math]::Round($difference, 2)
            }
        }
    }
    Invoke-Scenario 'Wake on the same uplink with active Wintun, DNS and final release' {
        $env:AUTOCLASH_SMOKE_ENGINE = Join-Path $install 'mihomo.exe'
        Invoke-CheckedTests './cmd/autoclash-proxy' @('TestHostedSameUplinkWake')
    }
} finally {
    $env:AUTOCLASH_SMOKE_TUN = ''
    $env:AUTOCLASH_SMOKE_TUN_URL = ''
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
        'A zero tray_sample_available means no tray sample. It does not represent zero memory.'
    )
    $rows | Set-Content "$report/windows.md" -Encoding utf8
    $rows | Add-Content $env:GITHUB_STEP_SUMMARY -Encoding utf8
    $rows | Write-Host
}
if ($cases.status -contains 'FAIL') { throw 'Check the Windows integration report' }
