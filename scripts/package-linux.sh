#!/usr/bin/env bash
# Package a previously built Flutter bundle. This script never installs a service.
set -euo pipefail
cd "$(dirname "$0")/.."
name=${1:?expected AutoClash-VERSION-BUILD}
[[ "$name" =~ ^AutoClash-[0-9]+\.[0-9]+\.[0-9]+-[1-9][0-9]*$ ]]
bundle=apps/client/build/linux/x64/release/bundle
test -x "$bundle/autoclash"
test -x "$bundle/autoclash-proxy"
test -s "$bundle/data/flutter_assets/assets/autoclash.png"
cmp data/sources/catalog.json "$bundle/source-catalog.json"
cp scripts/install-linux.sh docs/09-linux.md DISCLAIMER.md "$bundle/"
mkdir -p "$bundle/licenses"
archive=$(mktemp)
trap 'rm -f -- "$archive"' EXIT
curl -fsSL --retry 3 --max-time 180 https://github.com/MetaCubeX/mihomo/releases/download/v1.19.34/mihomo-linux-amd64-compatible-v1.19.34.gz -o "$archive"
echo "2763f5b414527f7baf6dc57e3f82f3ab561eedf34bfd7c2f2cde1f7e592efe06  $archive" | sha256sum -c -
gzip -dc "$archive" > "$bundle/mihomo"
chmod 755 "$bundle/mihomo"
curl -fsSL --retry 3 --max-time 60 https://raw.githubusercontent.com/MetaCubeX/mihomo/v1.19.34/LICENSE -o "$bundle/licenses/Mihomo-GPLv3.txt"
echo "3972dc9744f6499f0f9b2dbf76696f2ae7ad8af9b23dde66d6af86c9dfb36986  $bundle/licenses/Mihomo-GPLv3.txt" | sha256sum -c -
echo 'Mihomo v1.19.34 https://github.com/MetaCubeX/mihomo/tree/v1.19.34' > "$bundle/licenses/Sources.txt"
cp "$(go env GOROOT)/LICENSE" "$bundle/licenses/Go.txt"
(cd apps/desktop && go list -deps -f '{{with .Module}}{{if not .Main}}{{.Dir}}{{end}}{{end}}' ./cmd/autoclash-proxy) |
  sort -u | while IFS= read -r module; do
    [[ -n "$module" ]] || continue
    cp "$module/LICENSE" "$bundle/licenses/$(basename "$module").txt"
  done
(
  cd "$bundle"
  bash -n install-linux.sh
  sha256sum autoclash autoclash-proxy mihomo > components.sha256
  sha256sum --check --strict components.sha256
)
tar czf "$name-linux-x64.tar.gz" -C "$bundle" .
sha256sum "$name-linux-x64.tar.gz" > "$name-linux-x64.tar.gz.sha256"
