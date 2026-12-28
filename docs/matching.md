# Matching algorithm

This document describes how fedimatch builds interest profiles and scores
candidates. It is the reference for the algorithm; if the code changes, update
this file in the same change (see AGENT.md, definition of done).

Code locations: tokenization, dictionaries and vectors in `internal/textvec`
(word lists in `internal/textvec/dict`), owner vectors in `internal/profile`,
user vectors in `internal/crawler`, scoring and selection in
`internal/matching`, daily send in `internal/notify`.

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
7. **Stopwords dropped** — English and German lists
   (`dict/<lang>/stopwords.txt`).
8. **Noise words dropped** (`noiseWords`) — URL fragments (`http`, `https`,
   `www`, `com`, `org`, `net`, `io`) and contraction fragments (`ve`, `ll`,
   `re`, `don`).
9. **Verbs dropped** (`dict/<lang>/verbs.txt`) — base forms and frequent
   inflections. The matching keeps **nouns and names (Sachwörter)** and drops
   **verbs (Tunwörter)**. This is a list-based approximation, not a real POS
   tagger: ambiguous words that can be noun and verb lean verb, except
   high-value content words with dominant non-verb usage in fediverse text
   (e.g. `open` in `#OpenSource`), which are deliberately kept.
10. **User extra stopwords dropped** — comma-separated `TEXT_EXTRA_STOPWORDS`
    in `.env`, for domain-specific noise the built-in lists miss.

### Dictionary files

The stopword, verb and synonym lists are **dictionary files**, embedded into
the binary from `internal/textvec/dict/`:

```text
internal/textvec/dict/
├── en/stopwords.txt          ├── en/verbs.txt
├── en/synonyms-curated.txt   ├── en/synonyms.txt (generated)
├── en/LICENSE-synonyms.txt   (CC BY 4.0 attribution)
├── de/stopwords.txt          ├── de/verbs.txt
├── de/synonyms-curated.txt   ├── de/synonyms.txt (generated)
├── de/LICENSE-synonyms.txt   (LGPL 3.0 notice)
└── protect.txt               words that external lists must never remove
```

All embedded stopword/verb lists are unioned into one drop list at startup.
The synonym files use a different format: one synset per line as
`word: syn1, syn2, ...`. Every word in a group maps to all other members
(bidirectional lookup), so `privacy: private, security` means `privacy`
matches `private` and `security`, and vice versa.

Synonym data comes in two files per language, both loaded and merged at
startup:

- **`synonyms-curated.txt`** — hand-curated fedimatch-specific groups
  (never overwritten by the generator).
- **`synonyms.txt`** — generated from external sources by
  `cmd/dict-gen`: English from Open English WordNet 2026 (CC BY 4.0,
  ~19k noun+adjective synsets), German from OpenThesaurus (LGPL 3.0,
  ~25k groups). License notices live in `dict/<lang>/LICENSE-synonyms.txt`.

Three ways to extend or update the dictionaries:

- **Inline**: `TEXT_EXTRA_STOPWORDS` (comma-separated words in `.env`).
- **Override directory**: `TEXT_DICT_DIR` points to a directory whose `*.txt`
  files (directly inside it, any names) are **appended** at startup — word
  lists (one word per line) extend the drop list, synonym files
  (`word: syn1, syn2` format) extend the synonym groups. Missing or
  unreadable entries are skipped; config validates the directory itself.
- **Regenerate the embedded lists**: `make dict-update` runs
  `go run ./cmd/dict-gen all`, which regenerates both stopwords and
  synonyms from pinned external sources (SHA256-checksum verified):
  - **Stopwords**: downloads stopwords-iso lists, merges them into the
    existing `stopwords.txt` as a sorted union, and removes everything in
    `dict/protect.txt` (real match terms that aggressive lists would drop,
    e.g. `open`, `self`, `web`).
  - **Synonyms**: downloads OEWN (EN) and OpenThesaurus (DE), filters to
    single-word alphabetic terms, and writes fresh `synonyms.txt` files.
    Hand-curated `synonyms-curated.txt` files are never touched.

  The tool is idempotent and never runs automatically — the owner runs it
  deliberately and commits the result as a reviewable diff. Verb lists
  (`dict/<lang>/verbs.txt`) stay hand-curated: no comparably clean
  permissive external source exists, especially for German.

The library research behind this mechanism (and why no off-the-shelf Go
NLP library is used) is documented in
[docs/library-decision.md](library-decision.md).

### Hashtags: used as-is, extracted via microformats

Hashtags are **not** filtered through the word rules above: stopwords,
verbs, short tokens and pure numbers do not apply to them. A hashtag is an
explicit label chosen by the author, so it is used **as it is** (lowercased,
trimmed, leading `#` removed) — `#go` stays `go` even though `go` is a verb,
`#2024` stays `2024`.

Hashtag extraction from HTML is **microformats-aware**
(`internal/crawler/microformats.go`, based on `golang.org/x/net/html`).
Fediverse software marks up hashtags as anchor links with `rel="tag"` (the
microformats category relation) and/or a `hashtag`/`u-tag`/`u-category`
class; the tag name is read from the link text (e.g. `#<span>Zola</span>`),
with the URL as fallback. All common URL styles are recognized:

- snac: `?t=<name>` (e.g. `https://home.example?t=opensource`),
- Mastodon: `/tags/<name>`,
- WordPress: `/tag/<name>`.

The same parser supports the other microformats in use: **h-card** profile
markup (`ProfileNote` scopes bio extraction to the `p-note`/`e-note` element
so display names and avatars do not leak into bio text) and **e-content**
toot markup (`StatusContent` extracts the content element, nested markup
included). The Mastodon-compatible API returns these HTML fragments inside
account notes, profile fields and status contents, so microformats support
costs **no extra requests**. Microdata (itemscope/itemtype) is not emitted
by the software seen so far and is intentionally not parsed.

## 2. Vector building — the 2x2 model

Interest data is split into **two categories** (words, hashtags) and **two
sections**:

- **profile** — the self-description: bio, profile fields, display name, and
  the hashtags linked inside that HTML.
- **content** — the toots: own statuses **and boosts** (reblogs count as
  content, for the owner and for users), their text and their tags.

This gives four vectors per account, stored as markdown frontmatter:

| Vector | `me.md` field | `users/<acct>.md` field |
|---|---|---|
| words · profile | `keywords` | `keywords` |
| words · content | `content_keywords` | `content_keywords` |
| hashtags · profile | `profile_tags` | `profile_tags` |
| hashtags · content | `hashtags` | `hashtags` |

Each word vector accumulates weight per occurrence and is then normalized so
its maximum weight is 1.0 and capped to the top terms. Tag vectors are built
with `AddTag`: each tag contributes its **whole lowercased form** as one
term (`#OpenSource` → `opensource`, no camel-case splitting, no word
filters), weighted 1.0 per tag and normalized.

### Owner vectors (`profile.buildVectors`, stored in `me.md`)

| Source | Vector | Weight |
|---|---|---|
| Own bio | words · profile | 5.0 |
| Own profile fields | words · profile | 2.0 |
| Own display name | words · profile | 1.0 |
| Own statuses | words · content | 1.0 |
| Boosted statuses (reblogs) | words · content | 1.0 |
| Hashtag links in bio/field HTML | hashtags · profile | counted |
| Tags of own and boosted statuses | hashtags · content | counted by frequency |

Capped at `PROFILE_MAX_INTERESTS` terms (default 50). The bios of followed
accounts are **not** vectorized — they are neither the owner's
self-description nor their content; follows/followers still feed the network
signal (section 4) and stub creation.

### User vectors (`crawler.buildKeywords` / `mergeStatuses`, stored in
`users/<acct>.md`)

| Source | Vector | Weight |
|---|---|---|
| Bio | words · profile | 2.0 |
| Profile fields | words · profile | 1.0 |
| Display name | words · profile | 0.5 |
| Statuses including reblogs | words · content | 1.0 |
| Hashtag links in bio/field HTML | hashtags · profile | counted |
| Tags of statuses including reblogs | hashtags · content | counted |

Word vectors capped at 50 terms (`maxKeywords`). When a recrawl cannot fetch
statuses, the previously stored content vectors are kept.

The top 10 hashtags of each tag list are displayed in the markdown profiles
and on the website profile pages, and the top 5 in the website user list —
each linked to `https://<instance>/tags/<tag>` (`model.TagURL`).

## 3. Similarity

Four cosine similarities are computed and mixed with fixed weights:

```text
similarity = 0.36 · cosine(words · profile)
           + 0.24 · cosine(words · content)
           + 0.24 · cosine(hashtags · profile)
           + 0.16 · cosine(hashtags · content)
```

Derivation: the **categories** mix 0.6/0.4 (words win over hashtags), the
**sections** mix 0.6/0.4 within each category (profile wins over content):

```text
wordsShare = 0.6, tagsShare = 0.4, profileShare = 0.6, contentShare = 0.4
words·profile   = 0.6 · 0.6 = 0.36      hashtags·profile = 0.4 · 0.6 = 0.24
words·content   = 0.6 · 0.4 = 0.24      hashtags·content = 0.4 · 0.4 = 0.16
```

All four are named constants in `internal/matching/matching.go`. Every
candidate's `Result` carries a `model.Breakdown` with the four components
(category, section, cosine, weight) and the total similarity.

### Synonym-aware word matching

The two **word** components use `Builder.Cosine`
(`textvec.CosineWithSynonyms`), which gives **partial credit**
(`synonymWeight = 0.5`) when a term in one vector has a synonym present in
the other vector. Exact matches always count full weight. For example, an
owner interest in `privacy` partially matches a user keyword `private`
because both belong to the same hand-curated synset in
`dict/en/synonyms.txt`. The result is capped at 1.0.

The two **hashtag** components use the package-level `textvec.Cosine`
(exact matching only): hashtags are explicit labels chosen by the author
and are matched as-is, without synonym expansion.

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
- profiles with all four interest vectors empty **and** no bio.

Previously sent matches are excluded at selection time (`NextUnsent`), not
during scoring, so `matches/latest.md` still shows them.

## 6. Selection and daily notification

- `match` writes the top `MATCH_TOP_N` (default 20) candidates to
  `matches/latest.md` with score and reasons. The file has **two levels**:
  - a **summary table**: rank, user, score, total similarity, the words and
    hashtags category subtotals, reasons, profile link;
  - a **detail table per user**: the four components (category, section,
    cosine, weight, contribution) plus the category subtotals and the total
    similarity.
- The website matches page shows the same detail tables per top candidate;
  user pages show the four interest groups with their term weights.
- `notify` picks the best-scored candidate that was never sent before. If its
  score is below `MATCH_MIN_SCORE` (default 0.10), nothing is sent ("a match
  per day **if possible**").
- The Telegram message (HTML) contains: display name, acct, score, reasons,
  and a link to the local profile page only
  (`WEB_BASE_URL` + `/users/<acct>.html`; the web page preview renders the
  match's avatar via the page's OpenGraph tags).
- Sent matches are recorded in `matches/<date>_<acct>.md` with `sent: true`.

**Reasons** (human-readable explanation, max ~7): up to 3 shared interests,
up to 2 shared hashtags (`shared hashtag: #tag`) — both looked up across
**both sections** of owner and user — mutual connection count, `follows you`,
`active recently` (≤ 30 days), or the fallback `overlapping interests`.

## 7. Tuning knobs (`.env`, reference `.env.example`)

| Variable | Effect |
|---|---|
| `MATCH_LANGUAGES` | preferred content languages (penalty, not exclusion) |
| `MATCH_MIN_SCORE` | minimum score for the daily send |
| `MATCH_TOP_N` | candidates written to `matches/latest.md` |
| `PROFILE_MAX_INTERESTS` | cap of owner interest terms and owner hashtags |
| `PROFILE_STATUSES_LIMIT` | own statuses fetched for the owner vectors |
| `PROFILE_CONNECTIONS_LIMIT` | follow/follower lists fetched for the owner |
| `CRAWL_STATUSES_PER_USER` | statuses fetched per crawled user (first page) |
| `TEXT_EXTRA_STOPWORDS` | additional words to drop during tokenization |
| `TEXT_DICT_DIR` | directory whose `*.txt` files extend the drop list and synonym groups at startup |
| `MATCH_HIGHLIGHT_SCORE` | score threshold for top-match highlighting on the website (display only) |
| `CRAWL_INSTANCE_BLACKLIST` | domain suffixes excluded from crawling, matching and maps |

The score weights themselves are code constants (see sections 3 and 4), not
env variables — changing them is a code change and requires updating this
document.

## 8. Known limitations

- **Verb filtering is list-based**, not real POS tagging. Unlisted verbs slip
  through; ambiguous words lean verb. Mitigation: `TEXT_EXTRA_STOPWORDS`,
  `TEXT_DICT_DIR` and `make dict-update` (with `dict/protect.txt` guarding
  real match terms). A real POS tagger could replace the lists later (most
  Go taggers are English-only, which would not cover German content).
- **Synonym matching is list-based and shallow**: only words in the same
  synset get partial credit (0.5×). The generated lists come from Open
  English WordNet (EN, ~19k synsets) and OpenThesaurus (DE, ~25k groups);
  hand-curated additions live in `synonyms-curated.txt`. Polysemous words
  appear in multiple synsets, so synonym credit can be noisy for
  ambiguous terms. Mitigation: `TEXT_DICT_DIR` for deployment-specific
  additions, `synonyms-curated.txt` for high-value fediverse terms.
- **Synonym credit can inflate scores**: when multiple terms in one vector
  are synonyms of a single term in the other vector, each pair contributes
  partial credit. The result is capped at 1.0 per component, but the
  effective similarity may be higher than exact-match cosine alone.
- **URLs are fully ignored**: interests that appear only inside a link do not
  count. Words at sentence boundaries that coincide with an allowed TLD can be
  lost (mitigated by the TLD allowlist).
- **Hex-color hashtags** (e.g. `#f40404`) are kept as-is like every tag —
  they look like ordinary tags but rarely match anyone.
- **Hashtag matching is exact-tag**: since tags are used as-is, `#OpenSource`
  and `#open-source` are different terms and do not match each other (before
  the as-is change, camel-case splitting merged such variants). Synonym
  expansion does not apply to hashtags.
- **snac and similar instances** expose no follow graph: the network signal is
  0 there and the owner follow list is empty, so content + hashtag similarity
  carries matching.
- **Boosts count fully as content** (owner and users): boosted text and tags
  are not distinguished from own toots inside the content vectors.
- **Upgrading from the pre-2x2 data**: an old `me.md` (with the former
  `interests` field) loads with all four vectors empty, and matching refuses
  to score ("run the profile command first"). Run `profile` once after
  upgrading; user `content_keywords` / `profile_tags` populate as profiles
  are recrawled.
