#!/bin/bash
# ─────────────────────────────────────────────────────────────────────────────
# One-time server setup for CorrectCode (Ubuntu 22.04/24.04, ARM or x86).
#
# Use it in ONE of two ways (no laptop needed for either):
#   1. Oracle Cloud: paste this whole file into
#      "Create instance → Show advanced options → Management →
#       Initialization script → Paste cloud-init script".
#      (AWS EC2: "Advanced details → User data".)
#   2. Or run it on an existing server:  sudo bash server-setup.sh
#
# What it does: installs Docker, opens port 80 in the OS firewall,
# creates /opt/correctcode/.env with random secrets. That's it — GitHub
# Actions then deploys the app to this server on every push to main.
# Safe to run more than once.
# ─────────────────────────────────────────────────────────────────────────────
set -euo pipefail

# ======= EDIT THESE TWO LINES BEFORE PASTING =======
GITHUB_USER="negi30"                    # owner of the GitHub repo (lowercase is fine)
BASIC_AUTH_PASSWORD=""                   # website password; leave empty to auto-generate
# ====================================================

APP_DIR=/opt/correctcode
APP_USER=ubuntu                          # default user on Oracle/AWS Ubuntu images
id "$APP_USER" >/dev/null 2>&1 || APP_USER=$(id -un 1000 2>/dev/null || echo root)

log() { echo "[correctcode-setup] $*"; }

# ---- 1. Docker (official convenience script) ----
if ! command -v docker >/dev/null 2>&1; then
  log "installing Docker..."
  curl -fsSL https://get.docker.com | sh
fi
systemctl enable --now docker
usermod -aG docker "$APP_USER" || true

# ---- 2. OS firewall: Oracle's Ubuntu images REJECT everything except SSH ----
if command -v iptables >/dev/null 2>&1; then
  for port in 80 443; do
    if ! iptables -C INPUT -p tcp --dport "$port" -m state --state NEW -j ACCEPT 2>/dev/null; then
      log "opening TCP $port in iptables..."
      iptables -I INPUT 1 -p tcp --dport "$port" -m state --state NEW -j ACCEPT
    fi
  done
  if command -v netfilter-persistent >/dev/null 2>&1; then
    netfilter-persistent save
  fi
fi

# ---- 2b. Small servers (e.g. the free 1 GB AMD micro): add 2 GB swap ----
mem_mb=$(awk '/MemTotal/ {print int($2/1024)}' /proc/meminfo)
if [ "$mem_mb" -lt 2048 ] && [ ! -f /swapfile ]; then
  log "only ${mem_mb} MB RAM: adding 2 GB swap..."
  fallocate -l 2G /swapfile && chmod 600 /swapfile && mkswap /swapfile >/dev/null && swapon /swapfile
  echo "/swapfile none swap sw 0 0" >> /etc/fstab
fi
SANDBOXES=4
[ "$mem_mb" -lt 2048 ] && SANDBOXES=1   # run one untrusted program at a time

# ---- 3. App directory + secrets (only created once, never overwritten) ----
mkdir -p "$APP_DIR"
if [ ! -f "$APP_DIR/.env" ]; then
  log "writing $APP_DIR/.env with random secrets..."
  [ -n "$BASIC_AUTH_PASSWORD" ] || BASIC_AUTH_PASSWORD=$(openssl rand -base64 18 | tr -d '/+=' | cut -c1-20)
  owner=$(echo "$GITHUB_USER" | tr '[:upper:]' '[:lower:]')
  cat > "$APP_DIR/.env" <<EOF
IMAGE_PREFIX=ghcr.io/${owner}/correctcode
TAG=latest
HTTP_PORT=80
HTTPS_PORT=443
DOMAIN=
POSTGRES_USER=judge
POSTGRES_DB=judgedb
POSTGRES_PASSWORD=$(openssl rand -hex 24)
BASIC_AUTH_USER=admin
BASIC_AUTH_PASSWORD=${BASIC_AUTH_PASSWORD}
SESSION_SECRET=$(openssl rand -hex 32)
MAX_CONCURRENT_SANDBOXES=${SANDBOXES}
EOF
  chmod 600 "$APP_DIR/.env"
fi
chown -R "$APP_USER":"$APP_USER" "$APP_DIR"

# ---- 4. Nightly database backup (keeps the last 7 days on the server) ----
cat > /etc/cron.daily/correctcode-backup <<'EOF'
#!/bin/sh
set -e
mkdir -p /opt/correctcode/backups
cd /opt/correctcode
[ -f docker-compose.deploy.yml ] || exit 0
. ./.env
docker compose -f docker-compose.deploy.yml exec -T postgres \
  pg_dump -U "$POSTGRES_USER" "$POSTGRES_DB" | gzip > "backups/db-$(date +%F).sql.gz"
find backups -name 'db-*.sql.gz' -mtime +7 -delete
EOF
chmod 755 /etc/cron.daily/correctcode-backup

# ---- 5. Daily HTTPS certificate renewal (does nothing until DOMAIN is set) ----
cat > /etc/cron.daily/correctcode-cert-renew <<'EOF'
#!/bin/sh
set -e
cd /opt/correctcode
[ -f docker-compose.deploy.yml ] || exit 0
. ./.env
[ -n "${DOMAIN:-}" ] || exit 0
docker compose -f docker-compose.deploy.yml run --rm certbot renew -q --webroot -w /var/www/certbot
docker compose -f docker-compose.deploy.yml exec -T nginx nginx -s reload
EOF
chmod 755 /etc/cron.daily/correctcode-cert-renew

log "done. Website login -> user: admin  (password is in $APP_DIR/.env)"
log "next: add DEPLOY_HOST + DEPLOY_SSH_KEY secrets in GitHub and push to main."
