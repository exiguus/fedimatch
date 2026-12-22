# fedimatch

Gentle fediverse crawler and matching bot, written in Go. It builds an
interest profile of your fediverse account, politely crawls instances to
discover people you might want to follow, matches them against your interests,
sends you **one match per day via Telegram** (12:00 noon) and generates a
static website from all collected data.

See [AGENT.md](AGENT.md) for the working agreement (conventions, domain rules),
[PLAYBOOK.md](PLAYBOOK.md) for the mission and decision log, and
[docs/matching.md](docs/matching.md) for the full matching algorithm reference.

## How it works

```text
profile (weekly)          crawl (daily)             match + notify (daily)
me.md  ← your bio,   →    instances, users,   →     score users against
posts, boosts,       →    maps of the fediverse           your interests
follows (if the           (robots.txt, delays,      →     Telegram message
API exposes them)         max 10/10, no pagination)       with profile link
                                                 →
                                          sitegen: static website from all
                                          markdown files, served at /
```

Users are discovered from follow/follower lists **and** from your toots:
accounts you **boost** and accounts you **mention** are extracted from the
statuses already fetched — no extra requests — so discovery keeps working on
instances whose follow API returns nothing (e.g. snac). Boosted content also
feeds your interest vector as a strong endorsement signal.

All persistent data is **markdown with YAML frontmatter** in the data
directory (`./data` locally, `/data` in Docker):

```text
me.md                     your profile + interest vector
users/<acct>.md           one profile per discovered user
instances/<domain>.md     one profile per discovered instance
map-instances.md          generated instance map (sub-map overview links)
maps/<domain>.md          one instance sub-map chart per reachable instance
map-users.md              generated user map (sub-map overview links)
maps/<acct>.md            one user sub-map chart per connected user
avatars/<acct>.<ext>      downloaded user profile pictures (raster only)
matches/latest.md         latest scored candidates
matches/<date>_<acct>.md  sent-match history
site/                     generated static website
```

## Matching algorithm

Interest terms are tokenized with strict hygiene: **URLs and handles are
ignored completely**, and short tokens, numbers, stopwords (EN/DE), noise
words and **verbs** are dropped — **nouns and names are kept** (Sachwörter
statt Tunwörter). You can extend the filter with `TEXT_EXTRA_STOPWORDS` in
`.env`. Hashtags form a **separate matching signal**, mixed 50/50 with content
cosine similarity:

```text
score = 0.55 · (0.5 · content cosine + 0.5 · hashtag cosine)
      + 0.25 · network overlap (jaccard of follow/follower sets)
      + 0.20 · account quality (activity, age, completeness, followers)
      + 0.10 · follows-you bonus,  × 0.3 language penalty,  capped at 1.0
```

Bots, stubs, already-followed and previously-sent accounts are excluded;
every suggestion comes with human-readable reasons. The full reference with
all weights, caps and rules: **[docs/matching.md](docs/matching.md)**.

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
docker compose run --rm --no-deps fedimatch notify   # daily Telegram match
docker compose run --rm --no-deps fedimatch profile  # weekly profile refresh
```

## Host cron

Copy `scripts/crontab.example` into your crontab (`crontab -e`) and adjust the
paths:

```text
30 11 * * *   .../scripts/daily-pipeline.sh   # crawl -> maps -> match -> sitegen
0 12 * * *    .../scripts/daily-notify.sh     # Telegram match at 12:00 noon
0 3 * * 0     .../scripts/weekly-profile.sh   # weekly profile refresh
```

The scripts use `flock` so overlapping runs never happen, and run one-shot
containers via `docker compose run --rm --no-deps`.

## Gentleness rules (enforced in code)

- `robots.txt` of every instance is respected — **except your own instance**
  (derived from `FEDIMATCH_HANDLE`; disable with
  `CRAWL_IGNORE_ROBOTS_OWN_INSTANCE=false`). The exception is logged at WARN.
- Delays between requests (`CRAWL_DELAY_SECONDS` + jitter), descriptive
  `User-Agent`, per-run request budget, backoff on HTTP 429.
- Hard caps in code: **max 10 instances per run, max 10 users per instance**,
  never paginate (first page only). Configuration can lower, never raise them.
- Instances are recrawled at most once per `CRAWL_RECRAWL_HOURS` (default 7 days).
- **Instance blacklist** (`CRAWL_INSTANCE_BLACKLIST`): comma-separated domain
  suffixes that are never crawled, profiled, mapped or matched. An entry
  blocks the domain **and all its subdomains** (`trolls.example` blocks
  `32903.trolls.example`).

## Test & lint

```bash
make test         # go test ./... -v
make lint         # golangci-lint (strict config in .golangci.yml)
make secrets-scan # gitleaks: scan git history for leaked secrets
make all          # lint + test + secrets-scan + build
```

## HTTP endpoints

- `GET /` — the generated static website (placeholder until the first `sitegen` run).
- `GET /healthz`, `GET /health` — liveness/readiness probes (Docker healthcheck).
- `GET /api/v1/status` — service status, rate limited.

## Notes

- Your instance software matters: servers with a partial Mastodon API (e.g.
  **snac**) may return empty follow lists — discovery then relies on boosts
  and mentions inside toots, and matching on content similarity. The crawler
  degrades gracefully and records the instance status.
- Never send real Telegram messages during testing without meaning it;
  `notify` requires `TELEGRAM_TOKEN` + `TELEGRAM_CHAT_ID` in `.env`.
