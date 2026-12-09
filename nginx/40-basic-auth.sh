#!/bin/sh
# Runs automatically before nginx starts (official image: /docker-entrypoint.d/).
# If BASIC_AUTH_PASSWORD is set, the whole site asks for a username/password.
# If it is empty (local development), the site stays open.
set -eu
mkdir -p /etc/nginx/auth
if [ -n "${BASIC_AUTH_PASSWORD:-}" ]; then
  user="${BASIC_AUTH_USER:-admin}"
  hash=$(printf '%s' "$BASIC_AUTH_PASSWORD" | mkpasswd -m sha512 --stdin)
  printf '%s:%s\n' "$user" "$hash" > /etc/nginx/auth/.htpasswd
  chmod 640 /etc/nginx/auth/.htpasswd
  chgrp nginx /etc/nginx/auth/.htpasswd
  cat > /etc/nginx/auth/auth.conf <<'CONF'
auth_basic "CorrectCode";
auth_basic_user_file /etc/nginx/auth/.htpasswd;
CONF
  echo "40-basic-auth: password login ENABLED for user '$user'"
else
  : > /etc/nginx/auth/auth.conf
  echo "40-basic-auth: BASIC_AUTH_PASSWORD empty, site is open (fine for local dev)"
fi
