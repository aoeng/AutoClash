[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$helper = Join-Path $PSScriptRoot 'autoclash-proxy.exe'
if (!(Test-Path -LiteralPath $helper)) {
    throw 'Run scripts/build-windows.ps1 -RuntimeOnly, then run the copy in artifacts/windows/runtime.'
}
$catalog = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'source-catalog.json') -Raw -Encoding UTF8 |
    ConvertFrom-Json
Write-Host '0. Direct only'
Write-Host 'M. Enter a custom HTTPS subscription'
for ($index = 0; $index -lt $catalog.sources.Count; $index++) {
    Write-Host "$($index + 1). $($catalog.sources[$index].name)"
}
$choice = Read-Host 'Select a source to enable'
$sources = @()
$sourceNumber = 0
if ($choice -eq 'M') {
    $secretInput = Read-Host 'HTTPS subscription URL' -AsSecureString
    $credential = [pscredential]::new('subscription', $secretInput)
    $sources += @{ id = 'manual'; url = $credential.GetNetworkCredential().Password }
} elseif ([int]::TryParse($choice, [ref] $sourceNumber) -and $sourceNumber -gt 0 -and $sourceNumber -le $catalog.sources.Count) {
    $source = $catalog.sources[$sourceNumber - 1]
    $sources += @{ id = $source.id; url = $source.subscriptionUrl }
} elseif ($choice -ne '0') {
    throw 'Choose an item from the list.'
}
$rules = @(
    'google.com', 'youtube.com', 'twitter.com', 'x.com', 'facebook.com',
    'instagram.com', 'telegram.org', 'wikipedia.org', 'netflix.com', 'raw.githubusercontent.com'
) | ForEach-Object { @{ domain = $_; kind = 'subtree' } }

$info = [Diagnostics.ProcessStartInfo]::new()
$info.FileName = $helper
$info.UseShellExecute = $false
$info.CreateNoWindow = $true
$info.RedirectStandardInput = $true
$info.RedirectStandardOutput = $true
$info.StandardOutputEncoding = [Text.Encoding]::UTF8
$process = [Diagnostics.Process]::Start($info)
try {
    $initial = $process.StandardOutput.ReadLine() | ConvertFrom-Json
    if ($initial.state -ne 'stopped') {
        if ($initial.message) { throw $initial.message }
        throw 'Windows runtime failed to start.'
    }
    $request = @{ action = 'start'; sources = $sources; rules = @($rules) } | ConvertTo-Json -Depth 4 -Compress
    $process.StandardInput.WriteLine($request)
    $process.StandardInput.Flush()
    do {
        $line = $process.StandardOutput.ReadLine()
        if (!$line) { throw 'Windows runtime closed unexpectedly.' }
        $state = $line | ConvertFrom-Json
        if ($state.state -eq 'connecting') { Write-Host 'Refreshing subscriptions and testing nodes...' }
    } while ($state.state -eq 'connecting')
    if ($state.state -eq 'failed') { throw $state.message }
    if ($state.node) {
        Write-Host "Selected $($state.node.name) ($($state.node.latency_ms) ms)"
    } else {
        Write-Host 'System proxy is active with DIRECT routing.'
    }
    if ($state.message) { Write-Host $state.message }
    $null = Read-Host 'Press Enter to stop and restore your prior proxy settings'
    $process.StandardInput.WriteLine('{"action":"stop"}')
    $process.StandardInput.Flush()
    do {
        $line = $process.StandardOutput.ReadLine()
        if (!$line) { throw 'Windows runtime closed before confirming restoration.' }
        $state = $line | ConvertFrom-Json
        if ($state.state -eq 'failed') { throw $state.message }
    } while ($state.state -ne 'stopped')
    Write-Host 'System proxy restored.'
} finally {
    $process.StandardInput.Close()
    $null = $process.WaitForExit(15000)
    $process.Dispose()
}
