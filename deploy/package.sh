#!/usr/bin/env bash
set -euo pipefail
os="$1"
arch="$2"
mkdir -p bin
stage=$(mktemp -d bin/pack-XXXXXXXX)
trap 'rm -rf "$stage"' EXIT
dir="$stage/chlovoid-server-$os-$arch"
mkdir -p "$dir"
exe=chlovoid-server
if [[ "$os" == windows ]]; then exe+=.exe; fi
(cd server-go && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "../$dir/$exe" ./cmd/server)
cp deploy/backup.py deploy/OPERATIONS.md "$dir/"
if [[ "$os" == linux ]]; then cp deploy/{chlovoid.service,install.sh} "$dir/"; fi
(
  cd "$dir"
  if command -v sha256sum >/dev/null; then
    sha256sum "$exe" backup.py OPERATIONS.md >SHA256SUMS
    if [[ "$os" == linux ]]; then sha256sum install.sh chlovoid.service >>SHA256SUMS; fi
  else
    shasum -a 256 "$exe" backup.py OPERATIONS.md >SHA256SUMS
    if [[ "$os" == linux ]]; then shasum -a 256 install.sh chlovoid.service >>SHA256SUMS; fi
  fi
)
COPYFILE_DISABLE=1 tar -czf "bin/chlovoid-server-$os-$arch.tar.gz" -C "$stage" "$(basename "$dir")"
