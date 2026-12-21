# AGENT.md — how to work on fedimatch

This file is the working agreement for anyone (human or agent) changing this
repo. Review and adjust it freely; keep it up to date when conventions or the
structure change.

## Mission

fedimatch is a **gentle fediverse crawler and matching bot**. It should:

1. Build an interest profile of the owner's account (handle configured via
   `FEDIMATCH_HANDLE` in `.env`) from their bio, posts, follows and followers,
   and refresh it regularly (weekly).
2. Crawl fediverse instances **politely** to discover users, create a markdown
   profile per user, and grow a map of how instances are connected.
3. Match crawled user profiles against the owner's interest profile and send
   **one good match per day at 12:00 (noon) via Telegram**, with a link to the
   fediverse account to follow.
4. Generate a static website from the markdown data after each run.
5. Run everything in Docker; storage is a host-mounted `/data` volume; cron
   jobs are triggered from the host.

## Current state

Rebranded skeleton based on wdns. What exists today:

- HTTP server (`main.go`, root package `fedimatch`) with graceful shutdown.
- `GET /healthz`, `GET /health` — probes; `GET /api/v1/status` — rate-limited
  status endpoint that exercises the limiter/client-IP machinery.
- Per-client rate limiting (`internal/ratelimit`), trusted-proxy client IP
  extraction (`internal/handler/clientip.go`, `internal/config`).
- Dotenv loading (`internal/config.LoadDotEnv`): the app reads the gitignored
  `.env` at startup; real environment variables take precedence.
- Full tooling: Makefile, multi-stage Dockerfile, docker-compose (reads
  `.env` via `env_file` and interpolates `${PORT}` for the port mapping and
  healthcheck), strict golangci-lint config, gitleaks secret scanning,
  GitHub workflows (lint/test/gitleaks/build/e2e/trivy/GHCR publish).

**No fediverse logic exists yet.** Do not assume crawlers, profiles or
matching are implemented.

## Project structure

| Path | Purpose |
|---|---|
| `main.go` | Root package `fedimatch`, server startup (`Run()`). |
| `cmd/fedimatch/` | Executable entrypoint, calls `fedimatch.Run()`. |
| `internal/api/` | Wire types for the HTTP API. |
| `internal/config/` | Environment configuration: dotenv loader, `Load()` with all limits, defaults and hard caps, trusted proxies. |
| `internal/handler/` | HTTP handlers, client IP extraction. |
| `internal/ratelimit/` | Per-client rate limiter (web service; the crawler needs its own polite delays, see below). |
| `.env` | **Gitignored.** All sensitive configuration — never commit. |
| `.env.example` | Committed sample of `.env` with placeholders — keep in sync. |
| `.gitleaks.toml` | gitleaks config (extends the default ruleset). |
| `.dockerignore` | Keeps `.env`, `.git`, `data/`, `bin/` out of the build context. |
| `Makefile`, `Dockerfile`, `docker-compose.yml` | Build/run tooling — keep updated when names change. |
| `.golangci.yml` | Strict lint config — authoritative, see conventions below. |
| `.github/workflows/` | CI: lint, test, gitleaks, image build, e2e, trivy, GHCR publish. |
| `AGENT.md` | This file. |

Planned packages (roadmap): `internal/crawler`, `internal/profile`,
`internal/matching`, `internal/maps`, `internal/notify`, `internal/sitegen`.

## Commands

```bash
make all           # lint + test + secrets-scan + build (definition of done)
make lint          # golangci-lint run ./...
make test          # go test ./... -v
make secrets-scan  # gitleaks detect (scans git history for leaked secrets)
make build         # bin/fedimatch
make docker-build  # image fedimatch:local
make docker-run    # docker compose up --build
```

## Code conventions

Enforced by `.golangci.yml` (very strict — run `make lint` before finishing):

- `log/slog` for logging, never the `log` package (except `main.go` files).
- No package-level variables (`gochecknoglobals`); constants are fine.
- No magic numbers (`mnd`) — use named constants.
- Comments end with a period (`godot`).
- Tests live in separate `xxx_test` packages (`testpackage`).
- Small, simple functions (`funlen`, `cyclop`, `gocognit`, `nestif`).
- `math/rand/v2`, not `math/rand` (`depguard`).
- Wrap errors with `%w` (`errorlint`); HTTP requests always carry a context
  (`noctx`) and response bodies are closed (`bodyclose`).
- Exported types/functions need doc comments; struct fields used in
  (un)marshaling need tags (`musttag`).
- Struct literals must initialize **all** fields (`exhaustruct`) — use
  explicit `nil`/`0`/`false` for unset fields.

## Domain rules (non-negotiable)

### Gentleness when crawling the fediverse

All limits are configuration: they live in `.env` (reference: `.env.example`)
and are loaded via `internal/config.Load()` into `config.Config`. **Crawler
code must read limits from `config.Config`, never hardcode them.** Empty,
invalid or negative values fall back to the defaults in `internal/config`.

- **Respect `robots.txt`** of every instance: parse it, honor
  `Disallow`/`Allow` and `Crawl-delay` for our user agent.
- **Delays between requests**: `CRAWL_DELAY_SECONDS` + `CRAWL_JITTER_SECONDS`
  (defaults 3s + 2s); identify ourselves with a descriptive `User-Agent`
  (`CRAWL_USER_AGENT`) including a contact.
- **Max 10 users** profiled per instance per run (`CRAWL_MAX_USERS_PER_INSTANCE`).
  **Never paginate** — first page of any list endpoint only
  (`CRAWL_STATUSES_PER_USER`, `CRAWL_CONNECTIONS_PER_USER`).
- **Max 10 instances** crawled per run (`CRAWL_MAX_INSTANCES_PER_RUN`).
- Per-run request budget (`CRAWL_REQUEST_BUDGET`); back off and skip an
  instance on HTTP 429; skip on 5xx. Recrawl an instance at most once per
  `CRAWL_RECRAWL_HOURS` (default 168h = 7 days, rotate the queue).
- The 10/10 limits are **hard caps enforced in code**
  (`config.HardCapInstancesPerRun`, `config.HardCapUsersPerInstance`):
  configuration may lower them, never raise them above 10/10.

### Data & storage

- All persistent runtime data lives in **markdown files with YAML frontmatter**
  in the data directory (`/data` inside Docker, host-mounted, gitignored):
  - `me.md` — owner profile + interest vector.
  - `users/<acct>.md` — one profile per discovered user, linked to their home
    instance.
  - `instances/<domain>.md` — per instance: users found, profiles created,
    links to other instances.
  - `map-instances.md`, `map-users.md` — generated connection maps.
  - `matches/` — match history and latest candidates.
- Writes must be idempotent/merging: re-crawling updates existing files
  instead of duplicating them.

### Secrets & sensitive data

- **All configuration lives in `.env`** (repo root, gitignored, mode 0600):
  secrets (credentials, usernames/handles, instance hostnames, real IPs and
  CIDRs) **and** operational limits (crawling, matching, server). **Never
  commit `.env`, never log or print its values, never paste secrets into docs,
  code or tests.**
- `.env.example` (committed) documents every variable with defaults — copy it
  to `.env` and fill in real values. Keep the two in sync when adding variables;
  defaults are enforced in `internal/config`.
- Current sensitive keys: `TELEGRAM_TOKEN`, `TELEGRAM_CHAT_ID` (Telegram bot),
  `FEDIMATCH_HANDLE` (owner's fediverse handle), `TRUSTED_PROXIES` (real proxy
  CIDRs).
- The app loads `.env` at startup (`internal/config.LoadDotEnv`, path
  overridable via `ENV_FILE`); real environment variables win. Docker Compose
  injects it via `env_file` and interpolates `${PORT}` from the same file for
  the port mapping; direct `docker run` uses `--env-file .env`. The Dockerfile
  never sees it (`.dockerignore`) — image builds must stay secret-free.
- The owner's own instance (see `FEDIMATCH_HANDLE`) may be used for gentle
  testing: few requests, long delays.
- **gitleaks** guards against accidents: `make secrets-scan` (also a CI step
  and part of `make all`). It scans git history — anything committed is
  scanned, so prevention via `.gitignore` is the real defense. Optionally run
  `gitleaks protect --staged` as a pre-commit hook.
- Runtime crawled data (user profiles, instance maps) lives in the gitignored
  `data/` directory, not in the repo.

## Roadmap

1. `internal/crawler` — polite HTTP client (robots.txt, delays, jitter,
   budget — all from `config.Config`) + Mastodon-compatible API (instance
   info, peers, directory, account, statuses, following/followers — first page
   only).
2. `internal/profile` — build/refresh `me.md` (interests from bio, posts,
   follows, followers).
3. `internal/matching` — interest vectors + scoring (content similarity,
   network overlap, activity quality); exclude bots, stubs, already-followed
   and previously-sent accounts.
4. `internal/maps` — generate the map markdown files.
5. `internal/notify` — send the daily best match via Telegram (12:00, host
   cron), record history.
6. `internal/sitegen` + static serving — website generated from the markdown
   files after each run.
7. CLI subcommands (`profile`, `crawl`, `maps`, `match`, `notify`, `sitegen`,
   `run`, `serve`); Docker `/data` volume; host crontab entries.

## Definition of done

- `make all` passes: golangci-lint clean, tests green, gitleaks clean, build ok.
- `docker build` works and the container healthcheck passes.
- No sensitive values (credentials, handles, hostnames, real IPs) in any
  committed file — they belong in `.env` only.
- New crawling behavior respects the gentleness rules above.
- This AGENT.md is updated when conventions or structure change.
