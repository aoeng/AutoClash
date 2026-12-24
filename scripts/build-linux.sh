#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
case "$(uname -m)" in
  x86_64) arch=x64 ;;
  aarch64) arch=arm64 ;;
  *) echo 'Supported architectures: x86_64, aarch64' >&2; exit 1 ;;
esac
if [[ $(uname -s) != Linux ]]; then
  echo 'Build the desktop bundle on Linux.' >&2
  exit 1
fi

cd "$root/apps/client"
flutter build linux --release
bundle="$PWD/build/linux/$arch/release/bundle"
cd "$root/apps/desktop"
go build -trimpath -o "$bundle/autoclash-proxy" ./cmd/autoclash-proxy
install -m 0644 "$root/data/sources/catalog.json" "$bundle/source-catalog.json"
printf 'Linux desktop bundle: %s\n' "$bundle"
