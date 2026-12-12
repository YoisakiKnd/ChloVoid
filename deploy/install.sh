#!/usr/bin/env bash
# Run from the extracted Linux release, or pass an explicit binary path.
set -euo pipefail
cd "$(dirname "$0")"
binary=${1:-./chlovoid-server}
test "$(id -u)" = 0 || { echo "Use sudo on the target Linux host" >&2; exit 1; }
for tool in systemctl getent install openssl; do command -v "$tool" >/dev/null; done
if [[ "$binary" == ./chlovoid-server ]]; then sha256sum -c SHA256SUMS; fi
"$binary" -version
getent group chlovoid >/dev/null || groupadd --system chlovoid
getent passwd chlovoid >/dev/null || useradd --system --gid chlovoid --home-dir /var/lib/chlovoid --shell /usr/sbin/nologin chlovoid
install -d -o root -g chlovoid -m 0750 /etc/chlovoid
if [[ ! -e /etc/chlovoid/token ]]; then
  umask 077
  openssl rand -hex 32 >/etc/chlovoid/token
  chown root:chlovoid /etc/chlovoid/token
  chmod 0640 /etc/chlovoid/token
fi
dest=/usr/local/bin/chlovoid-server
unit=/etc/systemd/system/chlovoid.service
if [[ -e "$dest" ]]; then
  if [[ ! -e "$unit" ]]; then echo "Unmanaged binary at $dest" >&2; exit 1; fi
  systemctl stop chlovoid
  if [[ -f /var/lib/chlovoid/state/index.sqlite ]]; then
    snapshot=/var/lib/chlovoid/upgrade-$(date -u +%Y%m%dT%H%M%SZ).zip
    if ! python3 backup.py save /var/lib/chlovoid/vault /var/lib/chlovoid/state "$snapshot"; then
      systemctl start chlovoid
      exit 1
    fi
    echo "Snapshot: $snapshot"
  fi
  cp -p "$dest" "$dest.previous"
  cp -p "$unit" "$unit.previous"
fi
install -m 0755 "$binary" "$dest.new"
mv -f "$dest.new" "$dest"
install -m 0644 chlovoid.service "$unit"
systemctl daemon-reload
systemctl enable chlovoid
systemctl restart chlovoid
for _ in {1..90}; do
  if "$dest" -check 2>/dev/null; then
    echo "Ready at http://127.0.0.1:8080. Token stored in /etc/chlovoid/token"
    exit 0
  fi
  sleep 1
done
echo "Readiness failed. Check journalctl -u chlovoid and the rollback instructions." >&2
exit 1
