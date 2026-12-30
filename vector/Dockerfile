# Log-shipper sidecar with its pipeline config baked in (no bind mount needed).
FROM timberio/vector:0.39.0-alpine
# Security fixes released after the base image was built (found by the Trivy scan).
RUN apk upgrade --no-cache
COPY vector.yaml /etc/vector/vector.yaml
CMD ["--config", "/etc/vector/vector.yaml"]
