#!/usr/bin/env bash
# Uses only a disposable anonymous volume in a local CI container.
set -euo pipefail
token=$(openssl rand -hex 32)
id=$(docker run -d --read-only --memory=128m --cap-drop=ALL \
  -e "CHLOVOID_TOKEN=$token" -p 127.0.0.1::8080 \
  --tmpfs /data/vault/assets:rw,size=64k,uid=65532,gid=65532 \
  chlovoid:test)
trap 'docker logs "$id"; docker rm -fv "$id" >/dev/null' EXIT
root="http://$(docker port "$id" 8080/tcp | head -1)"
curl -fsS --retry 15 --retry-delay 1 --retry-connrefused "$root/readyz"
docker exec "$id" /chlovoid-server -check
test "$(curl -s -o /dev/null -w '%{http_code}' "$root/api/memos")" = 401
auth="Authorization: Bearer $token"
curl -fsS -H "$auth" -X PUT -d '{"content":"kept"}' "$root/api/notes/projects/check.md"
# A real ENOSPC on the small tmpfs must not corrupt other files.
dd if=/dev/zero of="$RUNNER_TEMP/too-large.bin" bs=1024 count=256
code=$(curl -sS -o /dev/null -w '%{http_code}' -H "$auth" -F "file=@$RUNNER_TEMP/too-large.bin" "$root/api/assets")
test "$code" = 507
curl -fsS -H "$auth" "$root/api/notes/projects/check.md" | grep -q kept
curl -fsS "$root/readyz"
