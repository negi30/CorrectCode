# Production nginx image: config + website are BAKED IN (no bind mounts).
# Build context is the repo root:  docker build -f nginx/Dockerfile .
FROM nginx:1.27-alpine
# Security fixes released after the base image was built (found by the Trivy scan).
RUN apk upgrade --no-cache
COPY nginx/nginx.conf /etc/nginx/nginx.conf
COPY nginx/app.conf /etc/nginx/app.conf
COPY --chmod=755 nginx/40-basic-auth.sh /docker-entrypoint.d/40-basic-auth.sh
COPY --chmod=755 nginx/41-tls.sh /docker-entrypoint.d/41-tls.sh
COPY frontend/ /usr/share/nginx/html/
