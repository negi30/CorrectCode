#!/bin/sh
# Runs automatically before nginx starts (official image: /docker-entrypoint.d/).
# If BASIC_AUTH_PASSWORD is set, every page and API call needs a login.
# nginx asks the API (/api/auth/check) whether the session cookie is valid;
# if not, pages redirect to the /login screen and API calls get a 401.
# If it is empty (local development), the site stays open.
set -eu
mkdir -p /etc/nginx/auth
if [ -n "${BASIC_AUTH_PASSWORD:-}" ]; then
  cat > /etc/nginx/auth/auth.conf <<'CONF'
auth_request /_auth;
error_page 401 = @login;
CONF
  echo "40-basic-auth: login ENABLED for user '${BASIC_AUTH_USER:-admin}'"
else
  : > /etc/nginx/auth/auth.conf
  echo "40-basic-auth: BASIC_AUTH_PASSWORD empty, site is open (fine for local dev)"
fi
