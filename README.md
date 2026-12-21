# fedimatch

Gentle fediverse crawler and matching bot, written in Go. The project structure
and tooling are based on [wdns](https://github.com/exiguus/wdns). The current
state is a running service skeleton (HTTP server, health endpoints, rate
limiting, trusted-proxy support) — the fediverse crawling and matching logic is
planned. See [AGENT.md](AGENT.md) for the mission, conventions and roadmap.

## Setup

```bash
cp .env.example .env   # then fill in the real values
```

`.env` holds all sensitive configuration (credentials, handles, hostnames, real
IPs) and is gitignored — never commit it. The app loads it at startup (path
overridable via `ENV_FILE`); real environment variables take precedence.
Docker Compose injects it via `env_file`.

## Build

```bash
make build        # local binary in bin/fedimatch
make docker-build # docker image fedimatch:local
```

## Run

```bash
make run          # local binary, loads .env itself
docker compose up --build   # reads .env automatically (env_file + ${PORT} port mapping)
# or directly, with .env injected at runtime:
docker run --rm --env-file .env -p 8082:8082 fedimatch:local
```

The port mapping follows `PORT` from `.env` (currently 8082); adjust the
`-p` flag when running the image directly. The Dockerfile never bakes `.env`
into the image — configuration is always injected at runtime.

## Test & lint

```bash
make test         # go test ./... -v
make lint         # golangci-lint (strict config in .golangci.yml)
make secrets-scan # gitleaks: scan git history for leaked secrets
make all          # lint + test + secrets-scan + build
```

## Configuration

All configuration — secrets, server settings, crawling limits, matching — is
done via `.env` (gitignored). See **`.env.example`** for the full reference
with defaults and comments. Empty, invalid or negative values fall back to the
defaults enforced in `internal/config`. The crawling hard caps (max 10
instances/run, max 10 users/instance) are enforced in code and can only be
lowered via configuration, never raised.

## Endpoints

- `GET /healthz`, `GET /health` — liveness/readiness probes (used by the Docker healthcheck).
- `GET /api/v1/status` — service status, rate limited like future public API endpoints.
