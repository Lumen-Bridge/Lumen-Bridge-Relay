#!/usr/bin/env bash
# Installs an uploaded relay binary on a Linux host.
#
# The script is uploaded and run by deploy-relay.sh / deploy-relay.ps1. It stops
# the service, backs up the binary and SQLite database, replaces the binary,
# starts the service and verifies the health endpoint. On failure it restores
# the previous binary and starts the service again.
set -euo pipefail

binary=""
remote_dir="/opt/lm-relay"
service="lm-relay"
db_path="/var/lib/lm-relay/relay.db"
backup_dir="/root/lm-relay-backups"
health_url="http://127.0.0.1:8787/healthz"

usage() {
  cat <<'EOF'
Usage: remote-install.sh --binary PATH [options]

  --binary PATH        uploaded relay binary
  --remote-dir PATH    install directory (default /opt/lm-relay)
  --service NAME       systemd service (default lm-relay)
  --db PATH            SQLite database (default /var/lib/lm-relay/relay.db)
  --backup-dir PATH    binary/database backups (default /root/lm-relay-backups)
  --health-url URL     health check (default http://127.0.0.1:8787/healthz)
EOF
}

while (($#)); do
  case "$1" in
    --binary) binary="${2:-}"; shift 2 ;;
    --remote-dir) remote_dir="${2:-}"; shift 2 ;;
    --service) service="${2:-}"; shift 2 ;;
    --db) db_path="${2:-}"; shift 2 ;;
    --backup-dir) backup_dir="${2:-}"; shift 2 ;;
    --health-url) health_url="${2:-}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage; exit 2 ;;
  esac
done

if [[ -z "$binary" || ! -f "$binary" ]]; then
  echo "relay binary not found: ${binary:-<empty>}" >&2
  exit 2
fi

sudo=()
if ((EUID != 0)); then
  if ! command -v sudo >/dev/null 2>&1; then
    echo "run as root or install sudo" >&2
    exit 2
  fi
  sudo=(sudo)
fi

if ! "${sudo[@]}" systemctl cat "$service" >/dev/null 2>&1; then
  echo "systemd service not found: $service" >&2
  exit 2
fi

install_path="$remote_dir/lm-relay"
if [[ ! -d "$remote_dir" ]]; then
  echo "remote directory not found: $remote_dir" >&2
  exit 2
fi
if [[ ! -f "$install_path" ]]; then
  echo "installed relay not found: $install_path" >&2
  exit 2
fi

stamp="$(date -u +%Y%m%d-%H%M%S)"
mkdir -p "$backup_dir"
binary_backup="$backup_dir/lm-relay.bak-$stamp"
db_backup="$backup_dir/relay-$stamp.db"

echo "stopping $service"
"${sudo[@]}" systemctl stop "$service" || true

echo "backing up binary to $binary_backup"
cp -a "$install_path" "$binary_backup"

if [[ -f "$db_path" ]]; then
  echo "backing up database to $db_backup"
  cp -a "$db_path" "$db_backup"
  if [[ -f "$db_path-wal" ]]; then cp -a "$db_path-wal" "$db_backup-wal"; fi
  if [[ -f "$db_path-shm" ]]; then cp -a "$db_path-shm" "$db_backup-shm"; fi
fi

echo "installing $binary"
"${sudo[@]}" install -m 0755 "$binary" "$install_path"

started=0
healthy=0
if "${sudo[@]}" systemctl start "$service"; then
  started=1
fi

if ((started)); then
  for _ in $(seq 1 20); do
    if "${sudo[@]}" systemctl is-active --quiet "$service"; then
      if command -v curl >/dev/null 2>&1; then
        if curl -fsS --max-time 5 "$health_url" >/dev/null 2>&1; then
          healthy=1
          break
        fi
      else
        # Without curl just accept an active service.
        healthy=1
        break
      fi
    fi
    sleep 0.5
  done
fi

if ((!healthy)); then
  echo "health check failed, rolling back" >&2
  cp -a "$binary_backup" "$install_path"
  "${sudo[@]}" systemctl restart "$service" || true
  echo "previous binary restored; database backup: $db_backup" >&2
  exit 1
fi

if [[ "$binary" == /tmp/* ]]; then
  rm -f "$binary"
fi

echo "relay deployed"
echo "  binary:  $install_path"
echo "  backup:  $binary_backup"
echo "  database backup: $db_backup"
"${sudo[@]}" systemctl --no-pager --full status "$service" | sed -n '1,6p' || true
