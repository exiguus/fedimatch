#!/usr/bin/env bash
# Refresh the embedded stopword lists from pinned external sources.
#
# For each language the script downloads the upstream list, verifies its
# sha256 checksum (supply-chain pin: a changed upstream aborts the update
# until the checksum is deliberately reviewed and updated here), and merges
# the new words into internal/textvec/dict/<lang>/stopwords.txt as a sorted
# union with the existing words. Words listed in dict/protect.txt are never
# added (they are real interest terms that external lists wrongly class as
# stopwords).
#
# The verb lists (dict/<lang>/verbs.txt) are hand-curated: no comparably
# clean permissive external source exists, especially for German. Edit them
# directly; every change is a reviewable git diff.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
DICT=internal/textvec/dict

EN_URL="https://raw.githubusercontent.com/stopwords-iso/stopwords-en/master/stopwords-en.txt"
EN_SHA256="883fc88a14aa980677c80d485e6c16863fa40ff87743b1f46c6970845ed8f0a5"
DE_URL="https://raw.githubusercontent.com/stopwords-iso/stopwords-de/master/stopwords-de.txt"
DE_SHA256="bf55e3152454bd1d62e65d0fd6fb760a77f416f63dcdbe248617bfd3abd2ca8f"

fetch() { # url expected_sha256 output_file
    local url="$1" want="$2" out="$3" tmp got
    tmp=$(mktemp)
    curl -fsSL --max-time 60 -o "$tmp" "$url"
    got=$(sha256sum "$tmp" | cut -d' ' -f1)
    if [[ "$got" != "$want" ]]; then
        echo "dict-update: checksum mismatch for $url" >&2
        echo "  expected $want" >&2
        echo "  got      $got" >&2
        echo "  review the upstream change, then update the pinned checksum in $0" >&2
        rm -f "$tmp"
        exit 1
    fi
    cp "$tmp" "$out"
    rm -f "$tmp"
}

merge() { # lang fetched_file header_line_1 header_line_2
    local lang="$1" fetched="$2"
    local target="$DICT/$lang/stopwords.txt" tmp
    tmp=$(mktemp)
    {
        grep -v '^#' "$target" || true
        grep -v '^#' "$fetched" | tr 'A-Z' 'a-z'
    } | sed '/^$/d' | sort -u | comm -23 - <(grep -v '^#' "$DICT/protect.txt" | sort -u) > "$tmp.words"
    {
        echo "# ${3}"
        echo "# ${4}"
        echo "# One word per line; lines starting with # are comments."
        cat "$tmp.words"
    } > "$tmp"
    mv "$tmp" "$target"
    rm -f "$tmp.words"
    echo "dict-update: $target now $(grep -cv '^#' "$target") words"
}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

fetch "$EN_URL" "$EN_SHA256" "$work/en.txt"
fetch "$DE_URL" "$DE_SHA256" "$work/de.txt"

merge en "$work/en.txt" \
    "English stopwords. Base: hand-curated fedimatch list." \
    "External additions via scripts/dict-update.sh (stopwords-iso, protect-list applied)."
merge de "$work/de.txt" \
    "German stopwords. Base: hand-curated fedimatch list." \
    "External additions via scripts/dict-update.sh (stopwords-iso, protect-list applied)."
