# fedimatch

Gentle fediverse crawler and matching bot that sends you follow recommendations,
written in Go. It builds an interest profile of your fediverse account, politely
crawls instances to discover people you might want to follow, matches them
against your interests, sends you **one match per day via Telegram** (12:00
noon) and generates a static website from all collected data.

See [AGENT.md](AGENT.md) for the working agreement (conventions, domain rules),
[PLAYBOOK.md](PLAYBOOK.md) for the mission and decision log, and
[docs/matching.md](docs/matching.md) for the full matching algorithm reference.

## How it works

```text
profile (weekly)          crawl (daily)             match + notify (daily)
me.md  ← your bio,   →    instances, users,   →     score users against
posts, boosts,       →    maps of the fediverse           your interests
profile fields            (robots.txt, delays,      →     Telegram message
                          max 10/10, no pagination)       with profile link
                                                 →
                                          sitegen: static website from all
                                          markdown files, served at /
```

Users are discovered from follow/follower lists **and** from your toots:
accounts you **boost** and accounts you **mention** are extracted from the
statuses already fetched — no extra requests — so discovery keeps working on
instances whose follow API returns nothing (e.g. snac). Boosted toots also
count as **content** for your interest vectors.

All persistent data is **markdown with YAML frontmatter** in the data
directory (`./data` locally, `/data` in Docker):

```text
me.md                     your profile + interest vectors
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
site/                     generated static website (paginated lists,
                          WebP avatars, robots.txt, icons, served at /)
```

The generated site paginates user and instance lists at 500 entries per
page with prev/next navigation, and converts avatars to lossy WebP
(max 256px) for fast loading. Map charts render with the self-hosted
mermaid bundle (no CDN), and the site includes a robots.txt forbidding all
crawlers plus generated favicons. Source avatars in `data/avatars/` are
never modified.

Never-crawled stubs (user profiles and instance profiles) older than
`CRAWL_STUB_TTL_DAYS` (default 30 days, `0` disables) are deleted at the
start of each crawl run, keeping the queue, matching and site proportional
to active data.

## Matching algorithm

Interest terms are tokenized with strict hygiene: **URLs and handles are
ignored completely**, and short tokens, numbers, stopwords (EN/DE), noise
words and **verbs** are dropped — **nouns and names are kept** (Sachwörter
statt Tunwörter). The word lists live in embedded dictionary files
(`internal/textvec/dict/`), can be extended with `TEXT_DICT_DIR` (a directory
of additional `*.txt` word lists) and `TEXT_EXTRA_STOPWORDS` in `.env`, and
updated from external sources with `make dict-update`.

**Hashtags are used as they are** — no stopword/verb filtering and no
camel-case splitting (`#go` stays `go`, `#OpenSource` is `opensource`) — and
are extracted from profile and toot HTML via **microformats**: `rel="tag"`
links in all common styles (snac `?t=<name>`, Mastodon `/tags/<name>`,
WordPress `/tag/<name>`) plus h-card (`p-note`) and e-content markup. This
works on the HTML fragments the API already returns, so it costs no extra
requests; microdata (itemscope) is not used by fediverse software and is not
parsed.

Interests are split into **two categories** (words, hashtags) and **two
sections** (profile = your self-description, content = toots including
boosts). Categories mix 0.6/0.4 (words win), sections 0.6/0.4 within each
category (profile wins):

```text
similarity = 0.36 · words·profile cosine   + 0.24 · words·content cosine
           + 0.24 · hashtags·profile cosine + 0.16 · hashtags·content cosine

score = 0.55 · similarity
      + 0.25 · network overlap (jaccard of follow/follower sets)
      + 0.20 · account quality (activity, age, completeness, followers)
      + 0.10 · follows-you bonus,  × 0.3 language penalty,  capped at 1.0
```

Bots, stubs, already-followed and previously-sent accounts are excluded;
every suggestion comes with human-readable reasons, and `matches/latest.md`
shows the score breakdown per category and section for every candidate. The
full reference with all weights, caps and rules:
**[docs/matching.md](docs/matching.md)**.

## Word lists & licenses

The filter lists in `internal/textvec/dict/` are data, not code. Their
origins and licenses at a glance:

| File | Content | Origin / license |
|---|---|---|
| `en/stopwords.txt`, `de/stopwords.txt` | EN/DE stopwords | hand-curated base (this project, MIT); optional additions from [stopwords-iso](https://github.com/stopwords-iso) ("you are free to use this collection any way you like"), merged via `make dict-update` |
| `en/verbs.txt`, `de/verbs.txt` | EN/DE verb forms | hand-curated for fedimatch (this project, MIT) |
| `en/synonyms-curated.txt`, `de/synonyms-curated.txt` | hand-curated synonym groups | project-internal (this project, MIT) |
| `en/synonyms.txt` | generated EN synonym groups | [Open English WordNet 2026](https://github.com/globalwordnet/english-wordnet) (CC BY 4.0), generated via `make dict-update`; see `en/LICENSE-synonyms.txt` |
| `de/synonyms.txt` | generated DE synonym groups | [OpenThesaurus](https://www.openthesaurus.de/) (LGPL 3.0), generated via `make dict-update`; see `de/LICENSE-synonyms.txt` |
| `protect.txt` | terms that must never be filtered | project-internal, seeded from crawled interest terms |

Full attributions, the update mechanism and possible future sources (e.g.
Princeton WordNet, currently not embedded): see **[NOTICE.md](NOTICE.md)**.
The lists are embedded into the binary — nothing is fetched at runtime.

## Setup

```bash
cp .env.example .env   # then fill in the real values (Telegram token, handle, ...)
make build             # local binary in bin/fedimatch
```

`.env` holds all sensitive configuration (credentials, handles, hostnames, real
IPs) **and** all operational limits, and is gitignored — never commit it. The
app loads it at startup (path overridable via `ENV_FILE`); real environment
variables take precedence. See **`.env.example`** for the full reference with
defaults and comments.

## Commands

```bash
./bin/fedimatch serve     # HTTP server + static website (default)
./bin/fedimatch profile   # refresh me.md from your home instance
./bin/fedimatch crawl     # politely crawl the next batch of instances
./bin/fedimatch maps      # regenerate the fediverse maps
./bin/fedimatch match     # score all users, write matches/latest.md
./bin/fedimatch notify    # send the best unsent match via Telegram
./bin/fedimatch sitegen   # regenerate the static website
./bin/fedimatch run       # pipeline: crawl -> maps -> match -> sitegen
./bin/fedimatch help      # usage
```

## Docker

```bash
make data-dir        # create ./data (bind-mounted to /data in the container)
make docker-build    # image fedimatch:local
make docker-run      # docker compose up --build — website on $PORT from .env
```

One-shot jobs (what the cron scripts run):

```bash
docker compose run --rm --no-deps fedimatch run      # daily pipeline
docker compose run --rm --no-deps fedimatch notify   # daily Telegram match (+ sitegen in script)
docker compose run --rm --no-deps fedimatch profile  # weekly profile refresh
```

## Host cron

Copy `scripts/crontab.example` into your crontab (`crontab -e`) and adjust the
paths:

```text
30 3 * * *    .../scripts/daily-pipeline.sh   # crawl -> maps -> match -> sitegen
0 12 * * *    .../scripts/daily-notify.sh     # Telegram match + site rebuild at 12:00 noon
0 4 * * 0     .../scripts/weekly-profile.sh   # weekly profile refresh + site rebuild
```

The scripts use `flock` so overlapping runs never happen, and run one-shot
containers via `docker compose run --rm --no-deps`.

## Gentleness rules (enforced in code)

- `robots.txt` of every instance is respected — **except your own instance**
  (derived from `FEDIMATCH_HANDLE`; disable with
  `CRAWL_IGNORE_ROBOTS_OWN_INSTANCE=false`). The exception is logged at WARN.
- Per-host delays: at least `CRAWL_DELAY_SECONDS` + jitter between any two
  requests to the **same** host (robots crawl-delay raises it); requests to
  different hosts may follow immediately. Descriptive `User-Agent`, per-run
  request budget.
- Hard caps in code: **max 10 instances per run, max 10 users per instance,
  max 5 concurrent instances, max 5 network retries**, never paginate (first
  page only). Configuration can lower, never raise them.
- **Cross-host concurrency** (`CRAWL_MAX_CONCURRENT_INSTANCES`, default 3):
  instances are crawled in parallel by a worker pool, but requests to the
  same host always stay serial — per-host politeness is unchanged, only
  different hosts are contacted at the same time.
- **Network-error retries** (`CRAWL_NETWORK_RETRIES`, default 2, `0`
  disables): transient network failures (connection refused/reset, truncated
  reads, temporary DNS failures) are retried with exponential backoff
  (`CRAWL_RETRY_BACKOFF_SECONDS`, default 5s). Every attempt consumes request
  budget and keeps the per-host delay, so retries stay polite. HTTP status
  errors, timeouts and permanent failures are never retried.
- **Rate-limit backoff** (HTTP 429): a host answering 429 is backed off —
  further requests to it fast-fail without contacting the server — and the
  run **continues** with the remaining instances instead of aborting. A
  `Retry-After` header (seconds or HTTP date) sets the cooldown; once it
  expires the host may be contacted again in the same run. Without a usable
  header the host stays skipped for the rest of the run. The next run
  retries anyway.
- Instances are recrawled at most once per `CRAWL_RECRAWL_HOURS` (default 7 days).
- **Fetch-once caching** (`CRAWL_CACHE_TTL_HOURS`, default 4 weeks): per run,
  each robots.txt (per host) and each profile picture (per URL) is fetched at
  most once, failures included. robots.txt responses are cached in
  `cache/robots/<host>.md` and reused while fresh; a failed refresh keeps the
  stale entry, a failed fetch (5xx, network) without an entry skips the
  instance gently. **Any 4xx on robots.txt (except 429) is treated as "no
  robots.txt": everything is allowed** and not persisted, so it is re-checked
  next run. Avatars record their fetch time in the user profile
  (`avatar_fetched_at`) and are not re-downloaded while fresh; on failure the
  previous picture is kept. Set the TTL to `0` to disable the persistent
  cache.
- **Access-denied circuit breaker** (`CRAWL_MAX_DENIED_PER_HOST`, default 3):
  a host answering too many requests with HTTP 401/403 is skipped for the
  rest of the run — the instance crawl aborts early and further requests to
  that host fail without hitting the server. Per-run only; the next run
  retries. 429 keeps its rate-limit handling.
- **Instance blacklist** (`CRAWL_INSTANCE_BLACKLIST`): comma-separated domain
  suffixes that are never crawled, profiled, mapped or matched. An entry
  blocks the domain **and all its subdomains** (`trolls.example` blocks
  `32903.trolls.example`).

## Test & lint

```bash
make test         # go test ./... -v
make lint         # golangci-lint (strict config in .golangci.yml)
make fuzz         # briefly fuzz the robots/microformats/frontmatter parsers
make secrets-scan # gitleaks: scan git history for leaked secrets
make all          # lint + test + secrets-scan + build
```

The fuzz targets' seed corpora run with every `make test`. The sitegen
golden test compares the whole generated site byte-for-byte against
`internal/sitegen/testdata/golden/` — after an intentional template, CSS or
version change, regenerate with
`GOLDEN_UPDATE=1 go test ./internal/sitegen/ -run TestGoldenSite`.

## HTTP endpoints

- `GET /` — the generated static website (placeholder until the first `sitegen` run).
- `GET /healthz`, `GET /health` — liveness/readiness probes (Docker healthcheck).
- `GET /api/v1/status` — service status, rate limited.

## Notes

- After every command, `status.md` records the outcome (command, timestamps,
  ok/error) so failed cron runs stay visible. On failure you also get a
  Telegram alert when `TELEGRAM_ALERT_ON_FAILURE=true` (default) and the bot
  credentials are configured. Both are best effort and never change the exit
  code.
- A markdown file whose frontmatter fails to parse never aborts a run: it is
  moved to `corrupt/` (quarantine, content preserved), a warning is logged,
  and the next crawl/profile run rebuilds the data. Real I/O errors still
  abort.
- Your instance software matters: servers with a partial Mastodon API (e.g.
  **snac**) may return empty follow lists — discovery then relies on boosts
  and mentions inside toots, and matching on content similarity. The crawler
  degrades gracefully and records the instance status.
- Never send real Telegram messages during testing without meaning it;
  `notify` requires `TELEGRAM_TOKEN` + `TELEGRAM_CHAT_ID` in `.env`.
