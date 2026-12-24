# PowerShell 7, Windows. Only sign APKs from a reviewed, successful workflow.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$InputApk,
    [Parameter(Mandatory)][string]$BuildTools,
    [string]$Java = 'java',
    [string]$SigningDirectory = (Join-Path $env:LOCALAPPDATA 'AutoClash-Release\signing')
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$spec = Get-Content -LiteralPath (Join-Path $root 'apps/client/pubspec.yaml') -Raw
if ($spec -notmatch '(?m)^version:\s*([0-9]+\.[0-9]+\.[0-9]+)\+([1-9][0-9]*)\s*$') { throw 'Invalid version' }
$version, $build = $Matches[1], $Matches[2]
$apk = Get-Item -LiteralPath $InputApk
$prefix = "AutoClash-$version-$build-android"
if ($apk.Name -cnotmatch ('^' + [regex]::Escape($prefix) + '-(arm64-v8a|armeabi-v7a|x86_64)-unsigned\.apk$')) {
    throw 'Expected a versioned, single-ABI Android candidate.'
}
$abi = $Matches[1]
$name = "$prefix-$abi"
$hash = (Get-FileHash -LiteralPath $apk.FullName -Algorithm SHA256).Hash
$checksum = Get-Content -LiteralPath "$($apk.FullName).sha256" -Raw
if ($checksum.Trim() -ne "$hash  $($apk.Name)") { throw 'Unsigned APK checksum mismatch' }
$out = Join-Path $apk.DirectoryName "$name.apk"
if (Test-Path -LiteralPath $out) { throw 'Output APK already exists' }
$jar = Join-Path $BuildTools 'lib/apksigner.jar'
if (!(Test-Path -LiteralPath $jar)) { $jar = Join-Path $BuildTools 'apksigner.jar' }
$align = Join-Path $BuildTools 'zipalign.exe'
$meta = & (Join-Path $BuildTools 'aapt2.exe') dump badging $apk.FullName
if ($LASTEXITCODE -or !($meta -like "package: name='dev.autoclash.autoclash' versionCode='$build' versionName='$version'*") -or ($meta -match '^application-debuggable')) {
    throw 'Check Android identity, version and release mode'
}
if (!($meta -ccontains "native-code: '$abi'")) { throw 'Android ABI does not match candidate name' }
$ks = Join-Path $SigningDirectory 'android-release.p12'
$sealed = Join-Path $SigningDirectory 'android-password.dpapi'
$certificate = 'd7ebe8b566f06d7e6b60d87b2d1e21438e0ed4e38099d22ff66397f1292cfb14'
$work = Join-Path $apk.DirectoryName ([Guid]::NewGuid().ToString('N'))
$aligned = "$work-aligned.apk"
$signed = "$work-signed.apk"
try {
    & $align -P 16 4 $apk.FullName $aligned
    if ($LASTEXITCODE) { throw 'APK alignment failed' }
    Add-Type -AssemblyName System.Security
    $bytes = [Security.Cryptography.ProtectedData]::Unprotect([IO.File]::ReadAllBytes($sealed), $null, [Security.Cryptography.DataProtectionScope]::CurrentUser)
    try {
        # PKCS12 uses the same password for the store and its entry.
        [Convert]::ToBase64String($bytes) | & $Java -Xmx384m -jar $jar sign --ks $ks --ks-type PKCS12 --ks-key-alias autoclash --ks-pass stdin --v4-signing-enabled false --out $signed $aligned
        if ($LASTEXITCODE) { throw 'Signing failed' }
    } finally {
        [Array]::Clear($bytes,0,$bytes.Length)
    }
    & $align -c -P 16 4 $signed
    if ($LASTEXITCODE) { throw 'Invalid signed APK alignment' }
    $report = & $Java -Xmx384m -jar $jar verify --verbose --print-certs $signed
    if ($LASTEXITCODE -or !($report -contains "Signer #1 certificate SHA-256 digest: $certificate") -or
        !($report -match '^Verified using v2 scheme .*: true$') -or !($report -match '^Verified using v3 scheme .*: true$')) {
        throw 'Invalid signing certificate or APK signature'
    }
    Move-Item -LiteralPath $signed -Destination $out
    $digest = (Get-FileHash -LiteralPath $out -Algorithm SHA256).Hash.ToLowerInvariant()
    Set-Content -LiteralPath "$out.sha256" -Value "$digest  $name.apk" -Encoding ascii
    $report | Where-Object { $_ -match 'Verified using v[23] scheme|certificate SHA-256' }
    Write-Host "Signed $out SHA-256 $digest"
} finally {
    foreach ($file in $aligned, $signed) {
        if (Test-Path -LiteralPath $file) { Remove-Item -LiteralPath $file }
    }
}
