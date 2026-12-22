# Matching algorithm

This document describes how fedimatch builds interest profiles and scores
candidates. It is the reference for the algorithm; if the code changes, update
this file in the same change (see AGENT.md, definition of done).

Code locations: tokenization and vectors in `internal/textvec`, owner vector
in `internal/profile`, user vectors in `internal/crawler`, scoring and
selection in `internal/matching`, daily send in `internal/notify`.

Pipeline: `profile` (weekly) builds `me.md` → `crawl` (daily) builds user
profiles → `match` scores all users into `matches/latest.md` → `notify`
(12:00) sends the best unsent candidate via Telegram → `sitegen` rebuilds the
website.

## 1. Tokenization (`textvec.Builder.Tokens`)

Text is converted to interest terms by the following rules, in order:

1. **HTML stripped** by the callers (`textvec.StripHTML`) before tokenizing.
2. **Lowercased.**
3. **URLs and handles removed entirely** — `https?://…`, `www.…`, bare domains
   with a common top-level domain (allowlist `urlTLDs`; sentence-like TLDs
   such as `now`, `top`, `one`, `work`, `run` are deliberately excluded so
   ordinary words at sentence boundaries survive), mention handles
   (`@user@instance`) and email addresses. No URL part ever becomes a term.
4. **Split on non-alphanumeric characters** — special characters are
   separators, never part of a term.
5. **Short tokens dropped** — fewer than 2 characters.
6. **Pure numbers dropped.**
7. **Stopwords dropped** — built-in English and German lists (`stopwordsEN`,
   `stopwordsDE`).
8. **Noise words dropped** (`noiseWords`) — URL fragments (`http`, `https`,
   `www`, `com`, `org`, `net`, `io`) and contraction fragments (`ve`, `ll`,
   `re`, `don`).
9. **Verbs dropped** (`verbWordsEN`, `verbWordsDE`) — base forms and frequent
   inflections. The matching keeps **nouns and names (Sachwörter)** and drops
   **verbs (Tunwörter)**. This is a list-based approximation, not a real POS
   tagger: ambiguous words that can be noun and verb lean verb, except
   high-value content words with dominant non-verb usage in fediverse text
   (e.g. `open` in `#OpenSource`), which are deliberately kept.
10. **User extra stopwords dropped** — comma-separated `TEXT_EXTRA_STOPWORDS`
    in `.env`, for domain-specific noise the built-in lists miss.

Hashtags are filtered through the same rules (owner: `filterTags` in
`internal/profile`; users: `mergeStatuses` in `internal/crawler`): a tag that
tokenizes to nothing (too short, pure number, stopword, noise word, verb) is
dropped.

## 2. Vector building

Each term accumulates weight per occurrence; the vector is then normalized so
its maximum weight is 1.0 and capped to the top terms.

### Owner vector (`profile.buildInterests`, stored in `me.md`)

| Source | Weight |
|---|---|
| Own bio | 5.0 |
| Boosted content (reblogs — active endorsement) | 3.0 |
| Own profile fields | 2.0 |
| Bios of followed accounts | 2.0 / √max(1, number of follows) |
| Own display name | 1.0 |
| Own statuses | 1.0 |

The follow-bio weight is normalized by the square root of the follow count so
a large follow list cannot drown out the own signals. Capped at
`PROFILE_MAX_INTERESTS` terms (default 50).

### User vector (`crawler.buildKeywords`, stored in `users/<acct>.md`)

| Source | Weight |
|---|---|
| Bio | 2.0 |
| Profile fields | 1.0 |
| Display name | 0.5 |

Capped at 50 terms (`maxKeywords`). Note: user toot **content** is currently
not vectorized — statuses are fetched for hashtags, languages, activity and
connection discovery only. Including it would cost zero extra requests and is
a possible future improvement.

### Hashtag vectors (separate from content)

Hashtags are **not** part of the content vectors. They are collected
separately and matched as their own component (see below):

- Owner: tags of **own statuses only** (boosted accounts' tags are not the
  owner's), counted by frequency, sorted by count descending, filtered,
  capped at `PROFILE_MAX_INTERESTS`.
- Users: tags of the fetched statuses, merged with existing tags.
- The top 10 are displayed in the markdown profiles and on the website
  profile pages, and the top 5 in the website user list (next to the
  keywords column) — each linked to `https://<instance>/tags/<tag>`
  (`model.TagURL`).
- For matching, each tag is split at CamelCase and separator boundaries
  (`AddTag`: `#OpenSource` → `open`, `source`), weighted 1.0 per tag and
  normalized.

## 3. Similarity

Two cosine similarities are computed and mixed **50/50**:

```text
content   = cosine(owner interest vector, user keyword vector)
hashtags  = cosine(owner hashtag vector,  user hashtag vector)
similarity = 0.5 · content + 0.5 · hashtags      (contentShare / hashtagShare)
```

## 4. Score (`matching.scoreUser`)

```text
score = 0.55 · similarity        (weightContent)
      + 0.25 · network           (weightNetwork)
      + 0.20 · quality           (weightQuality)
      + 0.10                     (followerBonus, if the user follows the owner)
      × 0.3                      (languagePenalty, if languages do not overlap)
      capped at 1.0
```

- **network** — Jaccard similarity between the owner's follow∪follower set
  and the user's follow∪follower set. Empty on instances without a follow API
  (e.g. snac), where content and hashtags carry the match.
- **quality** — average of four sub-scores (0..1):
  - *activity*: last status ≤ 90 days → 1.0, ≤ 180 days → 0.5, older → 0,
    unknown → 0.3.
  - *established*: account age ≥ 30 days → 1.0, otherwise/unknown → 0.5.
  - *completeness*: bio or hashtags present → 1.0, else 0.
  - *followers*: ≥ 5 followers → 1.0, else 0.5.
- **language penalty** — applied when the user's status languages do not
  overlap `MATCH_LANGUAGES` (default `en,de`). Users without language
  information pass unpunished.

All weights are named constants in `internal/matching/matching.go`.

## 5. Eligibility (excluded before scoring)

- stub profiles (discovered but not crawled) and bots,
- the owner themselves,
- accounts the owner already follows,
- accounts on blacklisted instances (`CRAWL_INSTANCE_BLACKLIST`),
- profiles with no keywords **and** no bio **and** no hashtags.

Previously sent matches are excluded at selection time (`NextUnsent`), not
during scoring, so `matches/latest.md` still shows them.

## 6. Selection and daily notification

- `match` writes the top `MATCH_TOP_N` (default 20) candidates to
  `matches/latest.md` with score and reasons.
- `notify` picks the best-scored candidate that was never sent before. If its
  score is below `MATCH_MIN_SCORE` (default 0.10), nothing is sent ("a match
  per day **if possible**").
- The Telegram message (HTML) contains: display name, acct, score, reasons,
  and a link to the local profile page only
  (`WEB_BASE_URL` + `/users/<acct>.html`; the web page preview renders the
  match's avatar via the page's OpenGraph tags).
- Sent matches are recorded in `matches/<date>_<acct>.md` with `sent: true`.

**Reasons** (human-readable explanation, max ~7): up to 3 shared interests,
up to 2 shared hashtags (`shared hashtag: #tag`), mutual connection count,
`follows you`, `active recently` (≤ 30 days), or the fallback
`overlapping interests`.

## 7. Tuning knobs (`.env`, reference `.env.example`)

| Variable | Effect |
|---|---|
| `MATCH_LANGUAGES` | preferred content languages (penalty, not exclusion) |
| `MATCH_MIN_SCORE` | minimum score for the daily send |
| `MATCH_TOP_N` | candidates written to `matches/latest.md` |
| `PROFILE_MAX_INTERESTS` | cap of owner interest terms and owner hashtags |
| `PROFILE_STATUSES_LIMIT` | own statuses fetched for the owner vector |
| `PROFILE_CONNECTIONS_LIMIT` | follow/follower lists fetched for the owner |
| `CRAWL_STATUSES_PER_USER` | statuses fetched per crawled user (first page) |
| `TEXT_EXTRA_STOPWORDS` | additional words to drop during tokenization |
| `MATCH_HIGHLIGHT_SCORE` | score threshold for top-match highlighting on the website (display only) |
| `CRAWL_INSTANCE_BLACKLIST` | domain suffixes excluded from crawling, matching and maps |

The score weights themselves are code constants (see section 4), not env
variables — changing them is a code change and requires updating this document.

## 8. Known limitations

- **Verb filtering is list-based**, not real POS tagging. Unlisted verbs slip
  through; ambiguous words lean verb. Mitigation: `TEXT_EXTRA_STOPWORDS`.
  A real POS tagger could replace the lists later (most Go taggers are
  English-only, which would not cover German content).
- **URLs are fully ignored**: interests that appear only inside a link do not
  count. Words at sentence boundaries that coincide with an allowed TLD can be
  lost (mitigated by the TLD allowlist).
- **Hex-color hashtags** (e.g. `#f40404`) pass the filters — they are
  alphanumeric and thus look like ordinary tags, but rarely match anyone.
- **snac and similar instances** expose no follow graph: the network signal is
  0 there and the owner follow list is empty, so content + hashtag similarity
  carries matching.
- **User toot content is not vectorized** yet (see section 2).
