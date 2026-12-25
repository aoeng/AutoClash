#!/bin/bash
set -euo pipefail

app="${1:?supply the macOS app path}"
ext="$app/Contents/PlugIns/PacketTunnel.appex/Contents"
info="$app/Contents/Info.plist"
plist="$ext/Info.plist"
read_key() { /usr/libexec/PlistBuddy -c "Print :$2" "$1"; }
test "$(read_key "$info" CFBundleIdentifier).PacketTunnel" = "$(read_key "$plist" CFBundleIdentifier)"
test "$(read_key "$plist" NSExtension:NSExtensionPointIdentifier)" = com.apple.networkextension.packet-tunnel
test "$(read_key "$plist" AutoClashEngine)" = Mobile
for key in CFBundleShortVersionString CFBundleVersion; do
  test -n "$(read_key "$info" "$key")"
  test "$(read_key "$info" "$key")" = "$(read_key "$plist" "$key")"
done

engine=(apps/client/ios/AppleVPN/Mobile.xcframework/macos-*/Mobile.framework/Mobile)
test "${#engine[@]}" -eq 1
for binary in "$app/Contents/MacOS/$(read_key "$info" CFBundleExecutable)" \
              "$ext/MacOS/$(read_key "$plist" CFBundleExecutable)" \
              "$app/Contents/Frameworks/App.framework/App" \
              "$app/Contents/Frameworks/FlutterMacOS.framework/FlutterMacOS" "${engine[0]}"; do
  test -f "$binary"
  xcrun lipo -info "$binary"
  xcrun lipo -verify_arch arm64 x86_64 "$binary"
done
