#!/bin/sh
# Runs automatically before nginx starts (official image: /docker-entrypoint.d/).
# Picks the server layout:
#   - DOMAIN set AND a Let's Encrypt certificate exists  -> HTTPS on 443,
#     port 80 only answers certificate challenges and redirects to https://
#   - otherwise                                         -> plain HTTP on 80
# Port 80 always serves /.well-known/acme-challenge/ so certbot can (re)issue
# the certificate without stopping the site.
set -eu
mkdir -p /etc/nginx/site
out=/etc/nginx/site/site.conf
cert="/etc/letsencrypt/live/${DOMAIN:-none}/fullchain.pem"
key="/etc/letsencrypt/live/${DOMAIN:-none}/privkey.pem"

acme='    location /.well-known/acme-challenge/ {
        auth_request off;
        root /var/www/certbot;
    }'

if [ -n "${DOMAIN:-}" ] && [ -f "$cert" ] && [ -f "$key" ]; then
  cat > "$out" <<CONF
server {
    listen 80;
    server_name ${DOMAIN};
${acme}
    location / {
        return 301 https://\$host\$request_uri;
    }
}

server {
    listen 443 ssl;
    http2 on;
    server_name ${DOMAIN};

    ssl_certificate     ${cert};
    ssl_certificate_key ${key};
    ssl_protocols       TLSv1.2 TLSv1.3;
    ssl_session_cache   shared:TLS:10m;
    ssl_session_timeout 1d;
    add_header Strict-Transport-Security "max-age=31536000" always;

    include /etc/nginx/app.conf;
}
CONF
  echo "41-tls: HTTPS ENABLED for ${DOMAIN}"
else
  cat > "$out" <<CONF
server {
    listen 80;
${acme}
    include /etc/nginx/app.conf;
}
CONF
  if [ -n "${DOMAIN:-}" ]; then
    echo "41-tls: DOMAIN=${DOMAIN} but no certificate yet, serving plain HTTP"
  else
    echo "41-tls: no DOMAIN set, serving plain HTTP (fine for local dev)"
  fi
fi
