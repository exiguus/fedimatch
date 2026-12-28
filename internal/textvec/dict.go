// Dictionary loading for the textvec builder. The built-in word lists live
// in dict/ and are embedded into the binary (go:embed), so the static
// CGO_ENABLED=0 image stays self-contained and every list change is a
// reviewable git diff. An optional override directory (TEXT_DICT_DIR) can
// append further words at startup; cmd/dict-gen refreshes the
// embedded stopword lists from pinned external sources.
package textvec

import (
	"embed"
	"os"
	"path/filepath"
	"strings"
)

// dictFS holds the embedded word lists: dict/<lang>/<stopwords|verbs|synonyms>.txt
// and dict/protect.txt.
//
//go:embed dict
var dictFS embed.FS

// loadWords reads one word-per-line file, skipping blank lines and #
// comments, lowercasing every word.
func loadWords(read func(string) ([]byte, error), path string) (map[string]struct{}, error) {
	raw, err := read(path)
	if err != nil {
		return nil, err
	}
	words := make(map[string]struct{})
	for _, line := range strings.Split(string(raw), "\n") {
		word := strings.ToLower(strings.TrimSpace(line))
		if word == "" || strings.HasPrefix(word, "#") {
			continue
		}
		words[word] = struct{}{}
	}
	return words, nil
}

// minSynsetSize is the minimum number of members a synset needs to be
// useful for matching (a single word has no synonyms).
const minSynsetSize = 2

// parseSynsetLine parses one line of a synonym file into the group members.
// The format is "word: syn1, syn2, ...". It returns nil for blank lines,
// comments, lines without a colon, and groups with fewer than
// minSynsetSize members.
func parseSynsetLine(line string) []string {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return nil
	}
	word, group, found := strings.Cut(line, ":")
	if !found {
		return nil
	}
	word = strings.ToLower(strings.TrimSpace(word))
	if word == "" {
		return nil
	}
	members := []string{word}
	for _, syn := range strings.Split(group, ",") {
		syn = strings.ToLower(strings.TrimSpace(syn))
		if syn != "" && syn != word {
			members = append(members, syn)
		}
	}
	if len(members) < minSynsetSize {
		return nil
	}
	return members
}

// addSynset maps every member of a synset to all other members, making
// lookup bidirectional: synonyms["privacy"] contains "private" and
// synonyms["private"] contains "privacy".
func addSynset(synonyms map[string][]string, members []string) {
	for _, member := range members {
		for _, other := range members {
			if other != member {
				synonyms[member] = append(synonyms[member], other)
			}
		}
	}
}

// loadSynonyms reads a synonym-group file where each line has the format
// "word: syn1, syn2, ..." (one synset per line, # comments allowed). The
// result maps every word in a group to all OTHER words of that group, so
// lookup is bidirectional: synonyms["privacy"] contains "private" and
// synonyms["private"] contains "privacy".
func loadSynonyms(read func(string) ([]byte, error), path string) (map[string][]string, error) {
	raw, err := read(path)
	if err != nil {
		return nil, err
	}
	synonyms := make(map[string][]string)
	for _, line := range strings.Split(string(raw), "\n") {
		if members := parseSynsetLine(line); members != nil {
			addSynset(synonyms, members)
		}
	}
	return synonyms, nil
}

// embeddedWords returns the union of all embedded dictionary files.
func embeddedWords() map[string]struct{} {
	files := []string{
		"dict/en/stopwords.txt",
		"dict/en/verbs.txt",
		"dict/de/stopwords.txt",
		"dict/de/verbs.txt",
	}
	words := make(map[string]struct{})
	for _, path := range files {
		loaded, err := loadWords(dictFS.ReadFile, path)
		if err != nil {
			// Embedded files always exist; a read error here is a
			// programming error, not a runtime condition.
			continue
		}
		for word := range loaded {
			words[word] = struct{}{}
		}
	}
	return words
}

// embeddedSynonyms returns the union of all embedded synonym group files.
// Both the hand-curated lists (synonyms-curated.txt) and the generated
// lists (synonyms.txt, from cmd/dict-gen) are loaded and merged.
func embeddedSynonyms() map[string][]string {
	files := []string{
		"dict/en/synonyms-curated.txt",
		"dict/en/synonyms.txt",
		"dict/de/synonyms-curated.txt",
		"dict/de/synonyms.txt",
	}
	synonyms := make(map[string][]string)
	for _, path := range files {
		loaded, err := loadSynonyms(dictFS.ReadFile, path)
		if err != nil {
			continue
		}
		for word, syns := range loaded {
			synonyms[word] = append(synonyms[word], syns...)
		}
	}
	return synonyms
}

// overrideWords reads additional word lists from dir: every *.txt file
// directly inside dir contributes its words (one per line, # comments
// allowed). Missing files and unreadable entries are skipped so a
// partially populated override directory never breaks startup; config
// validates the directory itself and warns when it is unusable.
func overrideWords(dir string) map[string]struct{} {
	words := make(map[string]struct{})
	if dir == "" {
		return words
	}
	entries, rerr := os.ReadDir(dir)
	if rerr != nil {
		return words
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".txt") {
			continue
		}
		loaded, err := loadWords(os.ReadFile, filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		for word := range loaded {
			words[word] = struct{}{}
		}
	}
	return words
}

// overrideSynonyms reads additional synonym group files from dir: every
// *.txt file directly inside dir is parsed with the same "word: syn1, syn2"
// format as the embedded synonym lists. Missing files and unreadable
// entries are skipped.
func overrideSynonyms(dir string) map[string][]string {
	synonyms := make(map[string][]string)
	if dir == "" {
		return synonyms
	}
	entries, rerr := os.ReadDir(dir)
	if rerr != nil {
		return synonyms
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".txt") {
			continue
		}
		loaded, err := loadSynonyms(os.ReadFile, filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		for word, syns := range loaded {
			synonyms[word] = append(synonyms[word], syns...)
		}
	}
	return synonyms
}
