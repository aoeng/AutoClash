# Run only on the trusted Windows signing host, from reviewed source.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Directory,
    [string]$KeyFile = (Join-Path $env:LOCALAPPDATA 'AutoClash-Release\signing\windows-ed25519.dpapi')
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Security
$root = Split-Path -Parent $PSScriptRoot
$dir = (Get-Item -LiteralPath $Directory).FullName
$spec = Get-Content -Raw -LiteralPath (Join-Path $root 'apps/client/pubspec.yaml')
if ($spec -notmatch '(?m)^version:\s*([0-9]+\.[0-9]+\.[0-9]+)\+([1-9][0-9]*)\s*$') { throw 'Invalid version.' }
$version, $build = $Matches[1], $Matches[2]
$name = "AutoClash-$version-$build-windows-x64.exe"
$installer = Join-Path $dir $name
$hash = (Get-FileHash -LiteralPath $installer -Algorithm SHA256).Hash.ToLowerInvariant()
$pin = Get-Content -Raw -LiteralPath (Join-Path $root '.github/windows-update.json') | ConvertFrom-Json
if (!$pin.publicKey) { throw 'Missing pinned public key.' }
$encrypted = [IO.File]::ReadAllBytes((Get-Item -LiteralPath $KeyFile).FullName)
$seed = [Security.Cryptography.ProtectedData]::Unprotect($encrypted, $null, [Security.Cryptography.DataProtectionScope]::CurrentUser)
try {
    if ($seed.Length -ne 32) { throw 'Invalid key.' }
    $module = Join-Path $root 'apps/desktop'
    $public = [Convert]::ToBase64String($seed) | go -C $module run ./cmd/autoclash-release -key -
    if ($LASTEXITCODE -or $public -cne $pin.publicKey) { throw 'Key does not match the update channel.' }
    [Convert]::ToBase64String($seed) | go -C $module run ./cmd/autoclash-release -key - -dir $dir -version $version -build $build
    if ($LASTEXITCODE) { throw 'Signing failed.' }
} finally {
    [Array]::Clear($seed, 0, $seed.Length)
}
go -C $module run ./cmd/autoclash-release -verify-public $pin.publicKey -dir $dir -version $version -build $build
if ($LASTEXITCODE) { throw 'Signed manifest verification failed.' }
Set-Content -LiteralPath "$installer.sha256" -Value "$hash  $name" -Encoding ascii
Write-Host "Signed and verified $name"
