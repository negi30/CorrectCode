# syntax=docker/dockerfile:1

# ---------- Stage 1: build a fully static Go binary ----------
# Runs on the BUILD machine's native CPU and cross-compiles for the target
# (amd64 or arm64), so multi-arch builds in CI stay fast (no emulation).
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /src

# Copy only the dependency files first so this layer is cached
# until go.mod / go.sum actually change.
COPY go.mod go.sum ./
RUN go mod download

COPY *.go ./
# CGO_ENABLED=0 -> no libc dependency, binary runs on "scratch"/distroless.
# -s -w strips debug symbols to shrink the binary.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /judge-api .

# ---------- Stage 2: tiny, shell-less, non-root runtime ----------
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /judge-api /judge-api
USER 65532:65532
EXPOSE 8080
# No curl/sh in distroless, so the binary checks its own health.
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 \
  CMD ["/judge-api", "-healthcheck"]
ENTRYPOINT ["/judge-api"]
