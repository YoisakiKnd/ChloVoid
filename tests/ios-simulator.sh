#!/usr/bin/env bash
set -euo pipefail
simulator=$1
bundle=$2
data="$(xcrun simctl get_app_container "$simulator" "$bundle" data)"
work="$(mktemp -d)"
run_stage() {
  local mode="$1" marker="$data/Documents/$1.result"
  SIMCTL_CHILD_CHLOVOID_CI_SYNC="$mode" xcrun simctl launch --terminate-running-process "$simulator" "$bundle"
  for _ in {1..60}; do
    if test -f "$marker"; then
      cat "$marker"
      grep -qx 'passed' "$marker"
      return
    fi
    sleep 1
  done
  echo "Simulator check timed out in $mode" >&2
  exit 1
}
run_stage offline
xcrun simctl terminate "$simulator" "$bundle"
CHLOVOID_TOKEN=simulator-fixture bin/chlovoid-server -listen 127.0.0.1:18437 \
  -vault "$work/vault" -state "$work/state" &
pid=$!
trap 'kill "$pid" 2>/dev/null || true' EXIT
curl -fsS --retry 15 --retry-connrefused --retry-delay 1 http://127.0.0.1:18437/ >/dev/null
run_stage online
grep -qx durable "$work/vault/projects/simulator.md"
test "$(grep -h -c '^<!-- memo:' "$work"/vault/memos/*.md)" = 1
test "$(find "$work/vault/assets" -name '*.jpg' | wc -l)" -eq 1
