#!/usr/bin/env bash
# Installs the relay self-update helper. Run as root from the repository:
#   sudo deploy/install-update.sh
set -euo pipefail

if [ "$(id -u)" != 0 ]; then
  echo "run as root: sudo $0" >&2
  exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
UNIT_DIR="$SCRIPT_DIR/systemd"
if [ ! -d "$UNIT_DIR" ]; then
  UNIT_DIR="$SCRIPT_DIR"
fi

install -m 0755 "$SCRIPT_DIR/lm-relay-update.sh" /usr/local/sbin/lm-relay-update
install -m 0644 "$UNIT_DIR/lm-relay-update.service" /etc/systemd/system/
install -m 0644 "$UNIT_DIR/lm-relay-update.path" /etc/systemd/system/

mkdir -p /var/lib/lm-relay
touch /var/lib/lm-relay/update.status /var/log/lm-relay-update.log
chown -R lm-relay:lm-relay /var/lib/lm-relay
chmod 0644 /var/lib/lm-relay/update.status
chgrp lm-relay /var/log/lm-relay-update.log
chmod 0640 /var/log/lm-relay-update.log

systemctl daemon-reload
systemctl enable --now lm-relay-update.path

echo "Installed. Add to /etc/lm-relay/relay.json:"
cat <<'JSON'
  "update_request_file": "/var/lib/lm-relay/update.request",
  "update_status_file": "/var/lib/lm-relay/update.status",
JSON
echo "Then restart lm-relay and reload the panel."
