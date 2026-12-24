[CmdletBinding()]
param([switch] $RuntimeOnly, [switch] $Installer, [string] $UpdateFeed, [string] $UpdatePublicKey)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
if ($RuntimeOnly -and $Installer) { throw 'Installer requires the full Windows build.' }
$pubspec = Get-Content -Raw -LiteralPath (Join-Path $root 'apps/client/pubspec.yaml')
if ($pubspec -notmatch '(?m)^version:\s*([0-9]+\.[0-9]+\.[0-9]+)\+([1-9][0-9]*)\s*$') { throw 'Invalid Flutter version.' }
$version = $Matches[1]
$build = $Matches[2]
$flags = "-H=windowsgui -X main.appVersion=$version -X main.appBuild=$build"
if ($UpdateFeed -or $UpdatePublicKey) {
    if ($UpdateFeed -cnotmatch '^https://[a-zA-Z0-9.-]+(:[0-9]+)?(/[a-zA-Z0-9_.-]+)*/manifest\.json$' -or
        $UpdatePublicKey -notmatch '^[A-Za-z0-9+/]{43}=$' -or
        [Convert]::FromBase64String($UpdatePublicKey).Length -ne 32) {
        throw 'Supply both an HTTPS manifest URL and a base64 Ed25519 public key.'
    }
    $flags += " -X main.updateFeed=$UpdateFeed -X main.updatePublicKey=$UpdatePublicKey"
}
$output = Join-Path $root 'artifacts/windows/runtime'
$cache = Join-Path $root '.tools/mihomo'
$archiveName = 'mihomo-windows-amd64-compatible-v1.19.34.zip'
$engineName = 'mihomo-windows-amd64-compatible.exe'
$archive = Join-Path $cache $archiveName
$expected = 'cd6738d4648cc1a5f48049a1343b697ab510889d648f045c5c780fc1ab443a79'

New-Item -ItemType Directory -Force -Path $output, $cache | Out-Null
if (!(Test-Path -LiteralPath $archive) -or (Get-FileHash -LiteralPath $archive).Hash -ne $expected) {
    $download = "$archive.download"
    $url = "https://github.com/MetaCubeX/mihomo/releases/download/v1.19.34/$archiveName"
    Invoke-WebRequest -Uri $url -OutFile $download -TimeoutSec 120
    if ((Get-FileHash -LiteralPath $download).Hash -ne $expected) {
        throw 'Mihomo SHA-256 mismatch.'
    }
    Move-Item -LiteralPath $download -Destination $archive -Force
}
Expand-Archive -LiteralPath $archive -DestinationPath $cache -Force
Copy-Item -LiteralPath (Join-Path $cache $engineName) -Destination (Join-Path $output 'mihomo.exe')
Copy-Item -LiteralPath (Join-Path $root 'data/sources/catalog.json') -Destination (Join-Path $output 'source-catalog.json')

$wintunZip = Join-Path $cache 'wintun-0.14.1.zip'
$wintunHash = '07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51'
if (!(Test-Path -LiteralPath $wintunZip) -or (Get-FileHash -LiteralPath $wintunZip).Hash -ne $wintunHash) {
    $download = "$wintunZip.download"
    Invoke-WebRequest -Uri 'https://www.wintun.net/builds/wintun-0.14.1.zip' -OutFile $download -TimeoutSec 60
    if ((Get-FileHash -LiteralPath $download).Hash -ne $wintunHash) { throw 'Wintun SHA-256 mismatch.' }
    Move-Item -LiteralPath $download -Destination $wintunZip -Force
}
Expand-Archive -LiteralPath $wintunZip -DestinationPath $cache -Force
Copy-Item -LiteralPath (Join-Path $cache 'wintun/bin/amd64/wintun.dll') -Destination $output
Copy-Item -LiteralPath (Join-Path $cache 'wintun/LICENSE.txt') -Destination (Join-Path $output 'Wintun-LICENSE.txt')

Push-Location (Join-Path $root 'apps/desktop')
try {
    go build -ldflags $flags -o (Join-Path $output 'autoclash-proxy.exe') ./cmd/autoclash-proxy
    if ($LASTEXITCODE) { throw 'Go runtime build failed.' }
} finally {
    Pop-Location
}
foreach ($file in @('run-windows-proxy.ps1', 'Start AutoClash.cmd')) {
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot $file) -Destination $output
}
$setup = Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'install-tun-service.ps1')
$helperHash = (Get-FileHash -LiteralPath (Join-Path $output 'autoclash-proxy.exe')).Hash
$driverHash = (Get-FileHash -LiteralPath (Join-Path $output 'wintun.dll')).Hash
$setup = $setup.Replace('__AUTOCLASH_HELPER_SHA256__', $helperHash).Replace('__AUTOCLASH_DRIVER_SHA256__', $driverHash)
Set-Content -LiteralPath (Join-Path $output 'install-tun-service.ps1') -Value $setup -Encoding UTF8
Write-Host "Windows runtime: $output"
if ($RuntimeOnly) { return }

$flutter = Join-Path $root '.tools/flutter/bin/flutter.bat'
if (!(Test-Path -LiteralPath $flutter)) { $flutter = 'flutter' }
Push-Location (Join-Path $root 'apps/client')
try {
    & $flutter build windows --release
    if ($LASTEXITCODE) { throw 'Flutter Windows build failed. Check flutter doctor -v.' }
    $release = Join-Path (Get-Location) 'build/windows/x64/runner/Release'
    foreach ($file in @('autoclash-proxy.exe', 'mihomo.exe', 'source-catalog.json', 'wintun.dll', 'Wintun-LICENSE.txt', 'install-tun-service.ps1')) {
        Copy-Item -LiteralPath (Join-Path $output $file) -Destination $release
    }
    Write-Host "Windows app: $(Join-Path $release 'autoclash.exe')"
} finally {
    Pop-Location
}
if ($Installer) {
    & (Join-Path $PSScriptRoot 'package-windows.ps1') -Version $version -Build $build
}
