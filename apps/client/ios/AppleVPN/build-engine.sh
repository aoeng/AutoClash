#!/bin/bash
set -euo pipefail

apple_dir="$(cd "$(dirname "$0")" && pwd)"
mobile_dir="$apple_dir/../../../desktop/mobile"
framework="$apple_dir/Mobile.xcframework"

case "${1:-all}" in
  all) targets=ios,iossimulator,macos ;;
  macos) targets=macos/arm64,macos/amd64 ;;
  *) echo 'usage: build-engine.sh [all|macos]' >&2; exit 2 ;;
esac
cd "$mobile_dir"
gomobile bind -target="$targets" -tags=with_gvisor -iosversion=15.0 -macosversion=13.0 -ldflags="-s -w" \
  -o "$framework" .

# Xcode's optional include keeps the extension buildable without a local Go
# toolchain. Derive search paths from the archive instead of guessing CPU sets.
python3 - "$framework" "${1:-all}" <<'PY'
from pathlib import Path
import plistlib
import sys

framework = Path(sys.argv[1])
with (framework / 'Info.plist').open('rb') as stream:
    libraries = plistlib.load(stream)['AvailableLibraries']

platforms = {
    ('ios', ''): 'iphoneos',
    ('ios', 'simulator'): 'iphonesimulator',
    ('macos', ''): 'macosx',
}
if sys.argv[2] == 'macos':
    platforms = {('macos', ''): 'macosx'}
lines = [
    'AUTOCLASH_ENGINE = Mobile',
    'SWIFT_ACTIVE_COMPILATION_CONDITIONS = $(inherited) AUTOCLASH_PACKET_ENGINE',
    'OTHER_LDFLAGS = $(inherited) -framework Mobile -framework Security -framework CoreFoundation -framework SystemConfiguration -lresolv',
]
for library in libraries:
    platform = (library['SupportedPlatform'], library.get('SupportedPlatformVariant', ''))
    if platform not in platforms:
        continue
    sdk = platforms.pop(platform)
    if sdk == 'macosx' and not {'arm64', 'x86_64'}.issubset(library['SupportedArchitectures']):
        raise SystemExit('Both macOS architectures are required')
    folder = library['LibraryIdentifier']
    if library['LibraryPath'] != 'Mobile.framework':
        raise SystemExit('Unexpected gomobile framework layout')
    lines.append(f'FRAMEWORK_SEARCH_PATHS[sdk={sdk}*] = $(inherited) "$(SRCROOT)/../ios/AppleVPN/Mobile.xcframework/{folder}"')
if platforms:
    raise SystemExit('Missing Apple slices: ' + ', '.join(platforms.values()))

config = framework.parent / 'Engine.generated.xcconfig'
config.write_text('\n'.join(lines) + '\n', encoding='utf-8')
PY
