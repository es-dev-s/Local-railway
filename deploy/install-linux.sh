#!/usr/bin/env bash
set -euo pipefail

# Mase production installer for Ubuntu/Debian Linux.
# Usage: sudo ./deploy/install-linux.sh

MASE_USER="${MASE_USER:-$SUDO_USER}"
MASE_HOME="$(getent passwd "$MASE_USER" | cut -d: -f6)"
MASE_DIR="${MASE_DIR:-$MASE_HOME/mase-server}"
ENV_FILE="/etc/mase/mase.env"

if [[ "${EUID:-$(id -u)}" -ne 0 ]]; then
  echo "Run as root: sudo $0"
  exit 1
fi

echo "==> Installing system dependencies..."
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y nginx git curl ca-certificates libcap2-bin

if ! command -v node >/dev/null 2>&1; then
  curl -fsSL https://deb.nodesource.com/setup_22.x | bash -
  apt-get install -y nodejs
fi

if ! command -v mkcert >/dev/null 2>&1; then
  apt-get install -y libnss3-tools
  curl -fsSL https://dl.filippo.io/mkcert/latest?for=linux/amd64 -o /usr/local/bin/mkcert
  chmod +x /usr/local/bin/mkcert
fi

echo "==> Stopping system nginx (Mase manages its own nginx on 80/443)..."
systemctl disable nginx 2>/dev/null || true
systemctl stop nginx 2>/dev/null || true

if ! command -v go >/dev/null 2>&1; then
  apt-get install -y golang-go
fi

echo "==> Building mase-server..."
if [[ ! -d "$MASE_DIR" ]]; then
  echo "Clone or copy mase-server to $MASE_DIR first."
  exit 1
fi
cd "$MASE_DIR"
sudo -u "$MASE_USER" go build -o bin/mase-server ./cmd/server

echo "==> Installing config..."
mkdir -p /etc/mase
if [[ ! -f "$ENV_FILE" ]]; then
  cp deploy/mase.env.production "$ENV_FILE"
  chown root:root "$ENV_FILE"
  chmod 644 "$ENV_FILE"
  echo "Edit $ENV_FILE then: sudo systemctl restart mase-server"
fi

mkdir -p "$MASE_HOME/.mase"
cp deploy/mase.env.production "$MASE_HOME/.mase/mase.env"
chown -R "$MASE_USER:$MASE_USER" "$MASE_HOME/.mase"

echo "==> Installing systemd service..."
sed "s|__MASE_USER__|$MASE_USER|g; s|__MASE_HOME__|$MASE_HOME|g; s|__MASE_DIR__|$MASE_DIR|g" \
  deploy/mase-server.service > /etc/systemd/system/mase-server.service
systemctl daemon-reload
systemctl enable mase-server

echo "==> Allow binding to 80/443 without root..."
setcap 'cap_net_bind_service=+ep' "$MASE_DIR/bin/mase-server" 2>/dev/null || true
NGINX_BIN="$(command -v nginx)"
setcap 'cap_net_bind_service=+ep' "$NGINX_BIN" 2>/dev/null || true

echo "==> Opening firewall (if ufw active)..."
if command -v ufw >/dev/null 2>&1 && ufw status | grep -q "Status: active"; then
  ufw allow 80/tcp
  ufw allow 443/tcp
  ufw allow 8081/tcp
fi

echo "==> Starting Mase..."
systemctl restart mase-server
sleep 2
systemctl status mase-server --no-pager || true

echo ""
echo "Done. Next steps:"
echo "  1. DNS: *.salesradar.live -> $(hostname -I | awk '{print $1}')"
echo "  2. Edit $ENV_FILE if needed"
echo "  3. Desktop app .env: VITE_MASE_SERVER_URL=http://YOUR_SERVER_IP:8081"
echo "  4. Deploy apps from the Mase desktop UI"
