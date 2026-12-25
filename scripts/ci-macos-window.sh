#!/bin/bash
set -euo pipefail

# Only a disposable copy on a hosted Mac is ad-hoc signed. The downloadable
# candidate remains unsigned, and this test never asks to start a system VPN.
test "${GITHUB_ACTIONS:-}" = true
test "${RUNNER_ENVIRONMENT:-}" = github-hosted
app="$RUNNER_TEMP/launch/AutoClash.app"
mkdir -p "$(dirname "$app")"
ditto "${1:?supply the macOS app path}" "$app"
if [[ -x "$app/Contents/Helpers/AutoClashEngine" ]]; then
  codesign --verify --strict --deep "$app"
else
  codesign --force --deep --sign - "$app"
fi
"$app/Contents/MacOS/AutoClash" >"$RUNNER_TEMP/mac-launch.log" 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true' EXIT

# Check only the test process's window dimensions. No screens or titles are captured.
swift - "$pid" <<'SWIFT'
import CoreGraphics
import Foundation

let pid = Int32(CommandLine.arguments[1])!
for _ in 0..<60 {
  guard kill(pid, 0) == 0 else {
    print("AutoClash terminated before a window was visible")
    exit(1)
  }
  let list = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID)
  for window in list as? [[String: Any]] ?? [] {
    guard window[kCGWindowOwnerPID as String] as? Int32 == pid,
          window[kCGWindowLayer as String] as? Int == 0,
          let bounds = window[kCGWindowBounds as String] as? [String: Any],
          let width = bounds["Width"] as? Int, let height = bounds["Height"] as? Int,
          width >= 320, height >= 200 else { continue }
    print("Visible AutoClash window: \(width) x \(height)")
    exit(0)
  }
  Thread.sleep(forTimeInterval: 0.5)
}
print("Window did not appear after 30 seconds")
exit(1)
SWIFT
sleep 3
kill -0 "$pid"
