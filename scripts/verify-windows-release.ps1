[CmdletBinding()]
param([string]$Installer, [switch]$RequireUpdateChannel)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$release = Join-Path $root 'apps/client/build/windows/x64/runner/Release'
$helper = Join-Path $release 'autoclash-proxy.exe'
function Invoke-AutoClashMaintenanceProbe([hashtable] $Request) {
    $result = $Request | ConvertTo-Json -Depth 10 -Compress | & $helper --maintenance | ConvertFrom-Json
    if (!$result) {throw 'Missing helper response.'}
    return $result
}
$info = Invoke-AutoClashMaintenanceProbe @{action='info'}
if ($info.status -ne 'ok' -or !$info.version -or !$info.build) {throw 'Invalid app identity.'}
$version = "$($info.version)+$($info.build)"
if (!(Select-String -LiteralPath (Join-Path $root 'apps/client/pubspec.yaml') -SimpleMatch "version: $version" -Quiet)) {throw 'App version mismatch.'}
if (!$Installer) {
    $Installer = Join-Path $root "artifacts/windows/installer/AutoClash-$($info.version)-$($info.build)-windows-x64.exe"
}
$installerHash = (Get-FileHash -LiteralPath $Installer).Hash
$expected = (Get-Content -LiteralPath "$Installer.sha256" -Raw).Trim()
if ($expected -ne "$installerHash  $(Split-Path -Leaf $Installer)") {throw 'Installer checksum mismatch.'}
$script = Get-Content -LiteralPath (Join-Path $release 'install-tun-service.ps1') -Raw
foreach ($file in @('autoclash-proxy.exe','mihomo.exe','wintun.dll')) {
    $hash = (Get-FileHash -LiteralPath (Join-Path $release $file)).Hash
    if ($script -notmatch $hash) {throw "Service hash mismatch: $file"}
}
if ((Get-AuthenticodeSignature -LiteralPath (Join-Path $release 'wintun.dll')).Status -ne 'Valid') {throw 'Wintun signature invalid.'}
foreach ($file in @('autoclash.exe','flutter_windows.dll','source-catalog.json','data/app.so','data/flutter_assets/NOTICES.Z','Wintun-LICENSE.txt')) {
    if (!(Test-Path -LiteralPath (Join-Path $release $file) -PathType Leaf)) {throw "Missing: $file"}
}
$sample = @{theme='light';public_ids=@();rules=@();sources=@();game_region='';auto_update=$false}
$pass = [Guid]::NewGuid().ToString('N')
$sealed = Invoke-AutoClashMaintenanceProbe @{action='export';password=$pass;data=$sample}
if ($sealed.status -ne 'ok' -or !$sealed.archive) {throw 'Cannot create test backup.'}
$opened = Invoke-AutoClashMaintenanceProbe @{action='import';password=$pass;archive=$sealed.archive}
if ($opened.status -ne 'ok' -or $opened.data.theme -ne 'light') {throw 'Backup restore failed.'}
$rejected = Invoke-AutoClashMaintenanceProbe @{action='import';password=($pass + 'x');archive=$sealed.archive}
if ($rejected.status -ne 'error') {throw 'Invalid backup password accepted.'}
if ($RequireUpdateChannel -and !$info.configured) {throw 'Missing signed update channel.'}
if (!$info.configured) {
    $disabled = Invoke-AutoClashMaintenanceProbe @{action='check'}
    if ($disabled.status -ne 'disabled') {throw 'Unconfigured feed made a request.'}
}
[PSCustomObject]@{
    Version=$version
    Installer=(Split-Path -Leaf $Installer)
    SHA256=$installerHash
    InstallerSignature=(Get-AuthenticodeSignature -LiteralPath $Installer).Status.ToString()
    UpdateChannel=[bool]$info.configured
    BackupRoundTrip='Passed'
    ServicePayload='Passed'
    InstalledOrChangedService=$false
} | ConvertTo-Json
