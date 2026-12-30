#!/bin/bash
# Runs ON THE SERVER, started by the deploy job over SSH.
# Starts version $NEW_TAG, checks the site, and goes back to the old version if it is unhealthy.
set -euo pipefail
cd "${APP_DIR:-/opt/correctcode}"
F=docker-compose.deploy.yml
TRIES=${TRIES:-30}

set_tag() { sed -i '/^TAG=/d' .env; echo "TAG=$1" >> .env; export TAG="$1"; }
# -L follows the HTTPS redirect (a bare 301 is not "healthy"); -k because the
# certificate is for the domain, not localhost. Only the API's own reply counts.
healthy() {
  for _ in $(seq 1 "$TRIES"); do
    reply=$(curl -sfkL --max-time 5 http://localhost/api/health || true)
    if [[ "$reply" == *'"status":"ok"'* ]]; then return 0; fi
    sleep 2
  done
  return 1
}

OLD_TAG=$(sed -n 's/^TAG=//p' .env | tail -n 1)
if [ -f "$F" ]; then cp "$F" docker-compose.old.yml; fi

# Short-lived login: GITHUB_TOKEN expires when this job ends.
echo "$GH_TOKEN" | docker login ghcr.io -u "$GH_USER" --password-stdin
# Download everything first: if this fails, the running site has not been touched.
TAG=$NEW_TAG docker compose -f docker-compose.new.yml --profile sandboxes pull -q
docker logout ghcr.io

mv docker-compose.new.yml "$F"
set_tag "$NEW_TAG"
if docker compose -f "$F" up -d --remove-orphans && healthy; then
  echo "RESULT: ✅ Now running \`${NEW_TAG:0:7}\`"
else
  docker compose -f "$F" logs --tail 50 || true
  if [ -z "$OLD_TAG" ] || [ "$OLD_TAG" = "$NEW_TAG" ] || [ ! -f docker-compose.old.yml ]; then
    echo "RESULT: ❌ \`${NEW_TAG:0:7}\` is unhealthy and there is no older version to go back to"
    exit 1
  fi
  mv docker-compose.old.yml "$F"
  set_tag "$OLD_TAG"
  docker compose -f "$F" up -d --remove-orphans || true
  if healthy; then echo "RESULT: ↩️ \`${NEW_TAG:0:7}\` was unhealthy, went back to \`${OLD_TAG:0:7}\`"
  else echo "RESULT: ❌ \`${NEW_TAG:0:7}\` was unhealthy and going back to \`${OLD_TAG:0:7}\` failed too"; fi
  exit 1
fi

# Housekeeping. A problem here must not fail a healthy deploy.
(
  set +e
  prefix=$(sed -n 's/^IMAGE_PREFIX=//p' .env)
  for n in api nginx log-shipper sandbox-python sandbox-cpp; do
    # keep the running version, the previous one, and one more
    docker images --format '{{.Repository}}:{{.Tag}}' "$prefix-$n" |
      grep -vE ":(latest|$NEW_TAG|${OLD_TAG:-none})\$" | tail -n +2 | xargs -r docker rmi
  done
  docker image prune -f
  chmod +x backup.sh
  printf '#!/bin/sh\nexec /opt/correctcode/backup.sh\n' | sudo -n tee /etc/cron.daily/correctcode-backup >/dev/null &&
    sudo -n chmod 755 /etc/cron.daily/correctcode-backup
  newest=$(sudo -n find backups -name 'db-*.sql.gz' -size +1k -mtime -2 2>/dev/null | sort | tail -n 1)
  if [ -n "$newest" ]; then echo "RESULT: 💾 Latest backup: \`$newest\`"
  else echo "RESULT: ⚠️ No good database backup from the last 2 days"; fi
)
exit 0
