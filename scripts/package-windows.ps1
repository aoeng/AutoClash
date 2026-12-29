[CmdletBinding()]
param([Parameter(Mandatory)][string] $Version, [Parameter(Mandatory)][int] $Build)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$cache = Join-Path $root '.tools'
$output = Join-Path $root 'artifacts/windows/installer'
$release = Join-Path $root 'apps/client/build/windows/x64/runner/Release'
$notices = Join-Path $cache ('notices-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $output,$notices | Out-Null

function Get-PinnedBuildInput([string] $Path, [string] $Url, [string] $Hash) {
    if (!(Test-Path -LiteralPath $Path)) {
        Invoke-WebRequest -Uri $Url -OutFile $Path -TimeoutSec 90
    }
    if ((Get-FileHash -LiteralPath $Path).Hash -ne $Hash) { throw "Unexpected build input: $Path" }
}

$archive = Join-Path $cache 'inno-6.7.3.zip'
Get-PinnedBuildInput $archive 'https://api.nuget.org/v3-flatcontainer/tools.innosetup/6.7.3/tools.innosetup.6.7.3.nupkg' 'F780898E402FF80612CC8D9FCB8C6E02932BD1CB4C900FFDAA31F9341CFB49F4'
$compiler = Join-Path $cache 'inno-6.7.3'
Expand-Archive -LiteralPath $archive -DestinationPath $compiler -Force
$iscc = Join-Path $compiler 'tools/ISCC.exe'
if ((Get-AuthenticodeSignature -LiteralPath $iscc).Status -ne 'Valid') { throw 'Inno Setup signature invalid.' }
$chinese = Join-Path $cache 'ChineseSimplified.isl'
Get-PinnedBuildInput $chinese 'https://raw.githubusercontent.com/jrsoftware/issrc/refs/heads/main/Files/Languages/ChineseSimplified.isl' 'E0B0B350E2245F3C5E65586DFE43D574F6E7F06F2261149ABA284954B3FC9A8D'
$mihomoLicense = Join-Path $cache 'mihomo/mihomo-1.19.34/LICENSE'
New-Item -ItemType Directory -Force -Path (Split-Path -Parent $mihomoLicense) | Out-Null
Get-PinnedBuildInput $mihomoLicense 'https://raw.githubusercontent.com/MetaCubeX/mihomo/v1.19.34/LICENSE' '3972DC9744F6499F0F9B2DBF76696F2AE7AD8AF9B23DDE66D6AF86C9DFB36986'
Copy-Item -LiteralPath (Join-Path $root 'DISCLAIMER.md') -Destination $notices
Copy-Item -LiteralPath $mihomoLicense -Destination (Join-Path $notices 'Mihomo-GPLv3.txt')
Copy-Item -LiteralPath (Join-Path $compiler 'tools/license.txt') -Destination (Join-Path $notices 'InnoSetup.txt')
Copy-Item -LiteralPath (Join-Path $release 'data/flutter_assets/NOTICES.Z') -Destination $notices
$goRoot = go env GOROOT
Copy-Item -LiteralPath (Join-Path $goRoot 'LICENSE') -Destination (Join-Path $notices 'Go.txt')
Push-Location (Join-Path $root 'apps/desktop')
try {
    $modules = go list -deps -f '{{with .Module}}{{if not .Main}}{{.Dir}}{{end}}{{end}}' ./cmd/autoclash-proxy | Sort-Object -Unique
    if ($LASTEXITCODE) { throw 'Cannot collect module notices.' }
    foreach ($dir in $modules) {
        if (!$dir) {continue}
        $license = Get-ChildItem -LiteralPath $dir -Filter 'LICENSE*' -File | Select-Object -First 1
        if (!$license) { throw "License text missing in $dir" }
        Copy-Item -LiteralPath $license.FullName -Destination (Join-Path $notices ((Split-Path -Leaf $dir) + '.txt'))
    }
} finally { Pop-Location }
$revision = if ($env:GITHUB_SHA -match '^[a-fA-F0-9]{40}$') { $env:GITHUB_SHA } else { 'main' }
Set-Content -LiteralPath (Join-Path $notices 'Sources.txt') -Value @(
    'Mihomo v1.19.34-autoclash.1 (modified by AutoClash): https://github.com/MetaCubeX/mihomo/tree/v1.19.34',
    'sing-tun: https://github.com/MetaCubeX/sing-tun/tree/v0.4.29',
    "Windows source changes and build recipe: https://github.com/aoeng/AutoClash/tree/$revision/scripts",
    'Wintun 0.14.1: https://www.wintun.net/',
    'Flutter and Dart dependency notices: data/flutter_assets/NOTICES.Z (gzip)'
)
$vswhere = Join-Path ([Environment]::GetFolderPath('ProgramFilesX86')) 'Microsoft Visual Studio\Installer\vswhere.exe'
$runtime = & $vswhere -latest -products '*' -find 'VC\Redist\MSVC\**\x64\Microsoft.VC*.CRT\vcruntime140.dll' |
    Where-Object { $_ -notlike '*\onecore\*' } | Sort-Object -Descending | Select-Object -First 1
if (!$runtime) {throw 'Install the MSVC x64 redistributable files in Visual Studio Build Tools.'}
$crt = Split-Path -Parent $runtime
$setup = Get-Content -LiteralPath (Join-Path $release 'install-tun-service.ps1') -Raw
foreach ($file in @('autoclash-proxy.exe','mihomo.exe','wintun.dll')) {
    $hash = (Get-FileHash -LiteralPath (Join-Path $release $file)).Hash
    if ($setup -notmatch $hash) {throw "Mismatched service package: $file"}
}
& $iscc /Qp "/DVersion=$Version" "/DBuild=$Build" "/DOutput=$output" "/DRelease=$release" "/DChinese=$chinese" "/DCRT=$crt" "/DNotices=$notices" (Join-Path $PSScriptRoot 'windows.iss')
if ($LASTEXITCODE) {throw 'Installer compilation failed.'}
$fileName = "AutoClash-$Version-$Build-windows-x64.exe"
$installer = Join-Path $output $fileName
$hash = (Get-FileHash -LiteralPath $installer).Hash
Set-Content -LiteralPath "$installer.sha256" -Value "$hash  $fileName" -Encoding ascii
Write-Host "Installer: $installer"
Write-Host "SHA256: $hash"
