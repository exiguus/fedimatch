# NOTICE — data sources and attributions

fedimatch code is MIT-licensed (see LICENSE). This file attributes the
external data sources and libraries used by the project.

## Libraries

- **[deepteams/webp](https://github.com/deepteams/webp)** (MIT): pure Go
  lossy/lossless WebP encoder used in `internal/sitegen/avatar.go` to
  convert avatar images to WebP format. Zero CGo dependencies.
- **[golang.org/x/image](https://pkg.go.dev/golang.org/x/image)** (BSD-3-Clause):
  image scaling (`draw.CatmullRom`) used in `internal/sitegen/avatar.go`
  for avatar downscaling.
- **[golang.org/x/net](https://pkg.go.dev/golang.org/x/net)** (BSD-3-Clause):
  HTML parsing (`html`) used in `internal/crawler/microformats.go` for
  microformats-aware hashtag and content extraction.
- **[yuin/goldmark](https://github.com/yuin/goldmark)** (MIT): safe-mode
  Markdown rendering used in `internal/sitegen` for bio and description
  fields.
- **[gopkg.in/yaml.v3](https://github.com/go-yaml/yaml)** (MIT/Apache-2.0):
  YAML frontmatter parsing used in `internal/storage`.
- **[mermaid](https://github.com/mermaid-js/mermaid)** (MIT, copyright
  Knut Sveidqvist): diagram rendering for the fediverse map charts. The
  single-file UMD build (`mermaid.min.js`, v11.17.2) is vendored in
  `internal/sitegen/vendor/` (license text: `LICENSE-mermaid.txt`, also
  copied into `site/vendor/`), embedded via `go:embed` (`vendor.go`) and
  served same-origin instead of from a CDN. Updated deliberately via
  `make vendor-mermaid` (pinned version + SHA256 in the Makefile).

## Word lists (internal/textvec/dict/)

- **Base word lists** (stopwords and verbs, English and German): hand-curated
  for fedimatch. The verb lists implement the "keep nouns/names, drop verbs"
  design decision and are maintained directly in git.
- **Stopword refresh feed**: [stopwords-iso](https://github.com/stopwords-iso)
  (`stopwords-en`, `stopwords-de`), whose collections state "you are free to
  use this collection any way you like". Fetched by `cmd/dict-gen`
  at pinned URLs with sha256 checksums; merged words exclude
  `dict/protect.txt` (real interest terms that upstream lists wrongly class
  as stopwords). The feed is opt-in: run `make dict-update` and review the
  diff.
- **protect.txt**: derived from interest terms found in crawled profiles
  plus manual curation; project-internal data.
- **Synonym groups** (`<lang>/synonyms-curated.txt`): hand-curated for
  fedimatch (this project, MIT).
- **Generated synonym groups** (`<lang>/synonyms.txt`): English from
  [Open English WordNet 2026](https://github.com/globalwordnet/english-wordnet)
  (CC BY 4.0, attribution in `en/LICENSE-synonyms.txt`); German from
  [OpenThesaurus](https://www.openthesaurus.de/) (LGPL 3.0, notice in
  `de/LICENSE-synonyms.txt`). Both fetched by `cmd/dict-gen` at pinned URLs
  with sha256 checksums via `make dict-update`.

## Possible future sources (not currently embedded)

- **Princeton WordNet** (https://wordnet.princeton.edu): free for research
  and commercial use with required attribution; a possible source for
  English verb lemmas and inflections. Not embedded at this time.
- German verb sources (Wiktionary extracts, Universal Dependencies
  treebanks) are share-alike or non-commercial and are therefore not used.
