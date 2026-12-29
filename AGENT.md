# AGENT.md — how to work on fedimatch

This file is the working agreement for anyone (human or agent) changing this
repo. Review and adjust it freely; keep it up to date when conventions or the
structure change.

## Mission

fedimatch is a **gentle fediverse crawler and matching bot**. It should:

1. Build an interest profile of the owner's account (handle configured via
   `FEDIMATCH_HANDLE` in `.env`) from their self-description (bio, fields,
   display name) and their toots including boosts, and refresh it regularly
   (weekly).
2. Crawl fediverse instances **politely** to discover users, create a markdown
   profile per user, and grow a map of how instances are connected.
3. Match crawled user profiles against the owner's interest profile and send
   **one good match per day at 12:00 (noon) via Telegram**, with a link to the
   local profile page (with link preview).
4. Generate a static website from the markdown data after each run.
5. Run everything in Docker; storage is a host-mounted `/data` volume; cron
   jobs are triggered from the host.

## Current state

All core packages are implemented, tested and lint-clean:

- **CLI** (`internal/cli`): subcommands `serve` (default), `profile`, `crawl`,
  `maps`, `match`, `notify`, `sitegen`, `run` (pipeline: crawl → maps → match →
  sitegen), `help`. Loads `.env`, builds config/logger/storage, validates the
  configuration for the command at startup (`Config.Validate` hard errors,
  `FallbackWarnings` warnings), dispatches.
- **HTTP server** (root package `fedimatch`, `main.go`): `Run(cfg, logger)`
  with graceful shutdown; serves `GET /healthz`, `GET /health`,
  `GET /api/v1/status` (rate-limited) and the **generated static website at
  `/`** (`internal/handler/static.go`, placeholder page until the first
  sitegen run).
- **`internal/crawler`**: polite HTTP client (robots.txt RFC 9309 subset,
  delays + crypto/rand jitter, crawl-delay, per-run budget, typed errors) +
  Mastodon-compatible API client (instance v1/v2, nodeinfo, peers, directory,
  account lookup, statuses, following/followers — first page only) + crawl
  `Runner` (queue building from known instances, owner network — including
  status interactions — and user homes; per-instance info/peers/directory/
  users; connection recording from follow lists **and** from boosts/mentions
  inside statuses; markdown persistence). `StatusAccounts` extracts
  boost/mention accounts from statuses with self-exclusion, dedupe and
  boost-over-mention precedence. Microformats support
  (`microformats.go`, `golang.org/x/net/html`): hashtags are extracted from
  HTML via `rel="tag"`/`hashtag` classes and all common tag URL styles
  (snac `?t=`, Mastodon `/tags/`, WordPress `/tag/`), and h-card (`p-note`)
  / e-content markup is unwrapped when present — all on API-returned
  fragments, so no extra requests; microdata is not parsed. Tree recursion
  is depth-capped (`maxHTMLDepth` 256, deliberately below the x/net/html
  parser's own 512-node open-stack limit): over-deep markup is skipped
  instead of exhausting the goroutine stack.
- **`internal/profile`**: owner profile builder — lookup, statuses,
  following/followers, four interest vectors (2x2 model: words/hashtags x
  profile/content; profile words: own bio 5.0 > profile fields 2.0 > display
  name 1.0; content words: own and boosted toots 1.0 each; profile hashtags
  from the bio/field HTML, content hashtags from own and boosted toot tags;
  follow bios are not vectorized), stub creation for the own network **and**
  for boosted/mentioned accounts, saves `me.md` (with `keywords` /
  `content_keywords` / `profile_tags` / `hashtags` / `boosted` / `mentioned`
  lists).
- **`internal/matching`**: scorer — similarity mixes four components
  (words/hashtags x profile/content) with weights 0.36 / 0.24 / 0.24 / 0.16
  (categories 0.6/0.4, sections 0.6/0.4); score = 0.55·similarity +
  0.25·jaccard network + 0.20·quality, plus follower bonus, with language
  penalty; eligibility excludes stubs, bots, self and already-followed
  accounts (previously-sent are excluded at selection); writes
  `matches/latest.md` (summary table with category subtotals plus per-user
  component detail tables); stamps newly eligible candidates with a
  `first_matched` date in their user profile frontmatter (once, never
  overwritten); `NextUnsent` picks the next daily candidate.
  Full algorithm: [docs/matching.md](docs/matching.md).
- **`internal/maps`**: generates `map-instances.md` (overview links
  only) plus one `maps/<domain>.md` sub-map per reachable instance with
  that instance's small mermaid chart (80 link edges max, stale sub-maps
  removed), and `map-users.md` (overview links only) plus one
  `maps/<acct>.md` sub-map per connected user (30 follow edges per chart,
  only nodes with drawn edges declared, stale sub-maps removed);
  blacklisted domains are filtered from all maps, graphs and tables.
  The instance map only contains instances that answered with HTTP 200
  (possibly after a redirect, `crawl_status: ok`); chart edges only
  connect such reachable instances.
- **`internal/notify`**: Telegram sender — picks the best unsent match above
  `MATCH_MIN_SCORE`, sends an HTML message with score/reasons and a link to
  the local profile page only (web page preview enabled; the preview image
  comes from the user page's OpenGraph tags), records history in `matches/`.
- **`internal/sitegen`**: static website generator (html/template + goldmark
  safe-mode markdown) into `<data>/site/`: overview, paginated user list
  (500 per page, crawled/total counts, keywords + linked hashtags columns,
  top-match highlighting, prev/next navigation) + per-user pages (avatar
  image with `loading="lazy"`, the four interest groups — interests (profile),
  interests (toots), profile hashtags, hashtags (toots) — dates table at the
  bottom), paginated instance list (500 per page, crawled/total counts) +
  per-instance pages (dates table), maps page (links only) plus one
  sub-page `maps/<domain>.html` / `maps/<acct>.html` per sub-map of both
  families, named after the instance or user, with prev/next navigation
  within each family (markdown file links rewritten to the HTML pages,
  charts render with the vendored mermaid bundle (self-hosted from
  `site/vendor/`, no CDN) at natural size with scroll containers,
  degrading to text without JavaScript), matches page (top candidates plus per-candidate
  component detail tables: category, section, cosine, weight, contribution),
  shared CSS, a robots.txt forbidding all crawlers, and generated icons
  (favicon.ico, favicon.png, apple-touch-icon.png, drawn deterministically
  in `icon.go`). Avatars are converted to lossy WebP (quality 80) and
  downscaled to max 256px when copied into the site (preserving aspect
  ratio; animated GIFs reduced to first frame; undecodable files copied
  as-is). Source avatars in the data directory are never modified.
  Verified: 45MB → 4.7MB (90% reduction). Sitegen tolerates a missing
  `me.md` (fresh install) by generating the site without match scores. The top-matches table (landing page and matches page, shared
  `scoretable` template) carries a Date column with each candidate's
  first-matched date: the scorer stamps every newly eligible candidate
  with `first_matched` in its user profile frontmatter (once, never
  overwritten, body preserved) and the table renders that date.
  Downloaded avatars from `<data>/avatars/` are copied into the site.
  User pages carry OpenGraph meta tags (og:title, og:image = avatar,
  og:url; absolute URLs built from `WEB_BASE_URL`) so Telegram link
  previews render the match's profile picture. Every page's head carries
  `<meta name="robots" content="noindex, nofollow, noarchive">`, a generator
  meta and a date meta with the generation timestamp (same value as the
  footer). The generator string and the crawler User-Agent default both
  come from the identity constants in `internal/version`.
  Rebuilds the directory from scratch each run (stale pages disappear);
  raw HTML in bios is omitted. Users with a match score >=
  `MATCH_HIGHLIGHT_SCORE` (default 0.8) are highlighted.
- **`internal/storage`**, **`internal/model`**, **`internal/textvec`**:
  markdown+YAML-frontmatter store (atomic writes, idempotent merging,
  corrupt-file quarantine), domain
  types, TF-like token vectors. Tokenization drops URLs/handles, short tokens,
  numbers, EN+DE stopwords, noise words and EN+DE verbs (nouns/names are
  kept). **Hashtags bypass all word filters**: they are used as-is (whole
  lowercased tag, no camel-case splitting). The word lists live in embedded dictionary files
  (`internal/textvec/dict/`, unioned into one drop list), can be extended per
  deployment via `TEXT_DICT_DIR` (every `*.txt` in the directory is
  appended), via `TEXT_EXTRA_STOPWORDS` and updated from external sources
  with `cmd/dict-gen` (protect list in `dict/protect.txt` keeps
  real match terms). **Synonym groups** (`dict/<lang>/synonyms-curated.txt`
  hand-curated + `dict/<lang>/synonyms.txt` generated by `cmd/dict-gen`
  from OEWN/CC BY 4.0 for EN and OpenThesaurus/LGPL for DE, ~19k+25k groups)
  give partial credit (0.5×) in word-vector cosine similarity via
  `Builder.Cosine` / `CosineWithSynonyms`; hashtags keep exact-only matching.
- **Tooling**: Makefile, multi-stage Dockerfile (`CMD ["serve"]`,
  `FEDIMATCH_DATA_DIR=/data`, non-root UID 1000), docker-compose (env_file +
  `./data:/data` mount + `FEDIMATCH_DATA_DIR=/data` override, explicit
  project name `fedimatch`), host cron
  scripts in `scripts/` + `scripts/crontab.example`, strict golangci-lint,
  gitleaks, GitHub workflows. Dependencies: `golang.org/x/net/html`
  (microformats parsing), `golang.org/x/image` (image scaling in
  sitegen), `github.com/deepteams/webp` (lossy WebP encoding in
  sitegen), `goldmark` (safe-mode markdown), `yaml.v3` (frontmatter).

## Project structure

| Path | Purpose |
|---|---|
| `main.go` | Root package `fedimatch`: `Run(cfg, logger)` server bootstrap + `newMux` handler tree. |
| `cmd/fedimatch/main.go` | Executable entrypoint: `os.Exit(cli.Main(os.Args[1:]))`. |
| `cmd/dict-gen/` | Build-time generator: regenerates `dict/<lang>/stopwords.txt` (from stopwords-iso, protect-list applied) and `dict/<lang>/synonyms.txt` (from OEWN for EN, OpenThesaurus for DE) from pinned external sources with SHA256 verification. Subcommands: `stopwords`, `synonyms`, `all`. Run via `make dict-update` or `go run ./cmd/dict-gen all`. |
| `internal/cli/` | Subcommand dispatch, dotenv/config loading, logger setup. |
| `internal/api/` | Wire types for the HTTP API. |
| `internal/config/` | Dotenv loader, `Load()` with all limits, defaults, hard caps, trusted proxies, own-domain derivation; `validate.go` with command-scoped startup validation (`Config.Validate`), `warnings.go` with fallback warnings (`FallbackWarnings`). |
| `internal/crawler/` | Polite client (`client.go`), robots.txt parser (`robots.go`), Mastodon API (`mastodon.go`), crawl run orchestration (`crawl.go`), queue building (`queue.go`), per-instance crawling (`instance.go`), per-user profiling (`user.go`), microformats parser (`microformats.go`). |
| `internal/handler/` | HTTP handlers, client IP extraction, static site serving. |
| `internal/maps/` | Fediverse map markdown generation. |
| `internal/matching/` | User-to-owner scoring and latest-matches file. |
| `internal/model/` | Domain types stored as markdown frontmatter. |
| `internal/notify/` | Daily Telegram match sender. |
| `internal/profile/` | Owner profile builder. |
| `internal/ratelimit/` | Per-client rate limiter (web service). |
| `internal/sitegen/` | Static website generator (paginated lists, avatar WebP conversion via `avatar.go`, vendored mermaid browser bundle via `vendor.go` + `vendor/`, generated icons via `icon.go`). |
| `internal/storage/` | Markdown + YAML frontmatter persistence. |
| `internal/textvec/` | Token vectors, cosine similarity (with synonym-aware variant), HTML stripping, dictionary loader (`dict/` word lists + synonym groups). |
| `internal/version/` | Application identity constants (module path, name, version) shared by the crawler User-Agent default (internal/config) and the site's meta generator tag (internal/sitegen). Bump `Version` on release; keep `Module` in sync with go.mod. After a bump, regenerate the sitegen goldens: `GOLDEN_UPDATE=1 go test ./internal/sitegen/ -run TestGoldenSite` (the generator meta tag changes on every page). |
| `scripts/` | Host cron job scripts (`daily-pipeline.sh`, `daily-notify.sh`, `weekly-profile.sh`, `lib.sh`) + `crontab.example`. |
| `.env` | **Gitignored.** All sensitive configuration — never commit. |
| `.env.example` | Committed sample of `.env` with placeholders — keep in sync. |
| `Makefile`, `Dockerfile`, `docker-compose.yml` | Build/run tooling — keep updated when names change. |
| `.golangci.yml` | Strict lint config — authoritative, see conventions below. |
| `.github/workflows/` | CI: lint, test, gitleaks, image build, e2e, trivy, GHCR publish; `fuzz.yml` runs mutational fuzzing (30s smoke on push/PR, weekly long run, manual dispatch with adjustable fuzz time) and uploads crashing inputs as artifacts. |
| `AGENT.md`, `PLAYBOOK.md`, `README.md` | Working agreement, mission/decision log, user docs. |
| `docs/matching.md` | The matching algorithm reference — update with every algorithm change. |
| `docs/library-decision.md` | Decision matrix for text/NLP libraries and the dictionary mechanism. |

Data layout inside the data directory (`./data` locally, `/data` in Docker):

```text
me.md                     owner profile + interest vectors (2x2 model)
users/<acct>.md           one profile per discovered user
instances/<domain>.md     one profile per discovered instance
map-instances.md          generated instance map (sub-map overview links)
maps/<domain>.md          one instance sub-map chart per reachable instance
map-users.md              generated user map (sub-map overview links)
maps/<acct>.md            one user sub-map chart per connected user
avatars/<acct>.<ext>      downloaded user profile pictures (raster only)
cache/robots/<host>.md    cached robots.txt per host (markdown + frontmatter)
corrupt/                  quarantined markdown files that failed to parse
status.md                 outcome of the last executed command
matches/latest.md         latest scored candidates
matches/<date>_<acct>.md  sent-match history
site/                     generated static website (incl. robots.txt, icons, vendor/ mermaid)
site/users/index.html     user list page 1 (paginated, 500 per page)
site/users/page-N.html    user list pages 2+ (prev/next navigation)
site/instances/index.html instance list page 1 (paginated, 500 per page)
site/instances/page-N.html instance list pages 2+ (prev/next navigation)
site/avatars/<acct>.webp  avatars converted to lossy WebP, max 256px
```

## Commands

```bash
make all           # lint + test + secrets-scan + build (definition of done)
make lint          # golangci-lint run ./...
make test          # go test ./... -v
make secrets-scan  # gitleaks detect (scans git history for leaked secrets)
make build         # bin/fedimatch
make docker-build  # image fedimatch:local
make data-dir      # create ./data for the compose bind mount
make docker-run    # docker compose up --build (website on $PORT)
make pipeline      # one-shot: docker compose run --rm --no-deps fedimatch run
make notify        # one-shot: docker compose run --rm --no-deps fedimatch notify
make profile       # one-shot: docker compose run --rm --no-deps fedimatch profile
make dict-update   # regenerate embedded stopword + synonym lists from external sources
make vendor-mermaid # re-download the pinned mermaid bundle (SHA256 verified)
```

CLI subcommands (local binary or `docker compose run --rm --no-deps fedimatch <cmd>`):

```bash
./bin/fedimatch serve     # HTTP server + static website (default)
./bin/fedimatch profile   # refresh me.md from the home instance (weekly cron)
./bin/fedimatch crawl     # politely crawl the next batch of instances
./bin/fedimatch maps      # regenerate map-instances.md / map-users.md
./bin/fedimatch match     # score all users, write matches/latest.md
./bin/fedimatch notify    # send the best unsent match via Telegram (12:00 cron)
./bin/fedimatch sitegen   # regenerate the static website
./bin/fedimatch run       # pipeline: crawl -> maps -> match -> sitegen
./bin/fedimatch help      # usage
```

Host cron (see `scripts/crontab.example`): daily pipeline 03:30, daily notify
12:00 (also rebuilds the site via `sitegen` so the sent match appears on the
website), weekly profile Sunday 04:00. The scripts `flock` per job so
overlapping runs never happen.

## Code conventions

Enforced by `.golangci.yml` (very strict — run `make lint` before finishing):

- `log/slog` for logging, never the `log` package; no global loggers
  (`sloglint no-global: all`); use `InfoContext`/`DebugContext` when a
  context is in scope.
- No package-level variables (`gochecknoglobals`); constants are fine. Use
  `export_test.go` for test-only exports.
- No magic numbers (`mnd`) — use named constants.
- Comments end with a period (`godot`); lines ≤ 120 chars (`golines`).
- Tests live in separate `xxx_test` packages (`testpackage`); tests for
  `package main` commands (`cmd/dict-gen`) stay in-package because a main
  package cannot be imported. `cmd/fedimatch` deliberately has none: it is
  a three-line wrapper around the tested `internal/cli.Main`. The parsers
  have fuzz targets (`FuzzParseRobots`, `FuzzExtractTags`, `FuzzProfileNote`,
  `FuzzStatusContent` in `internal/crawler`, `FuzzSplitMarkdown` in
  `internal/storage`); their seed corpora run with every `go test`, and
  `make fuzz` additionally mutates inputs briefly per target (go test
  accepts only one `-fuzz` pattern per run). `TestGoldenSite` in
  `internal/sitegen` compares the whole generated site byte-for-byte against
  `internal/sitegen/testdata/golden/`; after an intentional template, CSS,
  fixture or version change regenerate with
  `GOLDEN_UPDATE=1 go test ./internal/sitegen/ -run TestGoldenSite`.
  The update mode also removes stale golden files that no longer have a
  generated counterpart. Vendored assets under `site/vendor/` (the mermaid
  bundle) are not duplicated into the goldens; the test verifies them
  byte-for-byte against their source files in `internal/sitegen/vendor/`
  instead.
- Small, simple functions (`funlen` 100/50, `cyclop`, `gocognit` ≤ 20,
  `nestif`).
- Wrap errors with `%w` (`errorlint`, `wrapcheck`); HTTP requests always
  carry a context (`noctx`) and response bodies are closed (`bodyclose`).
- Struct literals must initialize **all** fields (`exhaustruct`) — use
  explicit `nil`/`0`/`false` for unset fields. When adding a field to a
  config/model struct, update **every** literal (grep for `StructName{`).
- Exported types/functions need doc comments; struct fields used in
  (un)marshaling need both `json` and `yaml` tags, json first (`musttag`,
  `tagalign`).
- `govet` runs with `enable-all` and strict shadowing — avoid `if err := ...`
  when `err` already exists in scope; use prefixed names (`serr`, `werr`,
  `rerr`, ...).
- Descriptive variable names (`varnamelen`); `crypto/rand`, not `math/rand`
  (`gosec`).

## Domain rules (non-negotiable)

### Gentleness when crawling the fediverse

All limits are configuration: they live in `.env` (reference: `.env.example`)
and are loaded via `internal/config.Load()` into `config.Config`. **Crawler
code must read limits from `config.Config`, never hardcode them.** Empty,
invalid or negative values fall back to the defaults in `internal/config`;
such silent fallbacks are logged as startup warnings (`FallbackWarnings`).

- **Respect `robots.txt`** of every instance: parse it, honor
  `Disallow`/`Allow` and `Crawl-delay` for our user agent.
  - **Exception (owner decision): robots.txt is ignored for the owner's own
    instance only** — the domain derived from `FEDIMATCH_HANDLE`
    (`config.Crawl.OwnDomain`). Controlled by
    `CRAWL_IGNORE_ROBOTS_OWN_INSTANCE` (default `true`); set to `false` to
    enforce robots.txt everywhere. The exception is logged once per host at
    WARN level (`robots.txt ignored for own instance`) so it stays visible in
    logs. Every other instance is always checked — this exception must never
    be widened to other hosts.
- **Per-host delays between requests**: at least `CRAWL_DELAY_SECONDS` +
  jitter (`CRAWL_JITTER_SECONDS`, defaults 3s + 2s) between any two requests
  to the **same** host; requests to different hosts may follow immediately.
  A robots.txt `Crawl-delay` raises the delay for that host, clamped to a
  24h cap (`maxCrawlDelaySeconds` in `robots.go`) so huge or infinite values
  can never overflow the duration conversion; NaN and non-positive values
  are ignored. The extra
  `CRAWL_BETWEEN_INSTANCES_SECONDS` pause between instances is unchanged.
  Identify ourselves with a descriptive `User-Agent`
  (`CRAWL_USER_AGENT`, default from `internal/version`) including a contact.
- **Cross-host concurrency** (`CRAWL_MAX_CONCURRENT_INSTANCES`, default 3,
  hard-capped at 5): a worker pool crawls instances in parallel. Requests to
  the **same** host always stay serial (per-host lock around wait +
  request, robots.txt fetch included), so per-host politeness is unchanged —
  only different hosts are contacted in parallel. Budget reservation is
  atomic (`takeBudget`); each worker keeps its own report, merged after the
  run; markdown writes use unique temp files + atomic rename.
- **Max 10 users** profiled per instance per run (`CRAWL_MAX_USERS_PER_INSTANCE`).
  **Never paginate** — first page of any list endpoint only
  (`CRAWL_STATUSES_PER_USER`, `CRAWL_CONNECTIONS_PER_USER`).
- **Max 10 instances** crawled per run (`CRAWL_MAX_INSTANCES_PER_RUN`).
- **Network-error retries** (`CRAWL_NETWORK_RETRIES`, default 2, hard-capped
  at 5, `0` disables; `CRAWL_RETRY_BACKOFF_SECONDS`, default 5s, doubling
  per attempt): a request that failed with a **transient** network error
  (connection refused/reset, broken pipe, truncated read, temporary DNS
  failure) is retried with exponential backoff — robots.txt fetches
  included. Every attempt consumes request budget and keeps the per-host
  delay (the larger of backoff and delay wins), so retries never make the
  crawler less polite. HTTP status errors (including 429 and 5xx), timeouts,
  context cancellation and permanent failures (certificate errors, NXDOMAIN)
  are never retried.
- Per-run request budget (`CRAWL_REQUEST_BUDGET`); skip on 5xx. Recrawl an
  instance at most once per `CRAWL_RECRAWL_HOURS` (default 168h = 7 days,
  rotate the queue).
- **Rate-limit backoff** (HTTP 429): a host that answers with 429 is backed
  off — the current instance crawl stops early, further requests to that
  host fast-fail without contacting the server or consuming budget
  (`HostRateLimitedError`, logged once per cooldown at WARN), and the run
  **continues** with the remaining instances instead of aborting. A
  `Retry-After` header (delta-seconds or HTTP date, RFC 9110) sets the
  cooldown length — once it expires the host may be contacted again within
  the same run; without a usable hint the host stays skipped for the rest
  of the run. State is per-run, in-memory. Budget exhaustion still aborts
  the run.
- **Fetch-once caching** for `robots.txt` and profile pictures
  (`CRAWL_CACHE_TTL_HOURS`, default 672h = 4 weeks; `0` disables the
  persistent cache):
  - Per run, each robots.txt (per host) and each avatar (per picture URL) is
    fetched **at most once**, failures included.
  - robots.txt entries persist in `cache/robots/<host>.md` (markdown +
    frontmatter, body = raw file). A fresh entry is used without fetching; a
    failed refresh keeps and uses the stale entry; a failed fetch (5xx,
    network) without any entry skips the instance gently (no allow-all
    fallback). **Any 4xx on robots.txt — except 429, which stays a rate-limit
    failure — means "no robots.txt for us": everything is allowed** and the
    result is **not** persisted — it is re-checked next run so a site that
    later adds restrictions is honored.
  - Avatars keep their fetch time in the user profile
    (`avatar_fetched_at`); a fresh avatar (within TTL, file present) is not
    re-downloaded. On failure the previous avatar is kept.
- **Access-denied circuit breaker** (`CRAWL_MAX_DENIED_PER_HOST`, default 3):
  a host that answers too many requests with HTTP 401/403 is skipped for the
  rest of the run. The instance crawl aborts early (status `error` with a
  note), further requests to that host fast-fail without hitting the server,
  and avatar downloads from it are skipped quietly (the client logs the skip
  once per host at WARN). State is per-run and in-memory — the next run
  retries. Only 401/403 count; 429 (rate limit) and 5xx keep their own
  handling.
- The 10/10 limits are **hard caps enforced in code**
  (`config.HardCapInstancesPerRun`, `config.HardCapUsersPerInstance`,
  `config.HardCapConcurrentInstances` = 5, `config.HardCapNetworkRetries` = 5):
  configuration may lower them, never raise them above 10/10/5/5.
- **Instance blacklist** (`CRAWL_INSTANCE_BLACKLIST`, comma-separated domain
  suffixes): an entry matches the domain itself **and all its subdomains**
  (`trolls.example` blocks `32903.trolls.example`). Enforced in
  the crawl queue, peer and connection recording, owner-network stub
  creation, matching eligibility and map generation — blacklisted domains
  never enter the data or the maps.

### Instance software notes (learned from live testing)

- The owner's instance runs **snac** (minimalist C server),
  not Mastodon. Its Mastodon-compatible API is partial: account lookup and
  statuses work, but `following`/`followers` return empty lists,
  `followers_count`/`following_count` are 0, and `/api/v2/instance` 404s.
- **Discovery from toots (the snac fallback)**: accounts are also discovered
  from the statuses themselves — boost authors (`reblog.account`) and
  mentioned accounts (`mentions`) — via `crawler.StatusAccounts`. This needs
  **zero extra requests** (the data is inside the already-fetched statuses)
  and keeps discovery and the fediverse map growing on instances with empty
  follow APIs. Boosted toots additionally count as **content** for the
  interest vectors (same weight as own toots). Profile-side stubs
  ride on `PROFILE_CREATE_STUBS`, crawl-side on `CRAWL_FETCH_CONNECTIONS`.
  Consequence on snac: the follow-graph network-overlap matching signal
  stays empty; content similarity carries matching there. Do not "fix" this
  by scraping HTML or bypassing limits without discussing it first.
- Non-Mastodon instances may 404 on some API endpoints; treat that as
  "unsupported", skip gently, and record the status in the instance file.

### Startup config validation

Before dispatching a command, the CLI runs `Config.Validate(command)`
(`internal/config/validate.go`): the settings the command actually uses are
checked and **all** problems are reported together (joined error), failing
the command before any work begins. Validation failures count as command
failures — they are recorded in `status.md` and alerted via Telegram like
any other failure. Unknown commands skip validation so the usage error
takes precedence. `Load()` itself no longer returns errors; all reporting
lives in `Validate` (hard errors) and `FallbackWarnings` (warnings).

Hard errors (`Validate`), scoped per command:

- **All known commands**: a non-empty but unparseable `FEDIMATCH_HANDLE` is
  always an error — it would silently disable the own-instance robots.txt
  exception (empty `OwnDomain`).
- `profile`, `crawl`, `run`: an empty `FEDIMATCH_HANDLE` is also an error
  (the other commands get a warning instead).
- `profile`, `crawl`, `match`, `notify`, `sitegen`, `run`: `TEXT_DICT_DIR`
  must be a readable directory when set (all of them build text vectors).
- `serve`: `PORT` numeric 1–65535, `TRUSTED_PROXIES` parseable CIDRs (the
  only consumer), `WEB_BASE_URL` an absolute http(s) URL.
- `notify`: `TELEGRAM_TOKEN` + `TELEGRAM_CHAT_ID` must be set (otherwise the
  command would fail only after scoring).
- `match`, `notify`, `run`: `MATCH_MIN_SCORE` within [0, 1].
- `notify`, `sitegen`, `run`: `MATCH_HIGHLIGHT_SCORE` within [0, 1].
- `notify`, `sitegen`, `run`, `serve`: `WEB_BASE_URL` an absolute http(s)
  URL (OpenGraph tags and message links break silently otherwise).
- Score checks reject NaN and ±Inf too — they pass `strconv.ParseFloat`
  and would silently disable sending or highlighting.

Warnings (`FallbackWarnings`, `internal/config/warnings.go`), logged by the
CLI before dispatch:

- Every limit key whose getter **silently fell back** to its default for an
  invalid non-empty value (e.g. `CRAWL_DELAY_SECONDS=abc`) — the
  fallback-to-default behavior itself is unchanged (domain rule above), but
  it is no longer silent. Empty values never warn: they mean "use the
  default" by design. The warnings mirror the getters exactly via shared
  parse helpers (`parsePositiveInt`, `parseNonNegativeFloat`,
  `parseBoolValue`).
- Invalid settings the command does **not** use: bad `TRUSTED_PROXIES`
  outside `serve`, bad `TEXT_DICT_DIR` outside the vector-building commands,
  an unset `FEDIMATCH_HANDLE` outside `profile`/`crawl`/`run`. Where the
  command does use them, `Validate` reports hard errors instead (no double
  reporting).

### Data & storage

- All persistent runtime data lives in **markdown files with YAML frontmatter**
  in the data directory (`/data` inside Docker, host-mounted, gitignored) —
  see the layout above.
- Writes must be idempotent/merging: re-crawling updates existing files
  instead of duplicating them.
- **Corrupt-file resilience**: a markdown file whose frontmatter does not
  parse is **quarantined** — moved to `corrupt/<original-relative-path>`
  (content preserved for inspection), recorded on the store
  (`Store.CorruptFiles()`) and reported as `*storage.CorruptError`; the CLI
  logs a WARN per quarantined file after every command. List operations
  (`ListUsers`, `ListInstances`, `ListMatchHistory`) skip corrupt files
  instead of aborting; `LoadMe`/`LoadUser`/`LoadInstance` treat a corrupt
  file like a missing one so the next save rebuilds it; sitegen treats a
  corrupt map file like a missing one. Real I/O errors (permissions, disk)
  still abort — only parse failures are tolerated.
- **Run observability**: after every command (except usage errors; startup
  config validation failures included), the CLI
  writes `status.md` (markdown + frontmatter: command, started, finished,
  ok, error) into the data directory so failed cron runs stay visible after
  the fact. On command failure the owner additionally gets a **Telegram
  alert** (`TELEGRAM_ALERT_ON_FAILURE`, default true; requires
  `TELEGRAM_TOKEN` + `TELEGRAM_CHAT_ID`). Both are best effort: a failed
  status write or alert never changes the exit code.
- **Stub expiry** (`CRAWL_STUB_TTL_DAYS`, default 30 days; `0` disables): at
  the start of every crawl run, never-crawled stubs older than the TTL are
  deleted — user profiles with `stub: true` and instances with
  `crawl_status: discovered`. Crawled profiles are never pruned; stubs with
  a missing or unparseable `first_seen` are kept.
- The static website (`site/`) is a pure function of the markdown files:
  regenerate it after data changes (`sitegen` or the `run` pipeline); it
  rebuilds from scratch so stale pages disappear.

### Matching algorithm (invariants)

The full algorithm is documented in [docs/matching.md](docs/matching.md);
these invariants must hold in code:

- **Nouns and names are kept, verbs dropped** (list-based EN/DE verb filters
  from the embedded dictionary files in `internal/textvec/dict`); URLs,
  handles, numbers, short tokens, stopwords and noise words never become
  interest terms.
- **Synonym-aware word matching**: word-vector cosine gives partial credit
  (`synonymWeight = 0.5`) when terms share a synset from
  `dict/<lang>/synonyms-curated.txt` (hand-curated) or
  `dict/<lang>/synonyms.txt` (generated by `cmd/dict-gen` from OEWN
  for EN, OpenThesaurus for DE). Hashtag cosine stays exact-only (tags are
  matched as-is).
- **The similarity is a 2x2 model**: two categories (words, hashtags) x two
  sections (profile = self-description, content = toots including boosts).
  Categories mix 0.6/0.4 (words win), sections 0.6/0.4 within each category
  (profile wins), giving component weights 0.36 / 0.24 / 0.24 / 0.16.
  Hashtags are never merged into word vectors and are used **as-is**
  (no stopword/verb filters, no camel splitting); top 10 displayed, linked
  to the instance tag page.
- **Vectors are capped at 50 terms**; owner vector weights live in
  `internal/profile`, user vector weights in `internal/crawler`, score weights
  in `internal/matching` — all named constants.
- Any change to tokenization, weights, caps or scoring must update
  `docs/matching.md` in the same change.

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
  testing: few requests, long delays, separate `FEDIMATCH_DATA_DIR` so real
  data stays untouched.
- **gitleaks** guards against accidents: `make secrets-scan` (also a CI step
  and part of `make all`). It scans git history — anything committed is
  scanned, so prevention via `.gitignore` is the real defense. Optionally run
  `gitleaks protect --staged` as a pre-commit hook.
- Runtime crawled data (user profiles, instance maps) lives in the gitignored
  `data/` directory, not in the repo.
- Never send real Telegram messages during testing without asking the owner;
  `internal/notify` tests use a fake `httptest` Telegram API.

## Definition of done

- `make all` passes: golangci-lint clean, tests green, gitleaks clean, build ok.
- `docker build` works; the image entrypoint/CMD are correct
  (`docker inspect`), one-shot commands run in the container.
- Local e2e runs against a **scratch copy** of `./data` (never production):
  one-shot `maps`/`match`/`sitegen` in containers, then serve on a free port
  and check health, `/robots.txt`, icons and `/vendor/mermaid.min.js`;
  headless Chrome verifies chart rendering. Live `crawl`/`profile` and
  `notify` need separate owner authorization. Latest run: PLAYBOOK.md.
- No sensitive values (credentials, handles, hostnames, real IPs) in any
  committed file — they belong in `.env` only.
- New crawling behavior respects the gentleness rules above (including the
  narrow own-instance robots exception).
- Algorithm changes (tokenization, weights, scoring) update
  `docs/matching.md` in the same change.
- This AGENT.md is updated when conventions or structure change.
