#!/usr/bin/env bash
# Downloads the latest relay release, verifies its SHA-256, replaces the binary
# and restarts the service. Runs as root from lm-relay-update.service, triggered
# by lm-relay-update.path when the panel writes a request file.
#
# The relay process itself is unprivileged and cannot replace /opt/lm-relay, so
# this script is the only part that needs root.
set -euo pipefail

REPO="${LM_RELAY_UPDATE_REPO:-Lumen-Bridge/Lumen-Bridge-Relay}"
SERVICE="${LM_RELAY_UPDATE_SERVICE:-lm-relay}"
BINARY="${LM_RELAY_UPDATE_BINARY:-/opt/lm-relay/lm-relay}"
REQUEST="${LM_RELAY_UPDATE_REQUEST:-/var/lib/lm-relay/update.request}"
STATUS="${LM_RELAY_UPDATE_STATUS:-/var/lib/lm-relay/update.status}"
HEALTH="${LM_RELAY_UPDATE_HEALTH:-http://127.0.0.1:8787/healthz}"
LOG="${LM_RELAY_UPDATE_LOG:-/var/log/lm-relay-update.log}"

mkdir -p "$(dirname "$STATUS")" "$(dirname "$LOG")"
touch "$STATUS" "$LOG"
exec >>"$LOG" 2>&1

status() {
  printf '%s %s\n' "$(date -Is)" "$*" >"$STATUS"
  echo "$*"
}

echo "=== $(date -Is) запрос на обновление"
status "начало"

# Remove the trigger first so the path unit cannot loop on failures.
rm -f "$REQUEST"

exec 9>"$(dirname "$STATUS")/update.lock"
if ! flock -n 9; then
  status "обновление уже выполняется"
  exit 0
fi

api="https://api.github.com/repos/$REPO/releases/latest"
CURL=(curl -fsSL --connect-timeout 15 --max-time 300 --retry 3 --retry-delay 3)
json="$("${CURL[@]}" -H 'User-Agent: lm-relay-updater' "$api")"
tag="$(printf '%s' "$json" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -1)"
if [ -z "$tag" ]; then
  status "не удалось прочитать тег последнего релиза"
  exit 1
fi
version="${tag#v}"
asset="lm-relay-${version}-linux-amd64"
url="https://github.com/$REPO/releases/download/$tag/$asset"
sums_url="https://github.com/$REPO/releases/download/$tag/SHA256SUMS"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
if ! "${CURL[@]}" -o "$tmp/relay" "$url"; then
  status "не удалось скачать $asset"
  exit 1
fi
if ! "${CURL[@]}" -o "$tmp/SHA256SUMS" "$sums_url"; then
  status "не удалось скачать SHA256SUMS для $tag"
  exit 1
fi
expected="$(awk -v name="$asset" '$2==name{print $1}' "$tmp/SHA256SUMS")"
if [ -z "$expected" ]; then
  status "в SHA256SUMS нет записи для $asset"
  exit 1
fi
actual="$(sha256sum "$tmp/relay" | cut -d' ' -f1)"
if [ "$expected" != "$actual" ]; then
  status "контрольная сумма не совпала: ожидалась $expected, получена $actual"
  exit 1
fi

if cmp -s "$tmp/relay" "$BINARY"; then
  status "уже установлена $version"
  exit 0
fi

backup="${BINARY}.bak-$(date +%Y%m%d-%H%M%S)"
cp -p "$BINARY" "$backup"
install -m 0755 "$tmp/relay" "${BINARY}.new"
mv -f "${BINARY}.new" "$BINARY"

systemctl restart "$SERVICE"
healthy=0
for _ in $(seq 1 20); do
  if curl -fsS --max-time 2 "$HEALTH" >/dev/null 2>&1; then
    healthy=1
    break
  fi
  sleep 1
done

if [ "$healthy" = 1 ]; then
  status "обновлено до $version (бэкап $(basename "$backup"))"
  exit 0
fi

status "обновление до $version не прошло проверку, откат"
cp -p "$backup" "$BINARY"
systemctl restart "$SERVICE"
exit 1
