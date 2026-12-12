#!/usr/bin/env bash
# Only run on a fresh GitHub-hosted CI VM.
set -euo pipefail
test "$GITHUB_ACTIONS" = true
test "$RUNNER_ENVIRONMENT" = github-hosted
tar xzf bin/chlovoid-server-linux-amd64.tar.gz -C "$RUNNER_TEMP"
cd "$RUNNER_TEMP/chlovoid-server-linux-amd64"
sudo ./install.sh
sudo systemd-analyze verify /etc/systemd/system/chlovoid.service
token=$(sudo cat /etc/chlovoid/token)
echo "::add-mask::$token"
url=http://127.0.0.1:8080/api/notes/projects/upgrade.md
curl -fsS -X PUT -H "Authorization: Bearer $token" -d '{"content":"upgrade-test"}' "$url"
sudo ./install.sh
curl -fsS -H "Authorization: Bearer $token" "$url" | grep -q upgrade-test
sudo find /var/lib/chlovoid -name 'upgrade-*.zip' | grep -q upgrade-
sudo systemctl stop chlovoid
