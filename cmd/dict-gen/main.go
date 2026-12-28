// Command dict-gen regenerates the embedded dictionary files in
// internal/textvec/dict/ from pinned external sources. All downloads are
// SHA256-checksum verified; a changed upstream aborts until the checksum
// is deliberately reviewed and updated here.
//
// Subcommands:
//
//	go run ./cmd/dict-gen stopwords   # stopwords-iso → <lang>/stopwords.txt
//	go run ./cmd/dict-gen synonyms    # OEWN + OpenThesaurus → <lang>/synonyms.txt
//	go run ./cmd/dict-gen all         # both
//
// Stopwords are merged into the existing <lang>/stopwords.txt as a sorted
// union minus dict/protect.txt (real match terms that aggressive external
// lists wrongly class as stopwords). Synonyms are written fresh to
// <lang>/synonyms.txt; hand-curated additions live in the separate
// synonyms-curated.txt files, which this tool never touches. Verb lists
// (dict/<lang>/verbs.txt) stay hand-curated: no comparably clean
// permissive external source exists, especially for German.
//
// The tool never runs automatically; the owner runs it deliberately and
// commits the result as a reviewable git diff (make dict-update).
package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// dictDir is the embedded dictionary directory, relative to the repo root.
const dictDir = "internal/textvec/dict"

// filePermissions is the permission mode for generated files.
const filePermissions = 0o600

// exitUsage is the exit code for command-line usage errors.
const exitUsage = 2

// expectArgs is the expected number of CLI arguments (program + subcommand).
const expectArgs = 2

const usageText = `usage: go run ./cmd/dict-gen <command>

commands:
  stopwords   regenerate <lang>/stopwords.txt from stopwords-iso (protect-list applied)
  synonyms    regenerate <lang>/synonyms.txt from OEWN (EN) and OpenThesaurus (DE)
  all         run both
`

func main() {
	if len(os.Args) != expectArgs {
		fmt.Fprint(os.Stderr, usageText)
		os.Exit(exitUsage)
	}
	subcommand := os.Args[1]
	if subcommand != "stopwords" && subcommand != "synonyms" && subcommand != "all" {
		fmt.Fprint(os.Stderr, usageText)
		os.Exit(exitUsage)
	}

	switch subcommand {
	case "stopwords":
		runStopwords()
	case "synonyms":
		runSynonyms()
	case "all":
		runStopwords()
		runSynonyms()
	}
}

// dictPath returns the path of a file inside the dictionary directory.
func dictPath(elem ...string) string {
	return filepath.Join(append([]string{dictDir}, elem...)...)
}

func must(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "dict-gen: %v\n", err)
		os.Exit(1)
	}
}
