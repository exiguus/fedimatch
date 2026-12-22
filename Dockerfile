# Multi-stage Dockerfile
# Builder: compile the Go binary
FROM golang:1.26.2-trixie AS builder
WORKDIR /src
COPY . .
RUN go mod download

# Build a static, optimized Go binary (CGO disabled)
RUN CGO_ENABLED=0 GOOS=linux \
    go build -trimpath -ldflags="-s -w" -o /fedimatch ./cmd/fedimatch
RUN chmod +x /fedimatch || true

### Final image: debian-based runtime
FROM debian:trixie-slim AS runtime

# Install CA certificates (TLS to fediverse instances) and curl (healthcheck)
RUN apt-get update \
    && apt-get upgrade -y \
    && apt-get autoremove -y \
    && apt-get install -y --no-install-recommends ca-certificates curl \
    && apt-get clean \
    && rm -rf /var/lib/apt/lists/*

COPY --from=builder /fedimatch /usr/local/bin/fedimatch

# Ensure TLS libs in Go find the CA bundle
ENV SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt

# Storage directory: host-mounted (see docker-compose.yml). All persistent
# markdown data lives here; the path can be overridden via FEDIMATCH_DATA_DIR.
ENV FEDIMATCH_DATA_DIR=/data
RUN mkdir -p /data && chown 1000:1000 /data

# Default runtime environment variables (fallbacks only). Real configuration
# is injected at runtime from the gitignored .env file:
#   docker run --env-file .env ...   or   docker compose up (env_file).
# The .env file is never copied into the image (enforced by .dockerignore).
# The healthcheck below expands ${PORT} at container runtime, so it follows
# the injected PORT automatically.
ENV PORT=8080
ENV RATE_LIMIT_RPS=10
ENV RATE_LIMIT_BURST=20
ENV TRUSTED_PROXIES=

# Run as non-root numeric UID (no passwd file required)
USER 1000
ENTRYPOINT ["/usr/local/bin/fedimatch"]
# Default subcommand: the HTTP server. One-shot jobs override this, e.g.
#   docker compose run --rm --no-deps fedimatch crawl
CMD ["serve"]

# Docker healthcheck: probe the internal HTTP health endpoint
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD curl -f "http://localhost:${PORT:-8080}/healthz" || exit 1
