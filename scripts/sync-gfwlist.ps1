# Offline release maintenance. Does not change system proxy or app settings.
$ErrorActionPreference = 'Stop'
$source = 'https://gcore.jsdelivr.net/gh/gfwlist/gfwlist/gfwlist.txt'
$response = Invoke-WebRequest $source -TimeoutSec 60 -MaximumRedirection 0
if ($response.RawContentLength -gt 2MB) { throw 'Unexpected rule file size' }
$encoded = if ($response.Content -is [byte[]]) {
    [Text.Encoding]::ASCII.GetString($response.Content)
} else { $response.Content }
$data = [Convert]::FromBase64String($encoded)
$lines = [Text.Encoding]::UTF8.GetString($data) -split '\r?\n'
if ($lines[0] -notmatch '^\[AutoProxy ' -or !($lines -match '^! Title: GFWList')) { throw 'Unexpected list header' }

# Only whole-host rules can be represented without broadening the source.
# The legacy switches stay independent. Exclusions must precede those switches.
$presets = @('google.com','youtube.com','twitter.com','x.com','facebook.com','instagram.com','telegram.org','wikipedia.org','netflix.com','raw.githubusercontent.com')
$domains = [Collections.Generic.SortedSet[string]]::new([StringComparer]::Ordinal)
foreach ($row in $lines) {
    if ($row -cnotmatch '^(@@)?\|\|([A-Za-z0-9.-]{3,253})\^?$') { continue }
    $domain = $Matches[2].ToLowerInvariant()
    $bypass = $Matches[1] -eq '@@'
    if ($domain -notmatch '^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]+$') { continue }
    if (!$bypass -and $presets -contains $domain) { continue }
    if ($bypass) { $domain = '@@' + $domain }
    [void]$domains.Add($domain)
}
if ($domains.Count -lt 2000 -or $domains.Count -gt 10000 -or !$domains.Contains('@@dl.google.com')) {
    throw 'Review upstream changes before refreshing the snapshot'
}
$root = Split-Path -Parent $PSScriptRoot
$body = $domains -join [char]10
$sha = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($data)).ToLowerInvariant()
$header = "GFWList, LGPL-2.1 | $source | decoded SHA-256 $sha"
$go = Join-Path $root 'apps/desktop/internal/routing/gfwlist.txt'
$dart = Join-Path $root 'apps/client/lib/features/rules/domain/gfwlist_data.dart'
$lf = [char]10
[IO.File]::WriteAllText($go, "# $header$lf$body$lf")
[IO.File]::WriteAllText($dart, "// $header$lf// Generated via scripts/sync-gfwlist.ps1. Domain rules only.$lf" +
    "const gfwListData = '''$lf$body$lf''';$lf")
"Updated $($domains.Count) domain rules, including exceptions."
