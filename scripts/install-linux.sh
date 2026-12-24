#!/usr/bin/env bash
set -euo pipefail

if [[ $(uname -s) != Linux || $EUID -ne 0 || ( $# -ne 1 && $# -ne 4 ) ]]; then
  echo 'Usage: sudo bash install-linux.sh USER [BUNDLE MIHOMO SHA256]' >&2
  exit 1
fi
# The one-argument form is for the complete, verified release archive only.
helper_digest=
if [[ $# -eq 1 ]]; then
  bundle=$(cd "$(dirname "$0")" && pwd)
  test -s "$bundle/components.sha256"
  digest=$(awk '$2 == "mihomo" {print $1}' "$bundle/components.sha256")
  helper_digest=$(awk '$2 == "autoclash-proxy" {print $1}' "$bundle/components.sha256")
  [[ $helper_digest =~ ^[0-9a-f]{64}$ ]]
  set -- "$1" "$bundle" "$bundle/mihomo" "$digest"
fi
desktop_uid=$(id -u -- "$1")
helper="$2/autoclash-proxy"
engine=$3
digest=$4
if [[ $desktop_uid == 0 || ! -f $helper || ! -x $helper || ! -f $engine || ! -c /dev/net/tun || ! $digest =~ ^[a-fA-F0-9]{64}$ ]]; then
  echo 'Check desktop account, build outputs, SHA-256 and /dev/net/tun.' >&2
  exit 1
fi

directory=/usr/local/lib/autoclash
install -d -o root -g root -m 0755 "$directory"
staging=$(mktemp -d "$directory/.stage-XXXXXXXX")
trap 'rm -f -- "$staging/mihomo" "$staging/autoclash-proxy"; rmdir -- "$staging"' EXIT
install -o root -g root -m 0755 "$helper" "$staging/autoclash-proxy"
install -o root -g root -m 0755 "$engine" "$staging/mihomo"
if [[ -n "$helper_digest" ]]; then
  printf '%s  %s\n' "$helper_digest" "$staging/autoclash-proxy" | sha256sum --check --status -
fi
printf '%s  %s\n' "$digest" "$staging/mihomo" | sha256sum --check --status -

if systemctl is-active --quiet autoclash.socket || systemctl is-active --quiet autoclash.service; then
  systemctl stop autoclash.socket autoclash.service
fi
mv -fT -- "$staging/autoclash-proxy" "$directory/autoclash-proxy"
mv -fT -- "$staging/mihomo" "$directory/mihomo"
cat > /etc/systemd/system/autoclash.socket <<EOF
[Unit]
Description=AutoClash desktop TUN socket

[Socket]
ListenStream=/run/autoclash.sock
SocketUser=$desktop_uid
SocketMode=0600
RemoveOnStop=yes

[Install]
WantedBy=sockets.target
EOF
cat > /etc/systemd/system/autoclash.service <<EOF
[Unit]
Description=AutoClash Linux TUN host
Requires=autoclash.socket
After=autoclash.socket

[Service]
ExecStart=$directory/autoclash-proxy --service-uid=$desktop_uid
DynamicUser=yes
RuntimeDirectory=autoclash
RuntimeDirectoryMode=0700
UMask=0077
NoNewPrivileges=yes
CapabilityBoundingSet=CAP_NET_ADMIN
AmbientCapabilities=CAP_NET_ADMIN
DevicePolicy=closed
DeviceAllow=/dev/net/tun rw
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictNamespaces=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
LockPersonality=yes
LimitCORE=0
KillMode=mixed
TimeoutStopSec=15s
EOF
systemctl daemon-reload
systemctl enable --now autoclash.socket
