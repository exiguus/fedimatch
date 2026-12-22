// Dictionary loading for the textvec builder. The built-in word lists live
// in dict/ and are embedded into the binary (go:embed), so the static
// CGO_ENABLED=0 image stays self-contained and every list change is a
// reviewable git diff. An optional override directory (TEXT_DICT_DIR) can
// append further words at startup; scripts/dict-update.sh refreshes the
// embedded stopword lists from pinned external sources.
package textvec

import (
	"embed"
	"os"
	"path/filepath"
	"strings"
)

// dictFS holds the embedded word lists: dict/<lang>/<stopwords|verbs>.txt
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
