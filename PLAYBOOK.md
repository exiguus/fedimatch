# PLAYBOOK — the fedimatch brief

The original project brief, restructured for later reference. This file holds
the **what and why**; [AGENT.md](AGENT.md) holds the working agreements
(conventions, tooling, definition of done).

## 1. Mission

Find fediverse users worth following — automatically, and gently. fedimatch
builds an interest profile of the owner's account, crawls the fediverse
politely to discover and profile users, maps how instances connect, matches
crawled profiles against the owner's interests, and sends one good match per
day via Telegram with a link to the local profile page (with link preview).

## 2. Core behavior

1. **Own profile & interests.** Use the owner's account to determine who they
   follow and what their interests are (bio, posts, boosts, follows,
   followers). Saved as `me.md` and refreshed regularly (about weekly).
2. **Discovery from the own instance.** Use the owner's instance to find the
   first links to other fediverse instances (peers, home instances of
   follows/followers **and of boosted/mentioned accounts from the owner's
   toots**) as crawl targets.
3. **User profiling.** On other instances, find users and create a markdown
   profile per user; also discover which other instances those users are
   connected to (their follows/followers **and the accounts they boost or
   mention in their toots**) and adjust the fediverse map.
4. **Fediverse map.** Generated from all markdown files in `instances/`:
   per instance how many users were found, how many profiles were created,
   and how the instance is linked to other instances. One markdown file shows
   instances and their connections, another shows users and their connections.
5. **Matching.** Score crawled user profiles against the owner's profile with
   an algorithm that makes user-to-user matching easy to reason about; send a
   message with score and reasons plus a link to the local profile page.
6. **Daily notification.** Send one match per day at **12:00 (noon)** via
   Telegram — only when a good enough match exists ("if possible").
7. **Static website.** After each run, generate a static website from the
   current markdown files (updating/merging them first where necessary:
   same instance linked, user already exists, ...).
8. **Near-network discovery.** Find new users to match in the owner's own
   network: use the current user's follow and follower lists **and the
   accounts they boost or mention** as seeds for discovery and as matching
   signal.

## 3. Crawling rules (non-negotiable gentleness)

- Respect `robots.txt` of every instance (Disallow/Allow + Crawl-delay).
- Crawl with delays between requests (plus jitter) and a descriptive
  User-Agent with contact.
- **Max 10 users** profiled per fediverse instance per run.
- **Never use pagination** — first page of any list endpoint only.
- **Max 10 instances** crawled in one run.
- Per-run request budget; back off on HTTP 429; skip on 5xx; re-crawl an
  instance at most about once per week.
- These are hard caps, enforced in code (`internal/config`): configuration
  may lower them, never raise them.

## 4. Data & storage

- All data is stored as **markdown files with YAML frontmatter** (GitHub
  markdown) in the data directory (`/data` in Docker, host-mounted,
  gitignored):
  - `me.md` — owner profile + interest vectors (2x2 model: words/hashtags x
    profile/content).
  - `users/<acct>.md` — one simple profile file per user with all important
    information; linked to the instance it was found on and to its home
    instance; stubs for accounts only seen in connection lists.
  - `instances/<domain>.md` — instance details: users found, profiles
    created, links to other instances (with via/count), crawl status.
  - `map-instances.md`, `map-users.md` — generated connection maps
    (overview links), with the charts in `maps/<domain>.md` /
    `maps/<acct>.md` sub-maps.
  - `matches/` — latest candidates + history of sent matches.
- Writes are idempotent/merging: re-crawling updates existing files instead
  of duplicating them.

## 5. Matching algorithm

The full reference (tokenization rules, vector weights, score formula,
eligibility, selection, tuning knobs, limitations) lives in
**[docs/matching.md](docs/matching.md)** — update it with every algorithm
change. In short:

- **Tokenization** drops URLs/handles entirely, short tokens, numbers,
  stopwords (EN/DE), noise words and **verbs**; **nouns and names are kept**.
  The word lists are embedded dictionary files (`internal/textvec/dict/`),
  extensible via `TEXT_EXTRA_STOPWORDS`, `TEXT_DICT_DIR` and
  `make dict-update`.
- **Interest vectors (2x2 model)**: two categories (words, hashtags) x two
  sections (profile = self-description, content = toots including boosts),
  stored as `keywords` / `content_keywords` / `profile_tags` / `hashtags`.
  Weighted terms, normalized to max 1.0, capped at 50. Owner profile words:
  bio 5.0, fields 2.0, name 1.0; owner content words: own and boosted toots
  1.0. User profile words: bio 2.0, fields 1.0, name 0.5; user content
  words: toots including reblogs 1.0. Follow bios are not vectorized.
- **Similarity** mixes the four category/section cosines with weights
  0.36 / 0.24 / 0.24 / 0.16 (categories 0.6/0.4 words-over-hashtags,
  sections 0.6/0.4 profile-over-content). Hashtags are never merged into
  word vectors; top 10 displayed and linked to the instance tag page.
- **Score** = 0.55·similarity + 0.25·network jaccard + 0.20·quality
  (+0.10 follows-you bonus, ×0.3 language penalty, capped at 1.0).
- Exclusions: bots, stubs, the owner, already-followed accounts, previously
  sent matches (at selection).
- Output: score plus human-readable reasons (shared interests, shared
  hashtags, mutual connections) so every suggestion is explainable; daily
  send only above `MATCH_MIN_SCORE`. `matches/latest.md` and the website
  matches page show the per-component breakdown (category, section, cosine,
  weight, contribution) for every candidate.

## 6. Operations

- Everything runs in Docker; storage is a host mount at `/data` outside the
  image; cron jobs are triggered from the host:
  - daily pipeline (`crawl → maps → match → sitegen`) at 03:30,
  - daily Telegram notification at 12:00 (also rebuilds the site via
    `sitegen` so the sent match appears on the website),
  - weekly own-profile refresh.
- The static website is served by the same image (`serve` command).
- Telegram credentials and all other configuration (including all limits)
  live in the gitignored `.env` (reference: `.env.example`).

## 7. Decisions log

- "once a day at 12 am" was clarified to **12:00 noon**.
- "find new users in the tooth of the current user" was interpreted as: the
  owner's own network — follow/follower lists seed discovery and matching.
- Stack: **Go** (module `github.com/exiguus/fedimatch`) with Makefile,
  multi-stage Dockerfile, compose, strict golangci-lint, GitHub workflows and
  gitleaks.
- All configuration — secrets *and* limits — lives in `.env`; defaults and
  hard caps are enforced in `internal/config`.
- Storage format: markdown + YAML frontmatter as above; user files named by
  acct (`user@instance.md`) so names stay unique across instances.
- **robots.txt exception (owner decision)**: robots.txt is ignored for the
  owner's own instance only (domain derived from `FEDIMATCH_HANDLE`), because
  the own instance serves `User-agent: * Disallow: /` which would otherwise
  block even the owner profile refresh. Controlled by
  `CRAWL_IGNORE_ROBOTS_OWN_INSTANCE` (default true), logged once per host at
  WARN. All other instances are always checked.
- **Instance software finding**: the owner's instance runs **snac**, whose
  Mastodon-compatible API is partial (lookup/statuses work; following/
  followers return empty; `/api/v2/instance` 404s). The owner follow graph is
  therefore empty on snac and matching relies on content similarity there.
  The crawler degrades gracefully instead of erroring.
- **Discovery from toots (owner request)**: when the follow API yields
  nothing, users are pulled from the statuses themselves — boost authors and
  mentioned accounts (`crawler.StatusAccounts`, zero extra requests, self
  excluded, deduped, boost precedence). They become stubs (sources `boost` /
  `mention`), seed the crawl queue via their home instances, and grow the
  instance map (link origin `status`). Boosted content also feeds the owner
  interest vector (weight 3.0).
- Static website: generated into `<data>/site/` by `internal/sitegen`
  (html/template + goldmark safe mode — raw HTML in bios is omitted),
  rebuilt from scratch on every run, served at `/` by the `serve` command.
- Operations: host cron triggers one-shot containers
  (`docker compose run --rm --no-deps fedimatch <cmd>`) via `scripts/`;
  daily pipeline 03:30, Telegram notify 12:00, weekly profile Sun 04:00;
  `flock` prevents overlapping runs.
- **Hashtags as a separate matching point (owner request)**: hashtags are
  removed from content vectors and matched as their own cosine component,
  mixed 50/50 with content. Top 10 hashtags are listed in profiles and on the
  website profile pages (top 5 in the website user list, next to keywords),
  each linked to `https://<instance>/tags/<tag>`. Tags that tokenize to
  nothing (numbers, short, stopwords, verbs) are dropped.
- **Token hygiene (owner requests)**: tokens shorter than 2 characters, pure
  numbers, special characters (as separators), EN/DE stopwords
  ("the", "their", "they", "his", "her", ...), URL/contraction noise words
  and user-defined `TEXT_EXTRA_STOPWORDS` are dropped. Content keywords are
  capped at 50 terms.
- **URLs ignored (owner request)**: full URLs, www-URLs, bare domains
  (common-TLD allowlist) and mention/email handles are removed before
  tokenization — no URL part ever becomes an interest term.
- **Nouns kept, verbs dropped (owner request)**: built-in EN/DE verb lists
  (base forms + frequent inflections) approximate "Sachwörter statt
  Tunwörter" without a heavy POS-tagger dependency. Ambiguous words lean
  verb, except high-value content words like "open" (#OpenSource).
  Limitation and possible future POS-tagger replacement are documented in
  `docs/matching.md`.
- **Crawl queue priority**: the owner's own network (own instance + homes of
  follows/followers/boosts/mentions) is crawled before peer-discovered
  instances, so the near network is profiled first.
- **Instance blacklist (owner request)**: `CRAWL_INSTANCE_BLACKLIST` holds
  domain suffixes; an entry blocks the domain and all subdomains
  (`trolls.example` blocks `32903.trolls.example`). Enforced in
  the crawl queue, peer/connection recording, owner stubs, matching
  eligibility and map generation; existing blacklisted files were removed
  from the data directory.
- **Instance map sub-maps (owner request)**: the instance graph is split
  into one `maps/<domain>.md` sub-map per reachable instance (the main
  file `map-instances.md` keeps only the overview links); the website
  generates one sub-page `maps/<domain>.html` per instance (with
  back/prev/next links to the neighbouring instances) instead of
  rendering the charts inline with anchor links. Markdown file links in
  the map bodies are rewritten to the generated HTML pages. Stale
  sub-maps are removed on regeneration. Originally these were numbered
  `map-instances-<n>.md` parts of 50 instances each; renamed to
  per-instance files named after the domain (owner request).
- **User map sub-maps (owner request)**: the user follow graph had the same
  problem — one inline chart with ~200 nodes (follow targets became
  implicit mermaid nodes) that mermaid could not render. It is now split
  into **one sub-map per connected user**: `map-users.md` keeps only the
  overview links, and each `maps/<acct>.md` holds one user's small
  `flowchart LR` follow chart
  (30 follow edges per chart, blacklisted targets excluded). Only nodes
  that take part in a drawn edge are declared (isolated nodes flatten the
  dagre layout), follow targets get proper labels, and accts stay in code
  spans so the markdown renderer does not turn them into mailto: links.
  Charts render at natural size (`useMaxWidth: false` + scroll container)
  instead of being downscaled into unreadable strips. The website generates
  one `maps/<acct>.html` sub-page per user via the same sub-page writer
  as the instance maps, with prev/next navigation within the user family.
  The map landing page carries no
  tables anymore — only the overview links (the browsable lists live on the
  users/instances pages). Originally numbered `map-users-<n>.md` parts;
  renamed to per-user files named after the acct (owner request).
- **Instance maps filtered to reachable instances (owner request)**: the
  instance map (overview, sub-maps, chart nodes and edges) only
  contains instances whose crawl ended with HTTP 200 — including redirects
  that end in 200 (`crawl_status: ok`, the Go client follows redirects).
  Discovered/error/robots-denied instances stay in the data directory and
  on the instances pages but no longer appear in the maps.
- **User avatars (owner request)**: full profile crawls download the
  account's `avatar` image through the polite client (robots.txt, delay,
  budget apply; failures are non-fatal and keep the previous avatar). Only
  raster types (png/jpeg/webp/gif/avif) are stored — SVG is skipped so
  served files cannot carry scripts. Files live in `data/avatars/`, the
  file name is recorded in the user frontmatter (`avatar:`), sitegen copies
  them into the site and the user profile page shows the image.
- **Telegram link preview (owner request)**: the daily message links only to
  the local profile page (the external follow link was dropped) with the web
  page preview enabled. User pages emit OpenGraph tags (og:title, og:image =
  avatar, og:url) with absolute URLs built from `WEB_BASE_URL`, so Telegram
  renders the match's avatar as the preview image. `WEB_BASE_URL` must be
  publicly reachable — Telegram fetches the preview server-side, so a
  localhost URL yields no preview.
- **Profile dates as tables (owner request)**: created/last-status/
  last-crawled/first-seen dates render as a table at the very bottom of the
  markdown profiles (me.md, users, instances) and of the website profile
  pages.
- **Top-match highlighting (owner request)**: users with a match score >=
  `MATCH_HIGHLIGHT_SCORE` (default 0.8) are highlighted in the website user
  list and on their profile page.
- **Tag lists on profile pages (owner request)**: keywords and hashtags
  render as vertical lists on the website profile pages (the inline chip
  row looked broken).
- **Landing page top matches**: verified already capped at the 10 highest
  scores (`topMatchesLimit` in `internal/sitegen`) — no change needed.
- **2x2 matching model (owner request)**: interests are split into two
  categories (words, hashtags) and two sections (profile = self-description,
  content = all toots including boosts). Weights: words:hashtags = 0.6:0.4,
  profile:content = 0.6:0.4 within each category, giving component weights
  0.36 / 0.24 / 0.24 / 0.16. New storage fields `content_keywords` and
  `profile_tags` (owner and users); `me.md` `interests` became `keywords`.
  User toot content is now vectorized (before: hashtags only). Follow bios
  are no longer vectorized (neither profile nor content); boosts count as
  content with the same weight as own toots (before: 3.0 owner-only). Every
  candidate's breakdown (cosine, weight, contribution per component) is
  shown in `matches/latest.md` and on the website matches page.
- **Dictionary mechanism (owner request)**: stopword/verb lists moved from
  Go constants to embedded word files (`internal/textvec/dict/`), unioned
  into one drop list. `TEXT_DICT_DIR` appends external `*.txt` lists at
  startup, `make dict-update` (`cmd/dict-gen`) merges pinned
  external sources minus `dict/protect.txt` (guards real match terms like
  `open`, `self`, `web` that stopwords-iso would drop). No NLP library
  adopted — see `docs/library-decision.md` (jdkato/prose archived, German
  POS tagging not available in pure Go).
- **Hashtags as-is + microformats (owner request)**: hashtags bypass all
  word filters (stopwords, verbs, short tokens, numbers) and are used as
  whole lowercased tags — no camel-case splitting (`AddTag` rewritten,
  `splitCamel` removed; collection-side `filterTags`/`validTags`/
  `statusTagNames` filters removed). Hashtag extraction rewritten as a
  microformats parser (`internal/crawler/microformats.go`, new dependency
  `golang.org/x/net/html`): `rel="tag"`/`hashtag`/`u-tag`/`u-category`
  links, name from link text with URL fallback, covering snac `?t=`,
  Mastodon `/tags/` and WordPress `/tag/` styles; h-card `p-note` and
  e-content unwrapping wired into bio/content extraction. Found while
  checking the owner's instance: its bio hashtags use `?t=` URLs, which the
  old `/tags/`-only regex missed entirely (owner `profile_tags` was empty
  despite ~30 bio hashtags). All parsing happens on API-returned fragments —
  no extra requests; microdata (itemscope) is not emitted and not parsed.
- **Crawled/total counts on list pages (owner request)**: the users and
  instances overview pages showed only the absolute count in their
  description line. They now show both: "N of M profiles fully crawled
  (rest are stubs)" and "N of M instances crawled (rest only discovered)".
  Counted in `internal/sitegen` (`countCrawledUsers` = non-stub,
  `countCrawledInstances` = any crawl status beyond `discovered`).
- **Fetch-once cache for robots.txt and avatars (owner request)**: both are
  now cached with a 4-week TTL (`CRAWL_CACHE_TTL_HOURS`, default 672h, `0`
  disables). Per run each robots.txt (per host) and each avatar (per picture
  URL) is fetched at most once, failures included. robots.txt entries persist
  as markdown in `cache/robots/<host>.md` (`storage.RobotsCachePath`); the
  client state machine (`crawler.NewClientWithCache`, production path only)
  uses fresh entries without fetching, keeps and uses stale entries when a
  refresh fails, and skips the instance gently when a fetch fails without any
  entry. A 404 (no robots.txt) is deliberately **not** persisted — re-checked
  next run so later-added restrictions are honored. Avatars store their fetch
  time in the user profile (`avatar_fetched_at`, new `model.User` field) and
  are skipped while fresh; on failure the previous picture is kept. Legacy
  avatars without a fetch timestamp are refetched once.
- **Robots.txt 4xx = no robots.txt, plus access-denied circuit breaker
  (owner decision)**: any 4xx on robots.txt — except 429, which keeps its
  rate-limit handling — is treated like 404: everything allowed, not
  persisted, re-checked next run (`fetchRobots` now matches the whole 4xx
  range on `HTTPStatusError`; 429 arrives as the separate `RateLimitedError`
  type and never matches). Motivation from live runs: media CDNs answer
  robots.txt with 401/403 (bot protection) while serving the actual files
  fine, which previously cost all avatars on those hosts (e.g. a large
  instance's media host). Additionally, a host that answers too many
  requests with 401/403 is now skipped for the rest of the run
  (`CRAWL_MAX_DENIED_PER_HOST`, default 3): the client counts denials per
  host in `doRequest`, fast-fails further requests via `HostDeniedError`
  before delay/robots, and the runner aborts the instance crawl early
  (status `error` with note) instead of tolerating denied statuses
  fetches/directory lookups. Avatar skips on denied hosts log at DEBUG (the
  client already warned once per host). Per-run, in-memory only. `crawlInstance`
  was refactored (robots section extracted into `checkRobots`, skip logic
  into `skipInstance`) to stay within the gocognit limit.
- **Stub expiry (step 1 of the optimization list)**: never-crawled stubs
  accumulate ~250-320 per run and every run re-reads all files. New
  `CRAWL_STUB_TTL_DAYS` (default 30, `0` disables) prunes user stubs
  (`stub: true`) and instance stubs (`crawl_status: discovered`) older than
  the TTL at the start of each crawl run, before the queue is built.
  `storage.PruneExpiredStubs` deletes conservatively: crawled profiles are
  never touched and stubs with a missing/unparseable `first_seen` are kept.
- **Per-host delay scheduling (step 2)**: the client formerly slept
  `CRAWL_DELAY_SECONDS` + jitter before *every* request, so an 8-minute run
  was almost pure sleep. Now `waitHost`/`hostWait` track the last contact
  per host (`lastRequest` map) and sleep only the remaining per-host delay;
  first contact with a host and requests to other hosts proceed immediately.
  Two requests to the same host stay at least the delay apart (robots
  crawl-delay raises it); the between-instances pause is unchanged. Note:
  with the serial runner this saves roughly one delay per distinct host per
  run; the multiplicative win requires cross-host concurrency (queued).
- **Cross-host concurrency (step 3)**: `CRAWL_MAX_CONCURRENT_INSTANCES`
  (default 3, hard cap 5) lets a worker pool crawl different instances in
  parallel. Per-host politeness is preserved by a per-host lock around
  wait + request (robots.txt fetch included, so fetch-once per run still
  holds); budget reservation became atomic (`takeBudget`); each worker keeps
  its own `Report`, merged after the WaitGroup; `WriteMarkdown` now uses
  unique temp files + atomic rename so concurrent same-path writes cannot
  collide; avatar fetch-once got a mutex with double-check. Verified with
  `go test -race` (clean) plus timing tests: same-host requests serialize,
  different-host requests parallelize, concurrent budget never overspends.
- **Corrupt-file resilience (step 4)**: one unparseable markdown file
  formerly aborted whole commands (`ListUsers` returned on the first bad
  file, killing match/maps/sitegen/crawl-queue runs). Now `ReadMarkdown`
  quarantines such files — moves them to `corrupt/<relative-path>` (content
  preserved for inspection), records them on the store and returns a typed
  `*CorruptError`. List operations skip corrupt files (real I/O errors like
  permissions still abort); `LoadMe`/`LoadUser`/`LoadInstance` treat a
  corrupt file like a missing one so the next save rebuilds it
  (self-healing); sitegen treats a corrupt map file like a missing one; the
  CLI logs a WARN per quarantined file after every command. The robots
  cache already treated any read error as a cache miss, so a corrupt cache
  entry is now quarantined and refetched automatically.
- **Network-error retries (step 5)**: a transient network failure (connection
  refused/reset, broken pipe, truncated read, temporary DNS failure) formerly
  aborted the whole instance crawl — one dropped connection cost the entire
  instance for the run. Now `doRequest` wraps the single attempt
  (`requestOnce`) in a retry loop: up to `CRAWL_NETWORK_RETRIES` (default 2,
  hard cap 5, `0` disables) retries with exponential backoff
  (`CRAWL_RETRY_BACKOFF_SECONDS`, default 5s, doubling). Every attempt
  consumes request budget and waits `max(per-host delay, backoff)` via
  `waitHost`, so retries never weaken politeness; robots.txt fetches retry
  too (same code path). Timeouts, context cancellation, HTTP status errors
  and permanent failures (certificate errors, NXDOMAIN) are never retried —
  classified by `retryableNetworkError` (explicit syscall/EOF/DNSError
  checks; the deprecated `net.Error.Temporary()` is avoided). Verified with
  hijack-based fake servers (connection dropped without response): retry
  then succeed, exhausted retries, no retry on 500/429, budget stops
  retries, backoff/delay spacing timing tests, robots-fetch retry, plus a
  classification table test.
- **Rate-limit backoff, run continues (step 6)**: an HTTP 429 formerly
  aborted the whole crawl run (`crawlOne` set the worker-pool abort flag), so
  one busy instance cost all remaining instances for the day. Now the client
  marks the host rate-limited for the rest of the run (WARN once per host):
  the current instance crawl stops early (rate errors propagate through
  info/peers/directory/connections via the new `isRateLimited` helper, which
  covers both `RateLimitedError` and the new `HostRateLimitedError`),
  further requests to that host fast-fail in `getAccept`/`getRaw` without
  contacting the server or consuming budget, avatars from it stay quiet, and
  `crawlOne` counts the instance as skipped while the run **continues** with
  the remaining instances. Budget exhaustion still aborts the run. Per-run,
  in-memory — the next run retries. Verified: client fast-fail test (no
  server hit, no budget spent, other hosts unaffected) and a runner test
  with one 429-ing and one healthy instance (run completes, healthy instance
  crawled, rate-limited host hit exactly twice).
- **Retry-After honored (step 6 follow-up, owner decision)**: the breaker
  first skipped a 429-ing host for the rest of the run regardless of the
  server's hint. Now `rateLimitCooldown` parses the `Retry-After` header
  (delta-seconds or HTTP date per RFC 9110) into a per-host cooldown end
  time; while active, requests fast-fail, and once expired the entry is
  deleted and the host may be contacted again within the same run. Missing,
  unparseable or non-positive values keep the gentle default: skip for the
  rest of the run (zero-time sentinel). Verified with a fake-clock client:
  cooldown parsing table, seconds + HTTP-date expiry allowing retry, and an
  invalid header keeping the per-run skip even hours later.
- **Run observability (step 7)**: failed cron runs were only visible in
  container logs, which rotate away. Now every command writes `status.md`
  (markdown + frontmatter: command, started, finished, ok, error) into the
  data directory after it finishes — `model.RunStatus` +
  `storage.SaveRunStatus`/`LoadRunStatus`, written by `cli.finishCommand`.
  On failure the owner additionally gets a plain-text Telegram alert
  (`notify.Sender.SendAlert`, reusing the extracted `postText` helper;
  rune-safe truncation to the 4000-char Telegram limit) when
  `TELEGRAM_ALERT_ON_FAILURE` (default true) and the bot credentials are
  configured. Usage errors skip both (no status spam for typos); status
  writes and alert delivery are best effort and never change the exit code.
  The cli package gained its first test file (finishCommand via
  export_test.go aliases): success/failure status contents, alert posted on
  failure, alert disabled, no credentials, usage error — all against a fake
  Bot API.
- **Fuzz tests + golden sitegen test (step 8)**: the hand-written parser
  tests only covered known inputs. Added native Go fuzz targets with seed
  corpora — `FuzzParseRobots`, `FuzzExtractTags`, `FuzzProfileNote`,
  `FuzzStatusContent` (crawler) and `FuzzSplitMarkdown` (storage) — with
  real invariants (crawl delay never negative, tags non-empty/lowercased/
  deduplicated, split errors always *FormatError). Seeds run with every
  `go test`; `make fuzz` mutates briefly per target (one `-fuzz` pattern per
  go test run). Brief fuzzing sessions (20-30s per target, up to ~700k
  execs) found no crashes. Notable near-miss investigated: huge/NaN/Inf
  crawl-delays overflow the float→time.Duration conversion to a negative
  value, but `parseRobots` aggregates with max-from-zero so the negative
  never surfaces — latent fragility, no live bug, left unchanged.
  Additionally `TestGoldenSite` regenerates the whole site from a fixed
  fixture (fixed clock/scores/breakdowns) and compares every file
  byte-for-byte against `internal/sitegen/testdata/golden/` (17 files),
  regenerable via `GOLDEN_UPDATE=1`; verified it fails on intentional drift
  and passes after restore.
- **Robustness limits (step 8 follow-up)**: the two residual risks flagged
  after step 8 are now bounded. (1) robots.txt `Crawl-delay` values are
  clamped to `maxCrawlDelaySeconds` (24h) in `addCrawlDelay` — huge values
  (9999999999, 1e19, +Inf) previously overflowed the float→time.Duration
  conversion into negative durations (masked by max-from-zero aggregation;
  supersedes the "left unchanged" note above), while NaN, non-positive and
  unparseable values are ignored. (2) HTML tree recursion in
  `microformats.go` is capped at `maxHTMLDepth` (256): `walk` and
  `textContent` stop descending beyond the cap, and `innerHTML` refuses
  subtrees deeper than it (measured iteratively via `subtreeDepth`, since
  `html.Render` recurses per level too). The cap sits deliberately below
  x/net/html's own 512-node open-stack parse limit so it stays live and
  testable through the public API; `TestExcessiveNestingParseError`
  documents the parser bound and doubles as a canary for x/net upgrades.
  Over-deep markup degrades gracefully: tags beyond the cap are not
  extracted, an over-deep profile note passes the fragment through
  unchanged, an over-deep e-content renders as an empty segment.
- **Crawl runner file split (step 9)**: `internal/crawler/crawl.go` had grown
  to 1137 lines and is now split by concern into four files — a pure code
  move, verified line-for-line identical (1039 moved lines diffed verbatim,
  const values unchanged, full test suite + race + lint green before and
  after): `crawl.go` (229 lines, run orchestration: `Runner`, worker pool,
  `Report`, `crawlJobs`, `parseTimeStr`), `queue.go` (158, candidate
  collection from stored instances/owner network/user homes, blacklist and
  recrawl filtering, sorting), `instance.go` (333, per-instance crawl:
  robots check, instance info, peers, directory, instance profile body) and
  `user.go` (467, per-user profiling: avatars, statuses, connections,
  interest vectors, user profile body). Constants moved to their consuming
  files; `softwareMastodon` and `maxStoredConnections` moved to
  `mastodon.go`, where they are used.
- **Fuzz workflow (CI step)**: new `.github/workflows/fuzz.yml` runs real
  mutational fuzzing of all five targets (`FuzzParseRobots`,
  `FuzzExtractTags`, `FuzzProfileNote`, `FuzzStatusContent`,
  `FuzzSplitMarkdown`) as a parallel matrix job — 30s smoke runs on push and
  pull requests, a weekly long run (Mondays 03:00 UTC, 5m per target), and
  manual dispatch with an adjustable `fuzz_time` input. Crashing inputs are
  uploaded as workflow artifacts (`actions/upload-artifact@v7`) so a fuzz
  failure is reproducible locally. Validated with actionlint (clean) and the
  exact `go test -fuzz` command shape run locally. Action versions researched
  current as of 2026-12-22 (checkout@v7, setup-go@v7 with `go-version-file:
  go.mod`).
- **CI workflow modernization (owner request)**: all workflows updated to
  current action majors (versions researched 2026-12-22) and best
  practices: checkout@v7, setup-go@v7 (`go-version-file: go.mod` instead of
  a hardcoded version input; built-in module cache replaces the explicit
  actions/cache step), golangci-lint-action@v9 as a single step (the action
  lints itself — the old install-then-run split was redundant; linter still
  pinned to v2.12.2 = local version), docker setup-qemu/setup-buildx/
  login-action@v4, build-push-action@v7, trivy-action@v0.36.0 with pinned
  trivy v0.77.0 (replaces `docker run trivy:0.44.0 ... || true`;
  `exit-code: "0"` keeps the scan informational but explicit), gitleaks
  pinned to v8.30.1 = local version instead of `@latest`. Hardening:
  least-privilege permissions (ci.yml no longer grants `packages: write`
  for a non-publishing run), `persist-credentials: false` on checkout,
  concurrency groups (publish never cancels mid-flight), job timeouts,
  `go test -race`. The e2e step was rewritten (curl `--retry` instead of a
  log-grep loop, trap-based container cleanup, fixed local test tag instead
  of expanding the newline-separated publish tag list) and verified
  end-to-end against a locally built image (healthz + /api/v1/status pass);
  actionlint is clean on all four workflows. Optional, not done: pinning
  actions by commit SHA.
- **Per-candidate first-matched dates in the top-matches table (owner
  request)**: the shared `scoretable` template (landing page "Top matches"
  and matches page "Current top candidates") gained a Date column showing
  when each candidate was first made a match. The scorer stamps every
  newly eligible candidate with `first_matched` (RFC3339) in its user
  profile frontmatter — once, never overwritten, body preserved
  byte-for-byte (`ScoreAll` → `stampFirstMatched`, load-modify-save via
  `LoadUser`/`SaveUser`); re-crawls preserve the field
  (`crawlUser` merge list). The table renders the per-candidate date
  (empty when never stamped). Verified live: `match` stamped a scratch
  user profile, `sitegen` rendered the date on both pages, and a second
  `match` run left the stamp unchanged. Unit tests cover stamping,
  persistence, body preservation and no-overwrite; golden files
  regenerated (diff = only the new column with per-candidate dates).
  An earlier iteration showed the same match-run date on all rows
  (scores are re-computed on every sitegen run); the owner requested
  per-candidate dates instead.
- **Startup config validation (optimization list)**: the CLI now runs
  `Config.Validate(command)` (`internal/config/validate.go`) before
  dispatch. Checks are scoped to what the command uses and all problems
  are joined into one error: handle set/parseable for profile/crawl/run
  (a malformed handle silently disabled the own-instance robots exception
  via empty `OwnDomain`), Telegram credentials + `MATCH_MIN_SCORE` in
  [0,1] (NaN/+Inf pass `getFloat`!) + absolute http(s) `WEB_BASE_URL` for
  notify, `MATCH_HIGHLIGHT_SCORE` in [0,1] + `WEB_BASE_URL` for
  sitegen/run, numeric `PORT` 1–65535 for serve. Validation failures flow
  through `finishCommand`, so they land in `status.md` and trigger the
  Telegram failure alert like any other cron failure; unknown commands
  still yield the usage error. Crawler limits keep their silent
  fallback-to-default rule; `TRUSTED_PROXIES`/`TEXT_DICT_DIR` problems
  remain warn-and-continue (the CLI warning no longer mislabels every
  Load error as "failed to parse TRUSTED_PROXIES"). Verified live with
  `ENV_FILE=/dev/null` and a scratch data dir: invalid handle/port/NaN
  score each fail fast with exit 1 and a clear message, three
  simultaneous problems are all reported at once, valid configs run
  unchanged, and a bad `TEXT_DICT_DIR` still only warns.
- **Startup config validation, extended to all patterns (owner request)**:
  the previously deferred checks are now implemented. A malformed
  (non-empty) `FEDIMATCH_HANDLE` is a hard error for every known command;
  an unset handle still only fails profile/crawl/run and warns elsewhere.
  `TRUSTED_PROXIES` is a hard error for serve (its only consumer) and a
  warning elsewhere; `TEXT_DICT_DIR` is a hard error for all
  vector-building commands (profile/crawl/match/notify/sitegen/run —
  matching builds a textvec builder too) and a warning for serve/maps.
  `MATCH_MIN_SCORE` is now checked for match/run as well,
  `MATCH_HIGHLIGHT_SCORE` for notify, `WEB_BASE_URL` for serve.
  `Load()` no longer returns an error — all reporting moved into
  `Validate` (hard errors) and the new `FallbackWarnings` (warnings):
  every limit key whose getter silently fell back to its default for an
  invalid non-empty value now produces a startup warning, mirroring the
  getters exactly via shared parse helpers. The fallback behavior itself
  is unchanged (gentleness domain rule). Found while mirroring the
  getters: `CRAWL_NETWORK_RETRIES=0` falls back to 2 although AGENT.md
  and .env.example document "0 disables" (getInt rejects 0; the
  duration getters allow it) — flagged to the owner, not changed; the
  new warning makes the mismatch visible.
- **`CRAWL_NETWORK_RETRIES=0` fix (owner delegated the decision)**: the code
  contradicted the documented "0 disables" rule — `loadCrawl` used `getInt`,
  which falls back on `<= 0`, so 0 silently became the default 2. Fixed with
  a `getNonNegativeInt` getter (zero valid, negative/unparseable still fall
  back) used only for that key; the hard cap still applies, and the retry
  loop already treats 0 as "no retries" (`attempt > NetworkRetries` on the
  first failure). `FallbackWarnings` gained a matching `kindNonNegativeInt`
  so 0 no longer warns while negative/unparseable values still do. Tests:
  zero disables, negative falls back, hard cap holds; warnings table rows
  for 0 (no warning) and -1 (warning). Verified live in the binary and in
  a one-shot container run.
- **Synonym-aware word matching (owner request)**: hand-curated synonym
  groups in `dict/<lang>/synonyms-curated.txt` plus generated groups in
  `dict/<lang>/synonyms.txt` (from `cmd/dict-gen`: OEWN 2026/CC BY 4.0
  for EN ~19k synsets, OpenThesaurus/LGPL 3.0 for DE ~25k groups) give
  partial credit (`synonymWeight = 0.5`) in word-vector cosine via
  `textvec.CosineWithSynonyms` / `Builder.Cosine`. Hashtag cosine stays
  exact-only. No runtime NLP library adopted — the evaluated candidates
  (bobadilla-tech/thesaurus-go, coreruleset/wnram, raitucarp/gown,
  fluhus/gostuff) were either too new/unproven, too heavy, or English-only.
  German uses OpenThesaurus under its LGPL dual-license option (notice in
  `dict/de/LICENSE-synonyms.txt`); English uses OEWN under CC BY 4.0
  (notice in `dict/en/LICENSE-synonyms.txt`). See
  `docs/library-decision.md` section 8 for the full research. Synonym lists
  are extensible via `TEXT_DICT_DIR` and `synonyms-curated.txt`;
  regenerate generated files with `go run ./cmd/dict-gen synonyms`.
- **Unified dictionary generator (owner request)**: the bash
  `scripts/dict-update.sh` (stopwords) and the Go `cmd/synonyms-gen`
  (synonyms) were merged into a single Go tool `cmd/dict-gen` with
  subcommands `stopwords`, `synonyms`, `all`. `make dict-update` now runs
  `go run ./cmd/dict-gen all`. Both use the same SHA256-pinned download
  helper, the same error handling, and the same code style. The stopwords
  protect-list semantics were preserved exactly (protect list wins over
  the whole merged result, matching the original `comm -23` behavior).
  Running the tool for the first time expanded the stopword lists
  significantly (EN ~128→1202 words, DE ~807→596 words) because the old
  bash script had never actually been run — the committed files only
  contained the hand-curated base. `please` and `today` were added to
  `dict/protect.txt` as real content words that stopwords-iso wrongly
  classes as stopwords. Documentation in `docs/matching.md` and
  `docs/library-decision.md` was restructured to describe both dictionary
  types in a single unified section.
- **Protect-list minimization (owner request)**: `dict/protect.txt` was
  reduced from 122 words to 19. Analysis showed that all 122 words appear
  in stopwords-iso, but most are function words, abbreviations, or
  conversational markers that carry no interest signal and should be
  filtered. Six words (go, make, use, used, using, work) were already
  filtered by verbs.txt and never needed protection. The remaining 19
  are genuine interest terms that stopwords-iso wrongly classes as
  stopwords: ai, big, cs, free, group, home, html, member, mensch, name,
  new, old, open, self, shell, site, test, web, world. The tokenization
  tests were updated to use interest-term words (linux, rust) instead of
  function words (please, today) as "should be kept" examples.
- **E2E test fixes (2026-12-28)**: a full end-to-end test run surfaced six
  issues, all fixed. (1) Grammar: site tagline "That send" → "That sends".
  (2) Schedule collision: weekly profile moved from Sun 03:00 to Sun 04:00
  to avoid overlapping the daily pipeline at 03:30. (3) Sitegen tolerance:
  `sitegen` formerly hard-required `me.md` (via `ScoreAll`), making it
  impossible to generate the site on a fresh install; `matchScores` now
  checks `LoadMe()` first and returns empty score maps with a warning when
  the owner profile is absent. (4) Compose project name: explicit
  `name: fedimatch` in docker-compose.yml prevents container name
  collisions with other projects using a directory named "source".
  (5) Avatar optimization: `loading="lazy"` on avatar img tags, plus
  lossy WebP conversion with downscaling in sitegen
  (`internal/sitegen/avatar.go`) — images are decoded, downscaled to
  max 256px preserving aspect ratio, and encoded as lossy WebP
  (quality 80) via `github.com/deepteams/webp` (pure Go, zero CGo).
  Animated GIFs reduced to first frame; undecodable files copied as-is.
  An initial lossless-WebP attempt using `nativewebp` was rejected
  after testing showed JPEG sources grew up to 3x larger (lossless
  cannot compress JPEG artifacts efficiently). Verified with lossy
  WebP: 45MB → 4.7MB avatar data (90% reduction), sitegen ~26s.
  New dependencies: `golang.org/x/image` (scaling),
  `github.com/deepteams/webp` (lossy WebP encoding). (6) List
  pagination: user and instance list pages are now paginated at 500
  entries per page with prev/next navigation
  (`internal/sitegen/data.go` `paginateRows`, `pageFileName`,
  `pageLinkName`). Verified: users/index.html 1.2MB → 147KB (9 pages),
  instances/index.html 431KB → 69KB (7 pages).

## 8. Status

All core packages are implemented, tested and lint-clean: CLI with
subcommands (`serve`, `profile`, `crawl`, `maps`, `match`, `notify`,
`sitegen`, `run`), polite crawler, owner profile builder, matching, maps,
Telegram notify, static site generator + serving, Docker/compose with
host-mounted `/data`, host cron scripts, toot-based discovery (boosts and
mentions). The matching algorithm is documented in `docs/matching.md`.

Verified live (2026-12-22): fresh data directory, owner profile refresh
(50 clean interest terms, mentioned accounts stubbed), and repeated gentle
pipeline runs at default caps (clean data → profile → pipeline → notify),
each ending with a **real Telegram notification sent** for the best unsent
candidate (recorded in `matches/` with `sent: true`). Website serving the
fresh site on the configured port with all features (hashtag lists, dates
tables, named map sub-pages, top-10 landing). Instance blacklist active
(incl. subdomains). Lint, tests, gitleaks and build green.

**Ops gotcha (learned 2026-12-22)**: wiping `./data` via `mv` leaves the
long-running server container mounted to the moved directory inode — it
keeps serving the old data. One-shot `docker compose run` containers always
get fresh mounts, so jobs are unaffected. After a data wipe, recreate the
server: `docker compose up -d --force-recreate`.

Not yet done: the first host crontab installation, and long-running crawls
over many days (a full-budget run takes ~7 minutes). Real Telegram sends
happen only on explicit owner request.

Verified live (2026-12-22, 2x2 model): fresh data directory, image rebuilt,
`profile` (81 keywords / 22 hashtags across the four vectors), full pipeline
(crawl → maps → match → sitegen; 17 candidates, 216 users, 321 instances,
`matches/latest.md` with summary + per-component detail tables) and a real
Telegram notification for the best candidate (recorded in `matches/` with
`sent: true`). Server recreated on the fresh data, website serving the new
breakdown tables.

Verified live (2026-12-22, hashtags as-is + microformats): image rebuilt,
`profile` now populates `profile_tags` from the owner bio (~25 tags via snac
`?t=` links, 47 hashtags total), second pipeline run on top of the existing
data (36 candidates, 406 users, 467 instances; top similarity 0.106 vs 0.031
before, with #opensource/#privacy hashtag matches). Server healthy, website
serving the new tables. No notification sent on this run.

**Decision (2026-12-29): self-hosted mermaid instead of the CDN.** The
strict Content-Security-Policy on fedimatch.exiguus.app (`script-src 'self'
'unsafe-inline'`) blocks the jsdelivr script, so map charts did not render.
The ESM build cannot be vendored as one file (its 30KB entry lazy-loads
`chunks/`), so the single-file UMD build `mermaid.min.js` (v11.17.2, 3.5MB,
SHA256-pinned) is vendored in `internal/sitegen/vendor/`, embedded via
`go:embed` (`vendor.go`) and written to `site/vendor/` on every sitegen run;
the map sub-page template loads it via the `Root` prefix like `style.css`.
The MIT license text ships in `site/vendor/LICENSE-mermaid.txt` and is
attributed in NOTICE.md. Updates go through `make vendor-mermaid` (pinned
version + SHA256 in the Makefile). Golden tests verify vendored assets
against their source files instead of duplicating 3.5MB in testdata.
Verified: build, lint, golden tests green, no CDN references left in the
generated HTML; browser check of the actual chart rendering is left for
owner review.

**Verified live (2026-12-29, self-hosted assets local e2e)**: image built as
`fedimatch:e2e` (production image untouched), scratch copy of the production
data (125MB, `/tmp/fedimatch-e2e-data`), one-shot containers for `maps`
(87 instance maps, 4521 users), `match` (508 candidates) and `sitegen`, then
server on 127.0.0.1:8084. All endpoints 200 with correct MIME types: `/`,
`/robots.txt` (`User-agent: *` / `Disallow: /`), `/favicon.ico`
(image/vnd.microsoft.icon), `/favicon.png` and `/apple-touch-icon.png`
(image/png), `/vendor/mermaid.min.js` (served SHA256 matches the Makefile
pin), `/vendor/LICENSE-mermaid.txt`, `/style.css`, list pages, user page and
WebP avatar; 404 for unknown paths; 3 icon link tags per head; zero jsdelivr
references. Headless Chrome rendered a map sub-page from the self-hosted
bundle: 43 nodes / 86 edges as SVG, screenshot visually verified. Regression
test `TestNoExternalEmbeddings` now guards the invariant. Not covered (need
separate owner authorization): live `crawl`/`profile` (real fediverse
requests) and `notify` (real Telegram send). Review server left running on
127.0.0.1:8084.
