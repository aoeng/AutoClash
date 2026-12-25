[CmdletBinding()]
param([switch] $Uninstall, [string] $UserSid)

$ErrorActionPreference = 'Stop'
$principal = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (!$UserSid) { $UserSid = $principal.Identity.User.Value }
if ($UserSid -notmatch '^S-1-5-21(-[0-9]+){4}$' -and $UserSid -notmatch '^S-1-12-1(-[0-9]+){4}$') {
    throw 'Supply the SID of the account that will run AutoClash.'
}
if (!$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    $argsForAdmin = '-NoProfile -ExecutionPolicy RemoteSigned -File "{0}" -UserSid {1}' -f $PSCommandPath, $UserSid
    if ($Uninstall) { $argsForAdmin += ' -Uninstall' }
    $elevated = Start-Process -FilePath "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -Verb RunAs -ArgumentList $argsForAdmin -WindowStyle Hidden -Wait -PassThru
    if ($elevated.ExitCode -ne 0) { throw "AutoClashTun setup returned $($elevated.ExitCode)." }
    return
}

$name = 'AutoClashTun'
$folder = Join-Path ([Environment]::GetFolderPath([Environment+SpecialFolder]::ProgramFiles)) 'AutoClash Tun'
$exe = Join-Path $folder 'autoclash-proxy.exe'
$existing = Get-Service -Name $name -ErrorAction SilentlyContinue
if ($existing) {
    $registered = Get-ItemPropertyValue -LiteralPath "HKLM:\SYSTEM\CurrentControlSet\Services\$name" -Name ImagePath
    if (!$registered.StartsWith('"' + $exe + '" ', [StringComparison]::OrdinalIgnoreCase)) {
        throw 'A different executable is registered under the AutoClashTun service name.'
    }
}
if ($Uninstall) {
    if ($existing) {
        Stop-Service -Name $name
        & "$env:SystemRoot\System32\sc.exe" delete $name
        if ($LASTEXITCODE) { throw 'Unable to remove AutoClashTun.' }
    }
    return
}

$payload = @('autoclash-proxy.exe', 'mihomo.exe', 'wintun.dll', 'Wintun-LICENSE.txt')
function Wait-AutoClashPayloadRelease {
    # The SCM can report Stopped before Windows releases the process image.
    # Check every destination before touching any file, including on rollback.
    $timer = [Diagnostics.Stopwatch]::StartNew()
    foreach ($part in $payload) {
        $target = Join-Path $folder $part
        if (!(Test-Path -LiteralPath $target)) { continue }
        while ($true) {
            try {
                $handle = [IO.File]::Open($target, 'Open', 'Write', 'None')
                $handle.Dispose()
                break
            } catch {
                $code = $_.Exception.GetBaseException().HResult -band 0xffff
                if ($code -notin 5,32,33,1224 -or $timer.ElapsedMilliseconds -ge 6000) { throw }
                Start-Sleep -Milliseconds 100
            }
        }
    }
}
foreach ($file in $payload) {
    if (!(Test-Path -LiteralPath (Join-Path $PSScriptRoot $file) -PathType Leaf)) {
        throw "Missing $file. Run this script from the built Windows package."
    }
}
$commandLine = '"{0}" --service-sid {1}' -f $exe, $UserSid
if ($existing -and $registered -ne $commandLine) {
    throw 'The registered owner or service arguments differ. Check the existing installation first.'
}
$destination = New-Item -ItemType Directory -Force -Path $folder
if ($destination.Attributes -band [IO.FileAttributes]::ReparsePoint) {
    throw 'The service directory cannot be a junction or symbolic link.'
}

# Make the entire staged package ready before interrupting a running service.
$stage = Join-Path $folder ([Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $stage | Out-Null
$keepBackup = $false
$changed = @()
$created = $false
$wasRunning = $existing -and $existing.Status -eq 'Running'
try {
    foreach ($file in $payload) {
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot $file) -Destination $stage
        $live = Join-Path $folder $file
        if (Test-Path -LiteralPath $live) {
            $item = Get-Item -LiteralPath $live -Force
            if ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                throw "Unexpected service file: $file"
            }
            Copy-Item -LiteralPath $live -Destination (Join-Path $stage "$file.old")
        }
    }
    $hashes = @{
        'autoclash-proxy.exe' = '__AUTOCLASH_HELPER_SHA256__'
        'mihomo.exe' = '5a0231811a80b27477ebdee15684b41946d01afbd2114534e9a4b256125ca147'
        'wintun.dll' = '__AUTOCLASH_DRIVER_SHA256__'
    }
    foreach ($file in $hashes.Keys) {
        if ((Get-FileHash -LiteralPath (Join-Path $stage $file)).Hash -ne $hashes[$file]) {
            throw "Unexpected SHA-256 for $file. Use the complete built package."
        }
    }
    $driver = Get-AuthenticodeSignature -LiteralPath (Join-Path $stage 'wintun.dll')
    if ($driver.Status -ne 'Valid') { throw 'Wintun signature validation failed.' }

    if ($existing) { Stop-Service -Name $name }
    try {
        Wait-AutoClashPayloadRelease
        foreach ($file in $payload) {
            $changed += $file
            Copy-Item -LiteralPath (Join-Path $stage $file) -Destination $folder -Force
        }
        if (!$existing) {
            New-Service -Name $name -BinaryPathName $commandLine -StartupType Automatic -DisplayName 'AutoClash TUN' -Description 'Starts the AutoClash Wintun session for the authorized desktop user.' | Out-Null
            $created = $true
        }
        Start-Service -Name $name
        $probe = & $exe --service-status | ConvertFrom-Json
        if ($probe.status -ne 'ready') { throw 'Service handshake failed.' }
    } catch {
        $failure = $_
        $keepBackup = $true
        if ($existing -or $created) { Stop-Service -Name $name }
        if ($created) {
            & "$env:SystemRoot\System32\sc.exe" delete $name
            if ($LASTEXITCODE) { throw 'Unable to roll back the new service registration.' }
        }
        if ($changed.Count) { Wait-AutoClashPayloadRelease }
        foreach ($file in $changed) {
            $old = Join-Path $stage "$file.old"
            $live = Join-Path $folder $file
            if (Test-Path -LiteralPath $old) {
                Copy-Item -LiteralPath $old -Destination $live -Force
            } elseif (Test-Path -LiteralPath $live) {
                Remove-Item -LiteralPath $live -Force
            }
        }
        if ($wasRunning) { Start-Service -Name $name }
        $keepBackup = $false
        throw $failure
    }
} finally {
    if (!$keepBackup) {
        foreach ($file in $payload) {
            foreach ($part in @($file, "$file.old")) {
                $path = Join-Path $stage $part
                if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Force }
            }
        }
        [IO.Directory]::Delete($stage, $false)
    }
}
Get-Service -Name $name
