#!/bin/bash
# Nightly database backup. The deploy job installs it on the server; cron runs it as root.
# A backup only counts if pg_dump succeeded AND the file is complete, so a failure
# never leaves a broken file behind and never deletes the older, good ones.
set -euo pipefail
cd "${APP_DIR:-/opt/correctcode}"
mkdir -p backups
. ./.env
out="backups/db-$(date +%F).sql.gz"
trap 'rm -f "$out.tmp"' EXIT

docker compose -f docker-compose.deploy.yml exec -T postgres \
  pg_dump -U "$POSTGRES_USER" "$POSTGRES_DB" </dev/null | gzip > "$out.tmp"
gzip -t "$out.tmp"
# pg_dump writes this line last, so it proves the dump was not cut short
ending=$(gunzip -c "$out.tmp" | tail -n 5)
if [[ "$ending" != *"PostgreSQL database dump complete"* ]]; then
  echo "backup FAILED: the dump is incomplete" >&2
  exit 1
fi
chmod 600 "$out.tmp"
mv "$out.tmp" "$out"
find backups -name 'db-*.sql.gz' -mtime +7 -delete
echo "backup ok: $out ($(wc -c < "$out") bytes)"
