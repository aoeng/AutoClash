# Build from checksum-pinned sources without modifying the shared Go module cache.
[CmdletBinding()]
param([Parameter(Mandatory)][string] $OutputFile)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$OutputFile = [IO.Path]::GetFullPath($OutputFile)
$work = Join-Path ([IO.Path]::GetTempPath()) ("autoclash-engine-" + [guid]::NewGuid())
$source = Join-Path $work 'mihomo'
$copy = Join-Path $work 'sing-tun'
$oldCgo = $env:CGO_ENABLED

function Get-PinnedModule([string] $Name, [string] $Version, [string] $Sum) {
    $module = go mod download -json $Name | ConvertFrom-Json
    if ($module.Version -cne $Version -or $module.Sum -cne $Sum) { throw "Unexpected $Name source" }
    return $module.Dir
}

function Read-PinnedFile([string] $Path, [string] $Hash) {
    if ((Get-FileHash -LiteralPath $Path).Hash -ne $Hash) { throw 'Unexpected Windows source' }
    (Get-Item -LiteralPath $Path).IsReadOnly = $false
    return [IO.File]::ReadAllText($Path)
}

New-Item -ItemType Directory -Path $work | Out-Null
Push-Location "$PSScriptRoot/../apps/desktop/mobile"
try {
    $env:CGO_ENABLED = '0'
    $mihomo = Get-PinnedModule 'github.com/metacubex/mihomo' 'v1.19.34' 'h1:+nkzw4xRehvk2ldLHMelXszd0ES1ysE/ArL92KPfQno='
    $tun = Get-PinnedModule 'github.com/metacubex/sing-tun' 'v0.4.29' 'h1:KIULEuW0iFXxLegOgrW8orq5Sx4TCBBhwo6j8+CIFBs='
    Copy-Item -LiteralPath $tun -Destination $copy -Recurse
    Copy-Item -LiteralPath "$PSScriptRoot/windows-tun/autoclash_windows.go" -Destination $copy
    $file = Join-Path $copy 'tun_windows.go'
    $src = Read-PinnedFile $file '5D906F4DCA50B7AA537EE8014D05EAA21DD2C090DA6C3AB33BF2C30249C2C88E'
    $src = $src.Replace('wintun.CreateAdapter(options.Name, TunnelType, generateGUIDByDeviceName(options.Name))', 'autoClashAdapter(options.Name)')
    $src = $src.Replace("adapter.StartSession(0x800000)`n`tif err != nil {", "adapter.StartSession(0x800000)`n`tif err != nil {`n`t`tadapter.Close()")
    $src = $src.Replace("session.End()`n`t`tadapter.Close()", "nativeTun.Close()")
    $src = $src.Replace("t.session.End()", "t.session.End()`n`t`tt.releaseLease()")
    # A later successful route must not mask an earlier failure.
    $route = 'err = luid.AddRoute(routeRange, gateway6, 0)' + "`n`t`t`t}"
    $src = $src.Replace($route, "$route`n`t`t`tif err != nil { return err }")
    if (!$src.Contains('autoClashAdapter(options.Name)') -or !$src.Contains('t.releaseLease()')) { throw 'Adapter patch failed' }
    [IO.File]::WriteAllText($file, $src)
    $file = Join-Path $copy 'internal/wintun/wintun_windows.go'
    $src = Read-PinnedFile $file 'BB0CE825686014FA8314AC111FC483406593A231AE7A4F05153802051DF815B0'
    $src = $src.Replace('SyscallN(procWintunCloseAdapter.Addr(), 1, wintun.handle, 0, 0)', 'SyscallN(procWintunCloseAdapter.Addr(), wintun.handle)')
    $src = $src.Replace('func OpenAdapter(name string) (wintun *Adapter, err error) {', "func OpenAdapter(name string) (wintun *Adapter, err error) {`n`tif err = procWintunCloseAdapter.Find(); err != nil { return }")
    $src = $src.Replace("r1, _, e1 := syscall.Syscall(procWintunCloseAdapter.Addr(), 1, wintun.handle, 0, 0)`n`tif r1 == 0 {`n`t`terr = e1`n`t}", 'closeAdapter(wintun)')
    [IO.File]::WriteAllText($file, $src)

    Copy-Item -LiteralPath $mihomo -Destination $source -Recurse
    (Get-Item -LiteralPath "$source/go.mod").IsReadOnly = $false
    go -C $source mod edit "-replace=github.com/metacubex/sing-tun=../sing-tun"
    if ($LASTEXITCODE) { throw 'Cannot attach patched Windows sources' }
    go -C $source build -mod=readonly -tags with_gvisor -trimpath -ldflags '-s -w -buildid= -X github.com/metacubex/mihomo/constant.Version=v1.19.34-autoclash.1' -o $OutputFile .
    if ($LASTEXITCODE -or !(Test-Path -LiteralPath $OutputFile)) { throw 'Windows engine build failed' }
} finally {
    $env:CGO_ENABLED = $oldCgo
    Pop-Location
    if ((Resolve-Path -LiteralPath $work).Path -eq [IO.Path]::GetFullPath($work)) {
        Remove-Item -LiteralPath $work -Force -Recurse
    }
}
