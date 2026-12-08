#!/usr/bin/env bash
#
# Installs the Lumen Bridge relay on an Ubuntu/Debian VPS.
#
# It builds the relay from this repository, creates a system user, writes
# /etc/lm-relay/relay.json, installs a systemd unit, configures nginx and
# obtains a Let's Encrypt certificate.
#
# Run as root from the lm-relay source directory:
#
#   ./deploy/install-relay.sh \
#       --domain ai-colib.example.com \
#       --email admin@example.com
#
# Options:
#   --domain DOMAIN       public domain (required)
#   --email EMAIL         Let's Encrypt contact (default admin@DOMAIN)
#   --panel-path PATH     admin panel path (default /<random>/panel)
#   --admin-password PASS initial admin password (default random)
#   --source DIR          lm-relay source (default: parent of this script)
#   --no-certbot          skip TLS/certbot (HTTP only; for testing)
#   --force               overwrite an existing relay.json
#   -h, --help            show this help

set -euo pipefail

DOMAIN=""
EMAIL=""
PANEL_PATH=""
ADMIN_PASSWORD=""
SOURCE=""
NO_CERTBOT=0
FORCE=0

info()  { printf '\033[1;36m%s\033[0m\n' "$*"; }
warn()  { printf '\033[1;33m%s\033[0m\n' "$*" >&2; }
fail()  { printf '\033[1;31m%s\033[0m\n' "$*" >&2; exit 1; }

usage() {
  sed -n '3,25p' "$0" | sed 's/^# \{0,1\}//'
}

while [ $# -gt 0 ]; do
  case "$1" in
    --domain)         DOMAIN="${2:-}"; shift 2 ;;
    --email)          EMAIL="${2:-}"; shift 2 ;;
    --panel-path)     PANEL_PATH="${2:-}"; shift 2 ;;
    --admin-password) ADMIN_PASSWORD="${2:-}"; shift 2 ;;
    --source)         SOURCE="${2:-}"; shift 2 ;;
    --no-certbot)     NO_CERTBOT=1; shift ;;
    --force)          FORCE=1; shift ;;
    -h|--help)        usage; exit 0 ;;
    *)                fail "Unknown option: $1" ;;
  esac
done

[ "$(id -u)" -eq 0 ] || fail "Run as root."
[ -n "$DOMAIN" ] || fail "--domain is required."
[ -n "$EMAIL" ] || EMAIL="admin@$DOMAIN"

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
[ -n "$SOURCE" ] || SOURCE="$(cd -- "$SCRIPT_DIR/.." && pwd)"
[ -f "$SOURCE/go.mod" ] || fail "Not a lm-relay source tree: $SOURCE"

export DEBIAN_FRONTEND=noninteractive

info "Installing packages…"
apt-get update -qq
apt-get install -y --no-install-recommends \
  ca-certificates curl nginx certbot python3-certbot-nginx \
  golang-go python3 openssl

GO_BIN="$(command -v go || true)"
if [ -z "$GO_BIN" ]; then
  fail "Go is not installed after apt-get."
fi
GO_VERSION="$("$GO_BIN" version | awk '{print $3}')"
info "Go: $GO_VERSION"

if ! id -u lm-relay >/dev/null 2>&1; then
  info "Creating lm-relay user…"
  useradd --system --home /opt/lm-relay --shell /usr/sbin/nologin lm-relay
fi

install -d -o lm-relay -g lm-relay -m 0750 /opt/lm-relay /opt/lm-relay/data
install -d -o root -g lm-relay -m 0750 /etc/lm-relay

info "Building relay…"
BUILD_DIR="$(mktemp -d)"
trap 'rm -rf "$BUILD_DIR"' EXIT
(
  cd "$SOURCE"
  CGO_ENABLED=0 "$GO_BIN" build -trimpath -ldflags="-s -w" \
    -o "$BUILD_DIR/relay" ./cmd/relay
)
install -m 0755 "$BUILD_DIR/relay" /opt/lm-relay/relay

CONFIG=/etc/lm-relay/relay.json
if [ -f "$CONFIG" ] && [ "$FORCE" -eq 0 ]; then
  info "Keeping existing $CONFIG."
  PANEL_PATH="$(python3 - "$CONFIG" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as f:
    d = json.load(f)
print(d.get("panel_path") or "")
PY
)"
  ADMIN_PASSWORD="$(python3 - "$CONFIG" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as f:
    d = json.load(f)
print(d.get("admin_password") or "")
PY
)"
else
  if [ -z "$PANEL_PATH" ]; then
    PANEL_PATH="/$(openssl rand -hex 9)/panel"
  fi
  case "$PANEL_PATH" in
    /*) ;;
    *) PANEL_PATH="/$PANEL_PATH" ;;
  esac
  if [ -z "$ADMIN_PASSWORD" ]; then
    ADMIN_PASSWORD="$(openssl rand -hex 18)"
  fi
  info "Writing $CONFIG…"
  python3 - "$CONFIG" "$DOMAIN" "$PANEL_PATH" "$ADMIN_PASSWORD" <<'PY'
import json, sys
path, domain, panel_path, password = sys.argv[1:5]
cfg = {
    "listen": "127.0.0.1:8787",
    "max_body_bytes": 16777216,
    "response_timeout": "5m",
    "max_streams": 64,
    "rate_per_second": 20,
    "rate_burst": 40,
    "db_path": "/opt/lm-relay/data/relay.db",
    "panel_enabled": True,
    "panel_listen": "127.0.0.1:8788",
    "panel_path": panel_path,
    "public_url": f"https://{domain}",
    "cookie_secure": True,
    "panel_session_hours": 24,
    "admin_user": "admin",
    "admin_password": password,
    "allow_enrollment": True,
    "max_devices_per_user": 5,
    "devices": {},
}
with open(path, "w", encoding="utf-8") as f:
    json.dump(cfg, f, indent=2, ensure_ascii=False)
    f.write("\n")
PY
  chown root:lm-relay "$CONFIG"
  chmod 0640 "$CONFIG"
fi

if [ -z "$PANEL_PATH" ]; then
  PANEL_PATH="/panel"
fi

info "Writing systemd unit…"
cat >/etc/systemd/system/lm-relay.service <<'UNIT'
[Unit]
Description=Lumen Bridge relay
Documentation=https://github.com/Lumen-Bridge/Lumen-Bridge-Relay
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=lm-relay
Group=lm-relay
WorkingDirectory=/opt/lm-relay
ExecStart=/opt/lm-relay/relay -config /etc/lm-relay/relay.json
Restart=always
RestartSec=3
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=strict
ProtectHome=yes
ReadWritePaths=/opt/lm-relay/data

[Install]
WantedBy=multi-user.target
UNIT

systemctl daemon-reload
systemctl enable --now lm-relay
systemctl restart lm-relay

info "Configuring nginx…"
mkdir -p /var/www/html/.well-known/acme-challenge
chown -R www-data:www-data /var/www/html

write_http_config() {
  cat >/etc/nginx/conf.d/lm-relay.conf <<EOF
server {
    listen 80;
    server_name $DOMAIN;

    location /.well-known/acme-challenge/ {
        root /var/www/html;
    }

    location / {
        return 301 https://\$host\$request_uri;
    }
}
EOF
}

write_http_config
nginx -t
systemctl enable --now nginx
systemctl reload nginx

if [ "$NO_CERTBOT" -eq 0 ]; then
  info "Obtaining a Let's Encrypt certificate for $DOMAIN…"
  if ! certbot certonly --webroot -w /var/www/html -d "$DOMAIN" \
      --non-interactive --agree-tos --email "$EMAIL" \
      --keep-until-expiring; then
    warn "certbot failed. The relay is running, but HTTPS is not configured."
    warn "Check DNS/ports, then run:"
    warn "  certbot certonly --webroot -w /var/www/html -d $DOMAIN --email $EMAIL"
    exit 1
  fi

  PANEL_NGINX_PATH="${PANEL_PATH#/}"
  PANEL_NGINX_PATH="${PANEL_NGINX_PATH%/}"
  TMP_NGINX="$(mktemp)"
  {
    cat <<EOF
server {
    listen 80;
    server_name $DOMAIN;

    location /.well-known/acme-challenge/ {
        root /var/www/html;
    }

    location / {
        return 301 https://\$host\$request_uri;
    }
}
EOF
    sed -e "s/lm\.example\.com/$DOMAIN/g" \
        -e "s#CHANGE_PANEL_PATH#$PANEL_NGINX_PATH#g" \
        "$SOURCE/deploy/nginx/lm-relay.conf"
  } >"$TMP_NGINX"
  install -m 0644 "$TMP_NGINX" /etc/nginx/conf.d/lm-relay.conf
  rm -f "$TMP_NGINX"
else
  warn "Skipping certbot; nginx is HTTP-only."
fi

if command -v ufw >/dev/null 2>&1 && ufw status | grep -q "Status: active"; then
  info "Opening firewall ports…"
  ufw allow 80/tcp >/dev/null || true
  ufw allow 443/tcp >/dev/null || true
fi

if [ "$NO_CERTBOT" -eq 0 ]; then
  nginx -t
  systemctl reload nginx
fi

PANEL_URL="https://$DOMAIN$PANEL_PATH/"
CREDS=/root/lm-relay-credentials.txt
umask 077
cat >"$CREDS" <<EOF
Domain: $DOMAIN
Panel: $PANEL_URL
User: admin
Password: $ADMIN_PASSWORD
Config: $CONFIG
EOF
chmod 600 "$CREDS"

info "Relay status:"
systemctl --no-pager --lines=0 status lm-relay || true
info "Done."
printf '  Panel:    %s\n' "$PANEL_URL"
printf '  User:     admin\n'
printf '  Password: %s\n' "$ADMIN_PASSWORD"
printf '  Credentials file: %s\n' "$CREDS"
printf '\nNext: open the panel, create a user, copy the one-time code and run\n'
printf '  lm-relay-agent enroll --relay https://%s --code CODE --config ~/.config/lm-computer/relay-agent.json\n' "$DOMAIN"
