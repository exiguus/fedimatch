package main

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

// Pinned stopwords-iso sources and expected SHA256 checksums.
const (
	//nolint:gosec // G101: public URL, not a credential.
	stopwordsENURL = "https://raw.githubusercontent.com/stopwords-iso/stopwords-en/master/stopwords-en.txt"
	//nolint:gosec // G101: public SHA256 checksum, not a credential.
	stopwordsENSHA256 = "883fc88a14aa980677c80d485e6c16863fa40ff87743b1f46c6970845ed8f0a5"
	//nolint:gosec // G101: public URL, not a credential.
	stopwordsDEURL    = "https://raw.githubusercontent.com/stopwords-iso/stopwords-de/master/stopwords-de.txt"
	stopwordsDESHA256 = "bf55e3152454bd1d62e65d0fd6fb760a77f416f63dcdbe248617bfd3abd2ca8f"
)

// stopwordsSource bundles one language's pinned source and output header.
type stopwordsSource struct {
	lang       string
	url        string
	sha256     string
	headerLine string
}

// runStopwords regenerates <lang>/stopwords.txt for both languages: the
// existing words are unioned with the fetched external list, the protect
// list is subtracted, and the result is written back sorted.
func runStopwords() {
	protect := loadWordSet(dictPath("protect.txt"))
	sources := []stopwordsSource{
		{
			lang:       "en",
			url:        stopwordsENURL,
			sha256:     stopwordsENSHA256,
			headerLine: "English stopwords. Base: hand-curated fedimatch list.",
		},
		{
			lang:       "de",
			url:        stopwordsDEURL,
			sha256:     stopwordsDESHA256,
			headerLine: "German stopwords. Base: hand-curated fedimatch list.",
		},
	}
	for _, src := range sources {
		fetched := loadWordSetFromBytes(download(src.url, src.sha256))
		target := dictPath(src.lang, "stopwords.txt")
		existing := loadWordSet(target)
		merged := make(map[string]struct{}, len(existing)+len(fetched))
		for word := range existing {
			merged[word] = struct{}{}
		}
		for word := range fetched {
			merged[word] = struct{}{}
		}
		// The protect list wins over the whole merged result (comm -23
		// semantics): a protected word is never a stopword, even if an
		// external list or a previous merge added it.
		words := make([]string, 0, len(merged))
		for word := range merged {
			if _, blocked := protect[word]; blocked {
				continue
			}
			words = append(words, word)
		}
		sort.Strings(words)

		var buf strings.Builder
		buf.WriteString("# " + src.headerLine + "\n")
		buf.WriteString("# External additions via cmd/dict-gen (stopwords-iso, protect-list applied).\n")
		buf.WriteString("# One word per line; lines starting with # are comments.\n")
		for _, word := range words {
			buf.WriteString(word + "\n")
		}
		writeFile(target, []byte(buf.String()))
		fmt.Fprintf(os.Stderr, "dict-gen: %s now %d words\n", target, len(words))
	}
}

// loadWordSet reads a one-word-per-line file, skipping blank lines and #
// comments, lowercasing every word. A missing file yields an empty set.
func loadWordSet(path string) map[string]struct{} {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]struct{}{}
	}
	return loadWordSetFromBytes(data)
}

// loadWordSetFromBytes parses one-word-per-line content into a set.
func loadWordSetFromBytes(data []byte) map[string]struct{} {
	words := make(map[string]struct{})
	for _, line := range strings.Split(string(data), "\n") {
		word := strings.ToLower(strings.TrimSpace(line))
		if word == "" || strings.HasPrefix(word, "#") {
			continue
		}
		words[word] = struct{}{}
	}
	return words
}
