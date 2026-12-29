package sitegen_test

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/sitegen"
	"github.com/exiguus/fedimatch/internal/storage"
)

// goldenRoot is the directory holding the expected generated site.
const goldenRoot = "testdata/golden"

// updateGoldenEnv regenerates the golden files when set to "1".
const updateGoldenEnv = "GOLDEN_UPDATE"

// TestGoldenSite regenerates the whole site from a fixed fixture set and
// compares every generated file byte-for-byte against the golden files in
// testdata/golden. Run with GOLDEN_UPDATE=1 to regenerate the goldens after
// an intentional template, CSS or fixture change. The fixed clock, base URL
// and scores make the output deterministic; a version bump in
// internal/version also changes the generator meta tag and requires a
// regeneration.
func TestGoldenSite(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	enrichAlice(t, store)
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	if gerr := generator.Generate(goldenScores(), goldenBreakdowns()); gerr != nil {
		t.Fatalf("generate: %v", gerr)
	}
	if os.Getenv(updateGoldenEnv) == "1" {
		writeGoldens(t, store)
	} else {
		compareGoldens(t, store)
	}
	verifyVendoredAssets(t, store)
}

// goldenScores returns the fixed match scores of the golden test.
func goldenScores() map[string]float64 {
	return map[string]float64{
		"alice@example.com": testScore,
		"bob@example.org":   testOtherScore,
	}
}

// goldenBreakdowns returns a fixed similarity breakdown for alice so the
// golden covers the match detail tables.
func goldenBreakdowns() map[string]model.Breakdown {
	return map[string]model.Breakdown{
		"alice@example.com": {
			Components: []model.Component{
				{Category: model.CategoryWords, Section: model.SectionProfile, Cosine: 0.5, Weight: 0.36},
				{Category: model.CategoryWords, Section: model.SectionContent, Cosine: 0.25, Weight: 0.24},
				{Category: model.CategoryHashtags, Section: model.SectionProfile, Cosine: 1.0, Weight: 0.24},
				{Category: model.CategoryHashtags, Section: model.SectionContent, Cosine: 0.0, Weight: 0.16},
			},
			Similarity: 0.5*0.36 + 0.25*0.24 + 1.0*0.24,
		},
	}
}

// enrichAlice adds content keywords and profile tags to alice so the golden
// user page covers all four interest sections.
func enrichAlice(t *testing.T, store *storage.Store) {
	t.Helper()
	alice, _, err := store.LoadUser("alice@example.com")
	if err != nil || alice == nil {
		t.Fatalf("load alice: %v", err)
	}
	alice.ContentKeywords = []model.Keyword{{Term: "go", Weight: 0.5}}
	alice.ProfileTags = []string{"go"}
	if serr := store.SaveUser(alice, "# alice\n"); serr != nil {
		t.Fatalf("save alice: %v", serr)
	}
}

// walkSite calls visit for every file below root with its relative path and
// content.
func walkSite(t *testing.T, root string, visit func(rel string, data []byte)) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if entry.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return rerr
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		visit(rel, data)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
}

// writeGoldens regenerates all golden files from the generated site and
// removes stale golden files that no longer have a generated counterpart.
func writeGoldens(t *testing.T, store *storage.Store) {
	t.Helper()
	generated := make(map[string]bool)
	walkSite(t, store.SiteDir(), func(rel string, data []byte) {
		generated[rel] = true
		if vendoredAsset(rel) {
			return
		}
		path := filepath.Join(goldenRoot, rel)
		if merr := os.MkdirAll(filepath.Dir(path), testDirPerm); merr != nil {
			t.Errorf("mkdir for %s: %v", rel, merr)
			return
		}
		if werr := os.WriteFile(path, data, testFilePerm); werr != nil {
			t.Errorf("write golden %s: %v", rel, werr)
		}
	})
	// Remove stale golden files that no longer have a generated counterpart.
	walkSite(t, goldenRoot, func(rel string, _ []byte) {
		if !generated[rel] {
			if rerr := os.Remove(filepath.Join(goldenRoot, rel)); rerr != nil {
				t.Errorf("remove stale golden %s: %v", rel, rerr)
			}
		}
	})
}

// compareGoldens compares every generated file against its golden counterpart
// and reports stale goldens without a generated counterpart.
func compareGoldens(t *testing.T, store *storage.Store) {
	t.Helper()
	walkSite(t, store.SiteDir(), func(rel string, data []byte) {
		if vendoredAsset(rel) {
			return
		}
		expected, rerr := os.ReadFile(filepath.Join(goldenRoot, rel))
		if rerr != nil {
			t.Errorf("missing golden %s (regenerate with %s=1)", rel, updateGoldenEnv)
			return
		}
		if !bytes.Equal(data, expected) {
			t.Errorf("golden mismatch for %s (regenerate with %s=1)", rel, updateGoldenEnv)
		}
	})
	walkSite(t, goldenRoot, func(rel string, _ []byte) {
		if _, serr := os.Stat(filepath.Join(store.SiteDir(), rel)); serr != nil {
			t.Errorf("stale golden %s without generated counterpart", rel)
		}
	})
}

// vendoredAsset reports whether rel is a vendored third-party asset. Those
// are verified byte-identical against their source (see verifyVendoredAssets)
// instead of a golden copy: the mermaid bundle is 3.5MB, and duplicating it
// in testdata/golden would double its weight in the repository.
func vendoredAsset(rel string) bool {
	return strings.HasPrefix(rel, "vendor/")
}

// verifyVendoredAssets checks that every vendored asset in the generated
// site matches its source file in the package byte-for-byte.
func verifyVendoredAssets(t *testing.T, store *storage.Store) {
	t.Helper()
	seen := 0
	walkSite(t, store.SiteDir(), func(rel string, data []byte) {
		if !vendoredAsset(rel) {
			return
		}
		seen++
		source, rerr := os.ReadFile(rel)
		if rerr != nil {
			t.Errorf("read vendored source %s: %v", rel, rerr)
			return
		}
		if !bytes.Equal(data, source) {
			t.Errorf("vendored asset %s differs from its source", rel)
		}
	})
	if seen == 0 {
		t.Error("no vendored assets found in the generated site")
	}
}
