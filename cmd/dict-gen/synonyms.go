package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// Pinned synonym sources and expected SHA256 checksums.
const (
	// oewnURL is the Open English WordNet 2026 JSON release (CC BY 4.0).
	oewnURL    = "https://github.com/globalwordnet/english-wordnet/releases/download/2026-edition/english-wordnet-2026-json.zip"
	oewnSHA256 = "126d271824ccfb57a991bbdfdf4d73b2662bda54b461a010b1aed83eb2a04597"

	// otURL is the prepared OpenThesaurus CSV (LGPL 3.0 dual-license option).
	otURL    = "https://raw.githubusercontent.com/oanstein/openthesaurus.csv/master/openthesaurus_lower.csv"
	otSHA256 = "3b0f617628c92108584328e36273bc169c37920529630fcbd4b07fa40d7346e3"

	// minGroupSize is the minimum number of members a synset needs.
	minGroupSize = 2
	// maxGroupSize caps huge synsets to keep lines readable.
	maxGroupSize = 10
	// minTermLen matches the tokenizer's minimum token length.
	minTermLen = 2
	// maxTermLen is the maximum rune length of a single term.
	maxTermLen = 25
	// oewnCapacityHint is the expected number of OEWN noun+adj synsets.
	oewnCapacityHint = 50000
	// otCapacityHint is the expected number of OpenThesaurus groups.
	otCapacityHint = 35000
)

// oewnSynset is one synset entry in the OEWN JSON files.
type oewnSynset struct {
	Members      []string `json:"members"`
	PartOfSpeech string   `json:"partOfSpeech"`
}

// runSynonyms regenerates <lang>/synonyms.txt for both languages. English
// uses OEWN noun+adjective synsets (verbs are dropped by the matching
// anyway); German uses the OpenThesaurus CSV. Hand-curated additions live
// in the separate synonyms-curated.txt files, which this tool never
// touches; the loader merges both at startup.
func runSynonyms() {
	// --- English: Open English WordNet ---
	enGroups := parseOEWN(download(oewnURL, oewnSHA256))
	fmt.Fprintf(os.Stderr, "OEWN: %d raw synsets (noun+adj)\n", len(enGroups))

	// --- German: OpenThesaurus ---
	deGroups := parseOpenThesaurus(download(otURL, otSHA256))
	fmt.Fprintf(os.Stderr, "OpenThesaurus: %d raw groups\n", len(deGroups))

	enGroups = dedupGroups(enGroups)
	deGroups = dedupGroups(deGroups)

	writeGroups(dictPath("en", "synonyms.txt"), enGroups,
		"English synonym groups. Generated from Open English WordNet 2026.",
		"Source: Open English WordNet 2026 (CC BY 4.0), nouns + adjectives only.",
		"License: CC BY 4.0 — https://creativecommons.org/licenses/by/4.0/",
		"Hand-curated additions live in synonyms-curated.txt (never overwritten).",
		"Regenerate with: go run ./cmd/dict-gen synonyms")
	writeGroups(dictPath("de", "synonyms.txt"), deGroups,
		"German synonym groups. Generated from OpenThesaurus.",
		"Source: OpenThesaurus (https://www.openthesaurus.de).",
		"License: GNU LGPL 3.0 — see dict/de/LICENSE-synonyms.txt.",
		"Hand-curated additions live in synonyms-curated.txt (never overwritten).",
		"Regenerate with: go run ./cmd/dict-gen synonyms")

	fmt.Fprintf(os.Stderr, "EN: wrote %d groups\n", len(enGroups))
	fmt.Fprintf(os.Stderr, "DE: wrote %d groups\n", len(deGroups))
}

// parseOEWN reads the OEWN JSON zip and returns synonym groups from noun
// and adjective synset files (verbs are dropped by the matching anyway).
func parseOEWN(zipData []byte) [][]string {
	reader, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	must(err)

	groups := make([][]string, 0, oewnCapacityHint)
	for _, file := range reader.File {
		name := filepath.Base(file.Name)
		// Only noun.* and adj.* synset files; skip verb.*, adv.*, entries-*.
		if !strings.HasPrefix(name, "noun.") && !strings.HasPrefix(name, "adj.") {
			continue
		}
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		groups = append(groups, parseOEWNFile(file)...)
	}
	return groups
}

// parseOEWNFile reads one OEWN JSON synset file from the zip archive.
func parseOEWNFile(file *zip.File) [][]string {
	rc, ferr := file.Open()
	must(ferr)
	data, rerr := io.ReadAll(rc)
	must(rerr)
	must(rc.Close())

	var synsets map[string]oewnSynset
	must(json.Unmarshal(data, &synsets))
	groups := make([][]string, 0, len(synsets))
	for _, synset := range synsets {
		members := filterTerms(synset.Members)
		if len(members) >= minGroupSize {
			groups = append(groups, members)
		}
	}
	return groups
}

// parseOpenThesaurus reads the CSV content where each line is a
// comma-separated synonym group.
func parseOpenThesaurus(csvData []byte) [][]string {
	groups := make([][]string, 0, otCapacityHint)
	for _, line := range strings.Split(string(csvData), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		members := filterTerms(strings.Split(line, ","))
		if len(members) >= minGroupSize {
			groups = append(groups, members)
		}
	}
	return groups
}

// filterTerms cleans and filters raw terms: lowercase, trim, single-word
// only, alphabetic (incl. German umlauts), length bounds, deduplicated,
// capped at maxGroupSize.
func filterTerms(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, term := range raw {
		term = strings.ToLower(strings.TrimSpace(term))
		runeLen := len([]rune(term))
		if runeLen < minTermLen || runeLen > maxTermLen {
			continue
		}
		if !isSingleWord(term) {
			continue
		}
		if _, dup := seen[term]; dup {
			continue
		}
		seen[term] = struct{}{}
		out = append(out, term)
		if len(out) >= maxGroupSize {
			break
		}
	}
	return out
}

// isSingleWord reports whether term is a single alphabetic word (allowing
// German umlauts and the eszett).
func isSingleWord(term string) bool {
	for _, r := range term {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return len(term) > 0
}

// dedupGroups removes duplicate groups (same member set, regardless of
// order) and sorts each group internally.
func dedupGroups(groups [][]string) [][]string {
	seen := make(map[string]struct{}, len(groups))
	out := make([][]string, 0, len(groups))
	for _, group := range groups {
		sorted := make([]string, len(group))
		copy(sorted, group)
		sort.Strings(sorted)
		key := strings.Join(sorted, "\x00")
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, sorted)
	}
	sort.Slice(out, func(a, b int) bool { return out[a][0] < out[b][0] })
	return out
}

// writeGroups writes the synonym groups to path in the
// "word: syn1, syn2, ..." format, sorted alphabetically by first member.
func writeGroups(path string, groups [][]string, headerLines ...string) {
	var buf strings.Builder
	for _, line := range headerLines {
		buf.WriteString("# " + line + "\n")
	}
	buf.WriteString("# Format: word: synonym1, synonym2, ... (one synset per line).\n")
	buf.WriteString("# All words in a group are interchangeable for matching (bidirectional).\n")
	buf.WriteString("# Lines starting with # are comments. Extensible via TEXT_DICT_DIR.\n")
	for _, group := range groups {
		buf.WriteString(group[0])
		buf.WriteString(": ")
		buf.WriteString(strings.Join(group[1:], ", "))
		buf.WriteString("\n")
	}
	writeFile(path, []byte(buf.String()))
}
