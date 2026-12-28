package sitegen_test

import (
	"strings"
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/sitegen"
)

// generatedTimeLayout mirrors the timestamp format of the generated date
// meta tag.
const generatedTimeLayout = "2006-01-02 15:04 MST"

// TestNewGeneratorDefaults covers NewGenerator, which wires the real clock.
// The generated date meta tag must carry the current time, and the
// highlight threshold and base URL must reach the rendered pages.
func TestNewGeneratorDefaults(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	writeFixtures(t, store)
	before := time.Now().UTC().Format(generatedTimeLayout)

	generator := sitegen.NewGenerator(store, testLogger(), testHighlightMinScore, testBaseURL)
	scores := map[string]float64{"alice@example.com": testTopScore}
	if err := generator.Generate(scores, nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	after := time.Now().UTC().Format(generatedTimeLayout)

	// The date meta tag proves the constructor uses the real clock. Accept
	// the timestamps from before and after the build so a minute boundary
	// crossed during generation cannot flake the test.
	index := readSiteFile(t, store, "index.html")
	beforeTag := `<meta name="date" content="` + before + `">`
	afterTag := `<meta name="date" content="` + after + `">`
	if !strings.Contains(index, beforeTag) && !strings.Contains(index, afterTag) {
		t.Errorf("expected date meta tag %q or %q, got:\n%s", beforeTag, afterTag, index)
	}

	// The base URL reaches the OpenGraph tags of the user pages.
	page := readSiteFile(t, store, "users/alice@example.com.html")
	ogURL := `<meta property="og:url" content="` + testBaseURL + `/users/alice@example.com.html">`
	assertContains(t, page, ogURL)

	// The highlight threshold reaches the user list: alice's score is above
	// testHighlightMinScore, so her row is highlighted.
	list := readSiteFile(t, store, "users/index.html")
	assertContains(t, list, `<tr class="topmatch">`)
}
