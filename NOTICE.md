# NOTICE — data sources and attributions

fedimatch code is MIT-licensed (see LICENSE). This file attributes the
external data sources used by the project.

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
