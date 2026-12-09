# Runtime image for untrusted C++ code (~200 MB vs ~1.4 GB for the official gcc image).
FROM alpine:3.20
RUN apk add --no-cache g++ coreutils \
 && adduser -D -u 1000 sandbox
USER 1000:1000
WORKDIR /box
