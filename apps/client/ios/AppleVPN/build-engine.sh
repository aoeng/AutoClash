#!/bin/bash
set -euo pipefail

apple_dir="$(cd "$(dirname "$0")" && pwd)"
mobile_dir="$apple_dir/../../../desktop/mobile"
framework="$apple_dir/Mobile.xcframework"

cd "$mobile_dir"
gomobile bind -target=ios,iossimulator,macos -tags=with_gvisor -iosversion=15.0 \
  -o "$framework" .

# Xcode's optional include keeps the extension buildable without a local Go
# toolchain. Derive search paths from the archive instead of guessing CPU sets.
python3 - "$framework" <<'PY'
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
    folder = library['LibraryIdentifier']
    if library['LibraryPath'] != 'Mobile.framework':
        raise SystemExit('Unexpected gomobile framework layout')
    lines.append(f'FRAMEWORK_SEARCH_PATHS[sdk={sdk}*] = $(inherited) "$(SRCROOT)/../ios/AppleVPN/Mobile.xcframework/{folder}"')
if platforms:
    raise SystemExit('Missing Apple slices: ' + ', '.join(platforms.values()))

config = framework.parent / 'Engine.generated.xcconfig'
config.write_text('\n'.join(lines) + '\n', encoding='utf-8')
PY
