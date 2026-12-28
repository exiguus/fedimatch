package textvec_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/textvec"
)

const (
	testWeightHigh = 2.0
	testWeightLow  = 1.0
	testTopN       = 2
)

func TestTokensRemoveStopwords(t *testing.T) {
	t.Parallel()
	builder := textvec.NewBuilder()
	tokens := builder.Tokens("The Go programming language and the Rust language")
	for _, unwanted := range []string{"the", "and"} {
		for _, token := range tokens {
			if token == unwanted {
				t.Errorf("stopword %q was not removed from %v", unwanted, tokens)
			}
		}
	}
	if len(tokens) == 0 {
		t.Fatalf("expected tokens, got none")
	}
}

func TestAddTagKeepsTagAsIs(t *testing.T) {
	t.Parallel()
	builder := textvec.NewBuilder()
	vec := textvec.Vector{}
	builder.AddTag(vec, "OpenSource", testWeightHigh)
	if vec["opensource"] != testWeightHigh {
		t.Errorf("expected unsplit term opensource, got %v", vec)
	}
	if _, ok := vec["open"]; ok {
		t.Errorf("did not expect camel-split parts, got %v", vec)
	}
}

func TestAddTagIgnoresWordFilters(t *testing.T) {
	t.Parallel()
	builder := textvec.NewBuilder()
	vec := textvec.Vector{}
	// "go" is a verb and "self" a stopword in the word lists; as hashtags
	// they must be kept as-is. Pure numbers and short tags count too.
	for _, tag := range []string{"go", "self", "2024", "a", "#FOSS"} {
		builder.AddTag(vec, tag, testWeightHigh)
	}
	for _, term := range []string{"go", "self", "2024", "a", "foss"} {
		if vec[term] != testWeightHigh {
			t.Errorf("expected tag term %q kept as-is, got %v", term, vec)
		}
	}
	builder.AddTag(vec, "  ", testWeightHigh)
	if len(vec) != 5 {
		t.Errorf("expected empty tag to be ignored, got %v", vec)
	}
}

func TestNormalizeAndCosine(t *testing.T) {
	t.Parallel()
	builder := textvec.NewBuilder()
	vecA := textvec.Vector{}
	builder.AddText(vecA, "rust rust linux", testWeightHigh)
	textvec.Normalize(vecA)
	if vecA["rust"] != 1.0 {
		t.Errorf("expected max weight 1 after normalize, got %v", vecA["rust"])
	}

	identical := textvec.Cosine(vecA, vecA)
	if identical < 0.99 {
		t.Errorf("expected cosine ~1 for identical vectors, got %v", identical)
	}

	disjoint := textvec.Vector{"kubernetes": testWeightLow}
	if got := textvec.Cosine(vecA, disjoint); got != 0 {
		t.Errorf("expected cosine 0 for disjoint vectors, got %v", got)
	}

	overlap := textvec.Vector{"rust": testWeightLow, "kubernetes": testWeightLow}
	if got := textvec.Cosine(vecA, overlap); got <= 0 || got >= 1 {
		t.Errorf("expected partial cosine in (0,1), got %v", got)
	}

	if got := textvec.Cosine(textvec.Vector{}, vecA); got != 0 {
		t.Errorf("expected cosine 0 for empty vector, got %v", got)
	}
}

func TestTop(t *testing.T) {
	t.Parallel()
	vec := textvec.Vector{"go": 0.9, "rust": 0.5, "linux": 0.7}
	top := textvec.Top(vec, testTopN)
	if len(top) != testTopN {
		t.Fatalf("expected %d keywords, got %d", testTopN, len(top))
	}
	if top[0].Term != "go" || top[1].Term != "linux" {
		t.Errorf("unexpected order: %v", top)
	}

	all := textvec.Top(vec, 99)
	if len(all) != 3 {
		t.Errorf("expected all 3 keywords, got %d", len(all))
	}
}

func TestVectorOfRoundTrip(t *testing.T) {
	t.Parallel()
	keywords := []model.Keyword{
		{Term: "go", Weight: 0.8},
		{Term: "rust", Weight: 0.4},
	}
	vec := textvec.VectorOf(keywords)
	if vec["go"] != 0.8 || vec["rust"] != 0.4 {
		t.Errorf("unexpected vector: %v", vec)
	}
}

func TestStripHTML(t *testing.T) {
	t.Parallel()
	input := `<p>Hi &amp; welcome<br/>to <a href="https://example.com">my page</a></p>`
	want := "Hi & welcome to my page"
	if got := textvec.StripHTML(input); got != want {
		t.Errorf("StripHTML: expected %q, got %q", want, got)
	}
}

func TestTokensRemoveURLAndNumericNoise(t *testing.T) {
	t.Parallel()
	builder := textvec.NewBuilder()
	tokens := builder.Tokens("Check https://social.example/@someone and www.example.com linux")
	for _, noise := range []string{"https", "http", "www", "social", "example", "someone", "com"} {
		if slices.Contains(tokens, noise) {
			t.Errorf("expected URL token %q removed, got %v", noise, tokens)
		}
	}
	if !slices.Contains(tokens, "check") || !slices.Contains(tokens, "linux") {
		t.Errorf("expected real words kept, got %v", tokens)
	}

	numeric := builder.Tokens("version 10 released in 2026")
	if slices.Contains(numeric, "10") || slices.Contains(numeric, "2026") {
		t.Errorf("expected numeric tokens removed, got %v", numeric)
	}
	if !slices.Contains(numeric, "version") || !slices.Contains(numeric, "released") {
		t.Errorf("expected real words kept, got %v", numeric)
	}

	bare := builder.Tokens("visit example.com rust")
	for _, noise := range []string{"example", "com"} {
		if slices.Contains(bare, noise) {
			t.Errorf("expected bare domain token %q removed, got %v", noise, bare)
		}
	}
	if !slices.Contains(bare, "visit") || !slices.Contains(bare, "rust") {
		t.Errorf("expected real words kept, got %v", bare)
	}

	handle := builder.Tokens("hey @someone@social.example how are you")
	for _, noise := range []string{"someone", "social", "example"} {
		if slices.Contains(handle, noise) {
			t.Errorf("expected handle token %q removed, got %v", noise, handle)
		}
	}
}

// TestTokensDropVerbs verifies that verbs are dropped while nouns and names
// are kept (Sachwörter statt Tunwörter).
func TestTokensDropVerbs(t *testing.T) {
	t.Parallel()
	builder := textvec.NewBuilder()
	tokens := builder.Tokens("I like dogs and go running with yacy")
	for _, verb := range []string{"like", "go", "running"} {
		if slices.Contains(tokens, verb) {
			t.Errorf("expected verb %q removed, got %v", verb, tokens)
		}
	}
	for _, noun := range []string{"dogs", "yacy"} {
		if !slices.Contains(tokens, noun) {
			t.Errorf("expected noun %q kept, got %v", noun, tokens)
		}
	}
}

func TestNewBuilderWithExtraStopwords(t *testing.T) {
	t.Parallel()
	builder := textvec.NewBuilderWithExtra([]string{"yacy", "searxng"})
	tokens := builder.Tokens("yacy searxng rust linux")
	if slices.Contains(tokens, "yacy") || slices.Contains(tokens, "searxng") {
		t.Errorf("expected extra stopwords removed, got %v", tokens)
	}
	if !slices.Contains(tokens, "rust") || !slices.Contains(tokens, "linux") {
		t.Errorf("expected real words kept, got %v", tokens)
	}
	// the default builder keeps those words.
	defaultTokens := textvec.NewBuilder().Tokens("yacy rust")
	if !slices.Contains(defaultTokens, "yacy") {
		t.Errorf("expected default builder to keep yacy, got %v", defaultTokens)
	}
}

func TestEmbeddedDictionaryLists(t *testing.T) {
	t.Parallel()
	builder := textvec.NewBuilder()
	// Words from the embedded dict files (stopwords and verbs, EN + DE).
	tokens := builder.Tokens("the aber gehen run linux")
	for _, unwanted := range []string{"the", "aber", "gehen", "run"} {
		if slices.Contains(tokens, unwanted) {
			t.Errorf("embedded dict word %q was not removed from %v", unwanted, tokens)
		}
	}
	if !slices.Contains(tokens, "linux") {
		t.Errorf("expected content word kept, got %v", tokens)
	}
}

func TestNewBuilderWithExtraDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	override := "# comment\n\nMyWord\nanotherword\n"
	if err := os.WriteFile(filepath.Join(dir, "extra.txt"), []byte(override), 0o644); err != nil {
		t.Fatalf("write override: %v", err)
	}
	// Non-txt files are ignored.
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("ignoredword\n"), 0o644); err != nil {
		t.Fatalf("write notes: %v", err)
	}
	builder := textvec.NewBuilderWithExtraDir(nil, dir)
	tokens := builder.Tokens("myword anotherword ignoredword linux")
	for _, unwanted := range []string{"myword", "anotherword"} {
		if slices.Contains(tokens, unwanted) {
			t.Errorf("override word %q was not removed from %v", unwanted, tokens)
		}
	}
	if !slices.Contains(tokens, "ignoredword") || !slices.Contains(tokens, "linux") {
		t.Errorf("expected non-txt and content words kept, got %v", tokens)
	}
	// A missing directory must not break the builder.
	missing := textvec.NewBuilderWithExtraDir(nil, filepath.Join(dir, "missing"))
	if missingTokens := missing.Tokens("myword linux"); !slices.Contains(missingTokens, "myword") {
		t.Errorf("expected missing dir to keep words, got %v", missingTokens)
	}
}

func TestCosineWithSynonyms(t *testing.T) {
	t.Parallel()

	synonyms := map[string][]string{
		"privacy":     {"private", "security"},
		"private":     {"privacy", "security"},
		"security":    {"privacy", "private"},
		"photography": {"photo", "camera"},
		"photo":       {"photography", "camera"},
		"camera":      {"photography", "photo"},
	}

	t.Run("exact match unchanged", func(t *testing.T) {
		t.Parallel()
		left := textvec.Vector{"privacy": 1.0}
		right := textvec.Vector{"privacy": 1.0}
		got := textvec.CosineWithSynonyms(left, right, synonyms)
		if got < 0.99 {
			t.Errorf("expected cosine ~1 for exact match, got %v", got)
		}
	})

	t.Run("synonym match gives partial credit", func(t *testing.T) {
		t.Parallel()
		left := textvec.Vector{"privacy": 1.0}
		right := textvec.Vector{"private": 1.0}
		got := textvec.CosineWithSynonyms(left, right, synonyms)
		if got < 0.49 || got > 0.51 {
			t.Errorf("expected cosine ~0.5 for synonym match, got %v", got)
		}
	})

	t.Run("no match gives zero", func(t *testing.T) {
		t.Parallel()
		left := textvec.Vector{"privacy": 1.0}
		right := textvec.Vector{"kubernetes": 1.0}
		got := textvec.CosineWithSynonyms(left, right, synonyms)
		if got != 0 {
			t.Errorf("expected cosine 0 for unrelated terms, got %v", got)
		}
	})

	t.Run("result capped at one", func(t *testing.T) {
		t.Parallel()
		left := textvec.Vector{"privacy": 1.0}
		right := textvec.Vector{"privacy": 1.0, "private": 1.0}
		got := textvec.CosineWithSynonyms(left, right, synonyms)
		if got > 1.0 {
			t.Errorf("expected cosine capped at 1.0, got %v", got)
		}
	})

	t.Run("nil synonyms falls back to exact", func(t *testing.T) {
		t.Parallel()
		left := textvec.Vector{"privacy": 1.0}
		right := textvec.Vector{"private": 1.0}
		got := textvec.CosineWithSynonyms(left, right, nil)
		if got != 0 {
			t.Errorf("expected cosine 0 with nil synonyms (exact only), got %v", got)
		}
	})

	t.Run("empty vectors give zero", func(t *testing.T) {
		t.Parallel()
		got := textvec.CosineWithSynonyms(textvec.Vector{}, textvec.Vector{"privacy": 1.0}, synonyms)
		if got != 0 {
			t.Errorf("expected cosine 0 for empty left vector, got %v", got)
		}
	})

	t.Run("bidirectional synonym lookup", func(t *testing.T) {
		t.Parallel()
		left := textvec.Vector{"private": 1.0}
		right := textvec.Vector{"privacy": 1.0}
		got := textvec.CosineWithSynonyms(left, right, synonyms)
		if got < 0.49 || got > 0.51 {
			t.Errorf("expected cosine ~0.5 for reverse synonym match, got %v", got)
		}
	})
}

func TestBuilderCosineUsesSynonyms(t *testing.T) {
	t.Parallel()
	builder := textvec.NewBuilder()

	// "privacy" and "private" are in the same embedded synset.
	left := textvec.Vector{"privacy": 1.0}
	right := textvec.Vector{"private": 1.0}

	got := builder.Cosine(left, right)
	if got <= 0 {
		t.Errorf("expected builder.Cosine to give partial credit for synonyms, got %v", got)
	}

	// Package-level Cosine should NOT give synonym credit.
	exact := textvec.Cosine(left, right)
	if exact != 0 {
		t.Errorf("expected package-level Cosine to give 0 for non-exact terms, got %v", exact)
	}
}

func TestEmbeddedSynonymsLoaded(t *testing.T) {
	t.Parallel()
	builder := textvec.NewBuilder()

	// "photography" and "photo" are in the same embedded synset.
	left := textvec.Vector{"photography": 1.0}
	right := textvec.Vector{"photo": 1.0}
	got := builder.Cosine(left, right)
	if got <= 0 {
		t.Errorf("expected embedded synonyms to connect photography/photo, got %v", got)
	}

	// German synset: "datenschutz" and "privacy" are connected.
	leftDE := textvec.Vector{"datenschutz": 1.0}
	rightDE := textvec.Vector{"privacy": 1.0}
	gotDE := builder.Cosine(leftDE, rightDE)
	if gotDE <= 0 {
		t.Errorf("expected embedded synonyms to connect datenschutz/privacy, got %v", gotDE)
	}
}

func TestOverrideSynonyms(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	extra := "# comment\nmyword: yourword, theirword\n\ninvalid line without colon\n\n: emptyword\n"
	if err := os.WriteFile(filepath.Join(dir, "extra_synonyms.txt"), []byte(extra), 0o644); err != nil {
		t.Fatalf("write override: %v", err)
	}
	builder := textvec.NewBuilderWithExtraDir(nil, dir)

	left := textvec.Vector{"myword": 1.0}
	right := textvec.Vector{"yourword": 1.0}
	got := builder.Cosine(left, right)
	if got <= 0 {
		t.Errorf("expected override synonyms to connect myword/yourword, got %v", got)
	}

	// Reverse direction should also work (bidirectional).
	left2 := textvec.Vector{"theirword": 1.0}
	right2 := textvec.Vector{"myword": 1.0}
	got2 := builder.Cosine(left2, right2)
	if got2 <= 0 {
		t.Errorf("expected bidirectional override synonyms, got %v", got2)
	}
}
