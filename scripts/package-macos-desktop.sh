#!/bin/bash
# Run in a disposable macOS checkout after flutter build macos --config-only.
set -euo pipefail
: "${RUNNER_TEMP:?requires a temporary staging directory}"
export MACOSX_DEPLOYMENT_TARGET=13.0
stage="$(mktemp -d "$RUNNER_TEMP/desktop.XXXXXXXX")"
app="$stage/AutoClash.app"
helper="$stage/AutoClashNetwork"
clang -arch x86_64 -arch arm64 -fobjc-arc -Wall -framework Foundation -framework SystemConfiguration \
  apps/client/macos/NetworkHelper/main.m -o "$helper"
codesign --force --sign - "$helper"
digest="$(shasum -a 256 "$helper" | cut -d' ' -f1)"
(
  cd apps/desktop/mobile
  for cpu in amd64 arm64; do
    GOARCH="$cpu" CGO_ENABLED=1 go build -tags=with_gvisor -trimpath \
      -ldflags="-s -w -X main.helperSHA=$digest" -o "$stage/$cpu" ./cmd/autoclash-mac
  done
)
xcrun lipo -create "$stage/amd64" "$stage/arm64" -output "$stage/AutoClashEngine"
codesign --force --sign - "$stage/AutoClashEngine"
(
  cd apps/client
  xcodebuild -workspace macos/Runner.xcworkspace -scheme Runner -configuration Release \
    -destination 'generic/platform=macOS' -derivedDataPath "$stage/build" \
    SWIFT_ACTIVE_COMPILATION_CONDITIONS=AUTOCLASH_DESKTOP CODE_SIGNING_ALLOWED=NO \
    ONLY_ACTIVE_ARCH=NO ARCHS="arm64 x86_64" build
)
# Leave the signed-extension target in the Xcode project for the other edition.
# Never include its .appex or its team entitlements in the standalone bundle.
mkdir -p "$app"
rsync -a --exclude='/Contents/PlugIns/PacketTunnel.appex' \
  "$stage/build/Build/Products/Release/AutoClash.app/" "$app/"
test ! -e "$app/Contents/PlugIns/PacketTunnel.appex"
codesign --force --deep --sign - "$app"
mkdir -p "$app/Contents/Helpers"
cp "$helper" "$stage/AutoClashEngine" "$app/Contents/Helpers/"
codesign --force --sign - "$app"
codesign --verify --deep --strict "$app"
test "$digest" = "$(shasum -a 256 "$app/Contents/Helpers/AutoClashNetwork" | cut -d' ' -f1)"
for path in MacOS/AutoClash Helpers/AutoClashNetwork Helpers/AutoClashEngine \
  Frameworks/App.framework/App Frameworks/FlutterMacOS.framework/FlutterMacOS; do
  xcrun lipo -info "$app/Contents/$path"
  xcrun lipo "$app/Contents/$path" -verify_arch x86_64 arm64
done
swiftc -swift-version 5 -D AUTOCLASH_DESKTOP apps/client/ios/AppleVPN/TunnelWire.swift \
  apps/client/macos/Runner/EnginePipe.swift scripts/ci-macos-pipe.swift -o "$stage/pipe"
"$stage/pipe" "$app/Contents/Helpers/AutoClashEngine"
bash scripts/ci-macos-window.sh "$app"
out=AutoClash-macos-universal-desktop.zip
ditto -c -k --keepParent "$app" "$out"
shasum -a 256 "$out" > "$out.sha256"
