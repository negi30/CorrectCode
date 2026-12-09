# Runtime image for untrusted Python code.
# coreutils adds GNU `timeout` and `date +%N` (nanosecond timing).
FROM python:3.12-alpine
RUN apk add --no-cache coreutils \
 && adduser -D -u 1000 sandbox
USER 1000:1000
WORKDIR /tmp
