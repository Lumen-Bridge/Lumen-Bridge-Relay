#!/usr/bin/env bash
# Builds the relay for linux/amd64 and deploys it over SSH.
#
# Usage:
#   tools/lm-relay/deploy/deploy-relay.sh --server relay.example.com --key ~/.ssh/deploy
#
# The remote installer stops the service, backs up the binary and SQLite
# database, installs the new binary, restarts the service and checks /healthz.
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
relay_root="$(cd "$script_dir/.." && pwd)"
repo_root="$(cd "$relay_root/../.." && pwd)"

server="${LM_RELAY_SERVER:-}"
user="${LM_RELAY_USER:-root}"
port="${LM_RELAY_PORT:-22}"
key="${LM_RELAY_KEY:-}"
remote_dir="${LM_RELAY_REMOTE_DIR:-/opt/lm-relay}"
service="${LM_RELAY_SERVICE:-lm-relay}"
db_path="${LM_RELAY_DB:-/var/lib/lm-relay/relay.db}"
backup_dir="${LM_RELAY_BACKUP_DIR:-/root/lm-relay-backups}"
health_url="${LM_RELAY_HEALTH_URL:-http://127.0.0.1:8787/healthz}"
binary="${LM_RELAY_BINARY:-$repo_root/dist/lm-relay-linux-amd64}"
skip_build=0
build_only=0

usage() {
  cat <<'EOF'
Usage: deploy-relay.sh --server HOST [options]

  --server HOST        SSH host (or LM_RELAY_SERVER)
  --user USER          SSH user (default root)
  --port PORT          SSH port (default 22)
  --key PATH           SSH private key (optional)
  --remote-dir PATH    install directory (default /opt/lm-relay)
  --service NAME       systemd service (default lm-relay)
  --db PATH            SQLite database (default /var/lib/lm-relay/relay.db)
  --backup-dir PATH    remote backups (default /root/lm-relay-backups)
  --health-url URL     health check (default http://127.0.0.1:8787/healthz)
  --binary PATH        use an existing linux/amd64 binary
  --skip-build         do not rebuild the binary
  --build-only         build and exit
  -h, --help           show this help
EOF
}

while (($#)); do
  case "$1" in
    --server) server="${2:-}"; shift 2 ;;
    --user) user="${2:-}"; shift 2 ;;
    --port) port="${2:-}"; shift 2 ;;
    --key) key="${2:-}"; shift 2 ;;
    --remote-dir) remote_dir="${2:-}"; shift 2 ;;
    --service) service="${2:-}"; shift 2 ;;
    --db) db_path="${2:-}"; shift 2 ;;
    --backup-dir) backup_dir="${2:-}"; shift 2 ;;
    --health-url) health_url="${2:-}"; shift 2 ;;
    --binary) binary="${2:-}"; shift 2 ;;
    --skip-build) skip_build=1; shift ;;
    --build-only) build_only=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage; exit 2 ;;
  esac
done

if [[ -z "$server" ]]; then
  echo "--server is required (or set LM_RELAY_SERVER)" >&2
  exit 2
fi

if [[ "$key" == "~/"* ]]; then
  key="$HOME/${key:2}"
fi

if ((!skip_build)); then
  if ! command -v go >/dev/null 2>&1; then
    echo "go not found in PATH" >&2
    exit 2
  fi
  mkdir -p "$(dirname "$binary")"
  echo "building relay for linux/amd64"
  (
    cd "$relay_root"
    GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o "$binary" ./cmd/relay
  )
fi

if [[ ! -f "$binary" ]]; then
  echo "binary not found: $binary" >&2
  exit 2
fi
if ((build_only)); then
  echo "built $binary"
  exit 0
fi

if ! command -v ssh >/dev/null 2>&1 || ! command -v scp >/dev/null 2>&1; then
  echo "ssh and scp are required" >&2
  exit 2
fi

ssh_opts=(-p "$port" -o BatchMode=yes -o StrictHostKeyChecking=accept-new)
scp_opts=(-P "$port" -o BatchMode=yes -o StrictHostKeyChecking=accept-new)
if [[ -n "$key" ]]; then
  ssh_opts+=(-i "$key")
  scp_opts+=(-i "$key")
fi

target="$user@$server"
stamp="$(date -u +%Y%m%d-%H%M%S)"
remote_binary="/tmp/lm-relay-$stamp"
remote_script="/tmp/lm-relay-install-$stamp.sh"

cleanup() {
  ssh "${ssh_opts[@]}" "$target" "rm -f '$remote_binary' '$remote_script'" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "checking $target"
ssh "${ssh_opts[@]}" "$target" "systemctl cat '$service' >/dev/null 2>&1" || {
  echo "cannot connect to $target or service $service not found" >&2
  exit 2
}

echo "uploading binary"
scp "${scp_opts[@]}" "$binary" "$target:$remote_binary"
scp "${scp_opts[@]}" "$script_dir/remote-install.sh" "$target:$remote_script"

echo "installing"
ssh "${ssh_opts[@]}" "$target" \
  "bash '$remote_script' --binary '$remote_binary' --remote-dir '$remote_dir' --service '$service' --db '$db_path' --backup-dir '$backup_dir' --health-url '$health_url'"
