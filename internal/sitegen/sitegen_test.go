package sitegen_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/sitegen"
	"github.com/exiguus/fedimatch/internal/storage"
	"github.com/exiguus/fedimatch/internal/version"
)

const (
	testScore             = 0.42
	testOtherScore        = 0.17
	testMatchScore        = 0.77
	testHighlightMinScore = 0.8
	testTopScore          = 0.95
	testBaseURL           = "https://fedimatch.example"
	testDirPerm           = 0o755
	testFilePerm          = 0o644
)

// mapDoc mirrors the frontmatter of the generated map files.
type mapDoc struct {
	Type      string `json:"type"      yaml:"type"`
	Kind      string `json:"kind"      yaml:"kind"`
	Generated string `json:"generated" yaml:"generated"`
}

func fixedNow() time.Time {
	return time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC)
}

func testLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func newTestStore(t *testing.T) *storage.Store {
	t.Helper()
	return storage.NewWithClock(t.TempDir(), fixedNow)
}

// testUser builds a complete user profile for fixtures.
func testUser(acct, name, bio string, stub bool) *model.User {
	return &model.User{
		Type:            model.TypeUser,
		Acct:            acct,
		Username:        model.UsernameOf(acct),
		Instance:        model.DomainOf(acct, ""),
		URL:             model.ProfileURL(acct),
		Avatar:          storage.SanitizeName(acct) + ".png",
		AvatarFetchedAt: "",
		DisplayName:     name,
		Bio:             bio,
		Fields:          []model.Field{{Name: "Pronouns", Value: "they/them"}},
		Hashtags:        []string{"go"},
		Keywords:        []model.Keyword{{Term: "go", Weight: 0.9}, {Term: "rust", Weight: 0.4}},
		ContentKeywords: nil,
		ProfileTags:     nil,
		FollowersCount:  10,
		FollowingCount:  5,
		StatusesCount:   20,
		Bot:             false,
		CreatedAt:       "2020-01-01T00:00:00Z",
		LastStatusAt:    "2026-02-01T00:00:00Z",
		LastCrawled:     "2026-02-05T11:00:00Z",
		FirstSeen:       "2026-02-01T00:00:00Z",
		FirstMatched:    "",
		Stub:            stub,
		Source:          model.SourceDirectory,
		Following:       nil,
		Followers:       nil,
		Languages:       []string{"en"},
	}
}

// testInstance builds a complete instance profile for fixtures.
func testInstance(domain string, links []model.Link) *model.Instance {
	return &model.Instance{
		Type:             model.TypeInstance,
		Domain:           domain,
		URL:              "https://" + domain,
		Software:         "mastodon",
		Version:          "4.3.0",
		Title:            "Test instance " + domain,
		Description:      "A test instance.",
		UsersFound:       7,
		ProfilesCreated:  3,
		PeersCount:       4,
		LinkedInstances:  links,
		FirstSeen:        "2026-02-01T00:00:00Z",
		LastCrawled:      "2026-02-05T11:00:00Z",
		CrawlStatus:      model.StatusOK,
		RobotsAllowed:    true,
		DirectoryEnabled: true,
		Notes:            "",
	}
}

// writeFixtures writes a small but complete data set into the store.
func writeFixtures(t *testing.T, store *storage.Store) {
	t.Helper()
	owner := &model.Me{
		Type:            model.TypeMe,
		Handle:          "@owner@home.example",
		Username:        "owner",
		Instance:        "home.example",
		URL:             "https://home.example/@owner",
		DisplayName:     "Site Owner",
		Bio:             "I like Go and photography.",
		Updated:         "2026-02-05T10:00:00Z",
		FollowingCount:  3,
		FollowersCount:  2,
		Keywords:        []model.Keyword{{Term: "go", Weight: 1.0}},
		ContentKeywords: nil,
		ProfileTags:     nil,
		Following:       []string{"alice@example.com"},
		Followers:       nil,
		Boosted:         nil,
		Mentioned:       nil,
		Hashtags:        nil,
	}
	if err := store.SaveMe(owner, "# Owner\n\nI like Go and photography.\n"); err != nil {
		t.Fatalf("save me: %v", err)
	}
	alice := testUser("alice@example.com", "Alice", "Go developer and photographer.", false)
	alice.Following = []string{"bob@example.org", "dave@nowhere.example"}
	alice.FirstMatched = "2026-02-01T09:00:00Z"
	bob := testUser("bob@example.org", "Bob", "Rust and hiking.", false)
	bob.FirstMatched = "2026-02-03T14:30:00Z"
	carol := testUser("carol@elsewhere.example", "", "", true)
	for _, user := range []*model.User{alice, bob, carol} {
		if err := store.SaveUser(user, "# "+user.Acct+"\n"); err != nil {
			t.Fatalf("save user %s: %v", user.Acct, err)
		}
		if err := store.SaveAvatar(user.Avatar, []byte("fake-png-bytes")); err != nil {
			t.Fatalf("save avatar %s: %v", user.Acct, err)
		}
	}
	home := testInstance("home.example", []model.Link{{Domain: "example.com", Via: model.ViaPeers, Count: 2}})
	example := testInstance("example.com", nil)
	exampleOrg := testInstance("example.org", nil)
	for _, instance := range []*model.Instance{home, example, exampleOrg} {
		if err := store.SaveInstance(instance, "# "+instance.Domain+"\n"); err != nil {
			t.Fatalf("save instance %s: %v", instance.Domain, err)
		}
	}
	match := &model.Match{
		Type:    model.TypeMatch,
		Date:    "2026-02-04",
		Acct:    "alice@example.com",
		Score:   testMatchScore,
		Sent:    true,
		Reasons: []string{"keyword overlap", "network overlap"},
	}
	if err := store.SaveMatch(match); err != nil {
		t.Fatalf("save match: %v", err)
	}
	instanceMap := mapDoc{Type: model.TypeMap, Kind: "instances", Generated: "2026-02-05T11:00:00Z"}
	body := "# Fediverse instance map\n\n- [home.example](maps/home.example.md)\n"
	if err := store.WriteMarkdown(store.MapInstancesPath(), instanceMap, body); err != nil {
		t.Fatalf("write instance map: %v", err)
	}
	subMap := mapDoc{Type: model.TypeMap, Kind: "instances", Generated: "2026-02-05T11:00:00Z"}
	subBody := "# Instance map — home.example\n\n```mermaid\nflowchart LR\n    home_example --> example_com\n```\n"
	if err := store.WriteMarkdown(store.MapSubPath("home.example"), subMap, subBody); err != nil {
		t.Fatalf("write instance sub-map: %v", err)
	}
	userMap := mapDoc{Type: model.TypeMap, Kind: "users", Generated: "2026-02-05T11:00:00Z"}
	userBody := "# Fediverse user map\n\n- [`alice@example.com`](maps/alice@example.com.md)\n"
	if err := store.WriteMarkdown(store.MapUsersPath(), userMap, userBody); err != nil {
		t.Fatalf("write user map: %v", err)
	}
	userSubMap := mapDoc{Type: model.TypeMap, Kind: "users", Generated: "2026-02-05T11:00:00Z"}
	userSubBody := "# User map — `alice@example.com`\n\n" +
		"```mermaid\nflowchart LR\n    alice_example_com --> bob_example_org\n```\n"
	if err := store.WriteMarkdown(store.MapSubPath("alice@example.com"), userSubMap, userSubBody); err != nil {
		t.Fatalf("write user sub-map: %v", err)
	}
}

// readSiteFile reads a generated file below the site directory.
func readSiteFile(t *testing.T, store *storage.Store, relPath string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(store.SiteDir(), relPath))
	if err != nil {
		t.Fatalf("read site file %s: %v", relPath, err)
	}
	return string(data)
}

func assertContains(t *testing.T, content, needle string) {
	t.Helper()
	if !strings.Contains(content, needle) {
		t.Errorf("expected %q in content, got:\n%s", needle, content)
	}
}

func TestGenerateCreatesAllPages(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	scores := map[string]float64{
		"alice@example.com": testScore,
		"bob@example.org":   testOtherScore,
	}
	if err := generator.Generate(scores, nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	expected := []string{
		"index.html",
		"style.css",
		"maps.html",
		"maps/home.example.html",
		"maps/alice@example.com.html",
		"matches.html",
		"users/index.html",
		"users/alice@example.com.html",
		"users/bob@example.org.html",
		"users/carol@elsewhere.example.html",
		"avatars/alice@example.com.webp",
		"instances/index.html",
		"instances/home.example.html",
		"instances/example.com.html",
		"instances/example.org.html",
	}
	for _, relPath := range expected {
		if _, err := os.Stat(filepath.Join(store.SiteDir(), relPath)); err != nil {
			t.Errorf("expected site file %s: %v", relPath, err)
		}
	}
}

func TestGenerateIndexContent(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	scores := map[string]float64{"alice@example.com": testScore}
	if err := generator.Generate(scores, nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	index := readSiteFile(t, store, "index.html")
	assertContains(t, index, "Site Owner")
	assertContains(t, index, "@owner@home.example")
	assertContains(t, index, "3 user profiles")
	assertContains(t, index, "3 instances discovered")
	assertContains(t, index, "1 matches sent")
	assertContains(t, index, "Alice")
	assertContains(t, index, "0.420")
	assertContains(t, index, "users/alice@example.com.html")
	// The top-matches table carries each candidate's first-matched date
	// (alice was first matched on 2026-02-01) as its own column.
	assertContains(t, index, "<th>Date</th>")
	assertContains(t, index, "<td>2026-02-01</td>")
}

func TestGenerateUserPageContent(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	scores := map[string]float64{"alice@example.com": testScore}
	if err := generator.Generate(scores, nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	page := readSiteFile(t, store, "users/alice@example.com.html")
	assertContains(t, page, "Alice")
	assertContains(t, page, "Go developer and photographer.")
	assertContains(t, page, "0.420")
	assertContains(t, page, "Pronouns")
	// the downloaded avatar is shown on the profile page.
	assertContains(t, page, `<img class="avatar" src="../avatars/alice@example.com.webp" alt="" loading="lazy">`)
	// OpenGraph tags feed link previews (e.g. Telegram) with title, avatar
	// and the canonical page URL, all absolute via the configured base URL.
	assertContains(t, page, `<meta property="og:title" content="Alice">`)
	ogImage := `<meta property="og:image" content="` + testBaseURL + `/avatars/alice@example.com.webp">`
	assertContains(t, page, ogImage)
	ogURL := `<meta property="og:url" content="` + testBaseURL + `/users/alice@example.com.html">`
	assertContains(t, page, ogURL)
	// hashtags link to the tag page on the user's home instance.
	assertContains(t, page, `href="https://example.com/tags/go"`)
	// hashtags and keywords render as lists, dates as a table at the bottom.
	assertContains(t, page, `<ul class="taglist">`)
	assertContains(t, page, "<h2>Dates</h2>")
	assertContains(t, page, "<th>Created</th>")
	assertContains(t, page, "<th>Last status</th>")
	assertContains(t, page, "<th>First seen</th>")
	// bob has a local profile: link to the generated page.
	assertContains(t, page, `href="bob@example.org.html"`)
	// dave has no profile: link to the fediverse profile URL.
	assertContains(t, page, `href="https://nowhere.example/@dave"`)
	// the stub user page mentions the stub state.
	stubPage := readSiteFile(t, store, "users/carol@elsewhere.example.html")
	assertContains(t, stubPage, "Stub profile")
}

func TestGenerateUserListContent(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	if err := generator.Generate(nil, nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	page := readSiteFile(t, store, "users/index.html")
	assertContains(t, page, "Keywords")
	assertContains(t, page, "Hashtags")
	// hashtags in the list link to the tag page on the user's home instance.
	assertContains(t, page, `href="https://example.com/tags/go"`)
	assertContains(t, page, "#go")
}

func TestGenerateHighlightsTopMatches(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	scores := map[string]float64{"alice@example.com": testTopScore, "bob@example.org": testScore}
	if err := generator.Generate(scores, nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	list := readSiteFile(t, store, "users/index.html")
	assertContains(t, list, `<tr class="topmatch">`)
	if count := strings.Count(list, `class="topmatch"`); count != 1 {
		t.Errorf("expected exactly one highlighted row, got %d:\n%s", count, list)
	}
	page := readSiteFile(t, store, "users/alice@example.com.html")
	assertContains(t, page, `<p class="topmatch">`)
	assertContains(t, page, "top match")
	// bob is below the threshold: no highlight.
	bobPage := readSiteFile(t, store, "users/bob@example.org.html")
	if strings.Contains(bobPage, "topmatch") {
		t.Errorf("bob below threshold must not be highlighted:\n%s", bobPage)
	}
}

func TestGenerateInstancePageContent(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	if err := generator.Generate(nil, nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	page := readSiteFile(t, store, "instances/home.example.html")
	assertContains(t, page, "home.example")
	assertContains(t, page, "mastodon")
	// the linked instance example.com has a local page.
	assertContains(t, page, `href="example.com.html"`)
	// alice's home instance lists her as a known user.
	aliceHome := readSiteFile(t, store, "instances/example.com.html")
	assertContains(t, aliceHome, "Known users on this instance")
	assertContains(t, aliceHome, `href="../users/alice@example.com.html"`)
}

func TestGenerateMapsPageContent(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	if err := generator.Generate(nil, nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	page := readSiteFile(t, store, "maps.html")
	assertContains(t, page, "Fediverse instance map")
	assertContains(t, page, "Fediverse user map")
	// The landing page links only to the per-entity sub-pages; markdown
	// file links are rewritten to the generated HTML pages.
	assertContains(t, page, `href="maps/home.example.html"`)
	assertContains(t, page, `href="maps/alice@example.com.html"`)
	if strings.Contains(page, `href="maps/home.example.md"`) ||
		strings.Contains(page, `href="maps/alice@example.com.md"`) {
		t.Errorf("maps page still links to markdown files:\n%s", page)
	}
	// No tables and no inline charts on the landing page.
	if strings.Contains(page, "<table>") {
		t.Errorf("maps page still contains a table:\n%s", page)
	}
	if strings.Contains(page, `class="language-mermaid"`) {
		t.Errorf("maps page still embeds an inline chart:\n%s", page)
	}
	if strings.Contains(page, "mailto:") {
		t.Errorf("maps page contains mailto: links:\n%s", page)
	}
	// The sub-pages hold the charts and link back to the maps page; their
	// resources use the parent-directory root prefix.
	part := readSiteFile(t, store, "maps/home.example.html")
	assertContains(t, part, `class="language-mermaid"`)
	assertContains(t, part, "Instance map — home.example")
	assertContains(t, part, `href="../maps.html"`)
	assertContains(t, part, `href="../style.css"`)
	userPart := readSiteFile(t, store, "maps/alice@example.com.html")
	assertContains(t, userPart, `class="language-mermaid"`)
	assertContains(t, userPart, "User map — alice@example.com")
	assertContains(t, userPart, `href="../maps.html"`)
	assertContains(t, userPart, `href="../style.css"`)
	if strings.Contains(userPart, "mailto:") {
		t.Errorf("user sub-map page contains mailto: links:\n%s", userPart)
	}
}

func TestGenerateMatchesPageContent(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	scores := map[string]float64{"alice@example.com": testScore, "bob@example.org": testOtherScore}
	if err := generator.Generate(scores, nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	page := readSiteFile(t, store, "matches.html")
	assertContains(t, page, "2026-02-04")
	assertContains(t, page, "0.770")
	assertContains(t, page, "keyword overlap, network overlap")
	assertContains(t, page, "Current top candidates")
	// The candidates table shows per-candidate first-matched dates
	// (alice 2026-02-01, bob 2026-02-03), while the sent-history row
	// above keeps its own sent date (2026-02-04).
	assertContains(t, page, "<th>Date</th>")
	assertContains(t, page, "<td>2026-02-01</td>")
	assertContains(t, page, "<td>2026-02-03</td>")
}

func TestGenerateEmptyData(t *testing.T) {
	store := newTestStore(t)
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	if err := generator.Generate(nil, nil); err != nil {
		t.Fatalf("generate with empty data: %v", err)
	}
	index := readSiteFile(t, store, "index.html")
	assertContains(t, index, "No owner profile yet")
	assertContains(t, index, "No scored candidates yet")
	// maps page works without generated map files.
	maps := readSiteFile(t, store, "maps.html")
	assertContains(t, maps, "Fediverse maps")
}

func TestGenerateHeadMeta(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	if err := generator.Generate(nil, nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	// Every page shares the head block: robots directives, generator and the
	// creation date (fixedNow formats as "2026-02-05 12:00 UTC").
	for _, page := range []string{"index.html", "maps.html"} {
		content := readSiteFile(t, store, page)
		assertContains(t, content, `<meta name="robots" content="noindex, nofollow, noarchive">`)
		// Derived from internal/version so a version bump only requires
		// regenerating the goldens, not editing this test.
		assertContains(t, content, `<meta name="generator" content="`+version.Generator+`">`)
		assertContains(t, content, `<meta name="date" content="2026-02-05 12:00 UTC">`)
	}
}

func TestGenerateRemovesStaleFiles(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	staleDir := filepath.Join(store.SiteDir(), "users")
	if err := os.MkdirAll(staleDir, 0o755); err != nil {
		t.Fatalf("mkdir stale: %v", err)
	}
	stalePath := filepath.Join(staleDir, "stale.html")
	if err := os.WriteFile(stalePath, []byte("stale"), 0o644); err != nil {
		t.Fatalf("write stale: %v", err)
	}
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	if err := generator.Generate(nil, nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Errorf("expected stale file to be removed, stat err: %v", err)
	}
}

func TestGenerateEscapesRawHTMLInBio(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	evil := testUser("mallory@evil.example", "Mallory", "hello <img src=x onerror=alert(1)> world", false)
	// No avatar: any <img> tag in the page must come from the bio.
	evil.Avatar = ""
	if err := store.SaveUser(evil, "# mallory\n"); err != nil {
		t.Fatalf("save user: %v", err)
	}
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	if err := generator.Generate(nil, nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	page := readSiteFile(t, store, "users/mallory@evil.example.html")
	if strings.Contains(page, "<img") || strings.Contains(page, "onerror") {
		t.Errorf("raw HTML from bio was not sanitized:\n%s", page)
	}
	// no avatar means no og:image preview tag either.
	if strings.Contains(page, "og:image") {
		t.Errorf("expected no og:image tag without avatar:\n%s", page)
	}
	assertContains(t, page, "hello")
	assertContains(t, page, "world")
}

func TestGenerateMatchBreakdownDetail(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	alice, _, err := store.LoadUser("alice@example.com")
	if err != nil || alice == nil {
		t.Fatalf("load alice: %v", err)
	}
	alice.ContentKeywords = []model.Keyword{{Term: "go", Weight: 0.5}}
	alice.ProfileTags = []string{"go"}
	if serr := store.SaveUser(alice, "# alice\n"); serr != nil {
		t.Fatalf("save alice: %v", serr)
	}
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	scores := map[string]float64{"alice@example.com": testScore}
	breakdowns := map[string]model.Breakdown{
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
	if gerr := generator.Generate(scores, breakdowns); gerr != nil {
		t.Fatalf("generate: %v", gerr)
	}
	matches := readSiteFile(t, store, "matches.html")
	assertContains(t, matches, "<th>Category</th><th>Section</th><th>Cosine</th><th>Weight</th><th>Contribution</th>")
	assertContains(t, matches, "words total")
	assertContains(t, matches, "hashtags total")
	// Words subtotal 0.5*0.36 + 0.25*0.24 = 0.24, hashtags subtotal 1.0*0.24 = 0.24.
	assertContains(t, matches, "0.240")
	user := readSiteFile(t, store, "users/alice@example.com.html")
	assertContains(t, user, "Interests (profile)")
	assertContains(t, user, "Interests (toots)")
	assertContains(t, user, "Profile hashtags")
	assertContains(t, user, "Hashtags (toots)")
}

func TestGenerateListPageCounts(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	// Fixtures: alice + bob are full profiles, carol is a stub; all three
	// instances are StatusOK. Mark one instance as only discovered.
	inst, _, err := store.LoadInstance("example.org")
	if err != nil || inst == nil {
		t.Fatalf("load instance: %v", err)
	}
	inst.CrawlStatus = model.StatusDiscovered
	if serr := store.SaveInstance(inst, "# example.org\n"); serr != nil {
		t.Fatalf("save instance: %v", serr)
	}
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	if gerr := generator.Generate(nil, nil); gerr != nil {
		t.Fatalf("generate: %v", gerr)
	}
	users := readSiteFile(t, store, "users/index.html")
	assertContains(t, users, "2 of 3 profiles fully crawled (rest are stubs)")
	instances := readSiteFile(t, store, "instances/index.html")
	assertContains(t, instances, "2 of 3 instances crawled (rest only discovered)")
}

func TestGenerateSkipsCorruptFiles(t *testing.T) {
	store := newTestStore(t)
	writeFixtures(t, store)
	// A corrupt user profile and a corrupt map sub-page must not abort the
	// generation; both are quarantined below the corrupt directory.
	corruptUser := store.UserPath("mallory@evil.example")
	corruptMap := store.MapSubPath("broken.example")
	for _, path := range []string{corruptUser, corruptMap} {
		if err := os.MkdirAll(filepath.Dir(path), testDirPerm); err != nil {
			t.Fatalf("mkdir for %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte("---\nacct: [unclosed\n---\n"), testFilePerm); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	if err := generator.Generate(nil, nil); err != nil {
		t.Fatalf("generate must not abort on corrupt files: %v", err)
	}
	if corrupt := store.CorruptFiles(); len(corrupt) != 2 {
		t.Errorf("expected 2 recorded corrupt files, got %d", len(corrupt))
	}
	for _, path := range []string{corruptUser, corruptMap} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("expected %s to be quarantined", path)
		}
	}
	// The intact pages are still generated.
	_ = readSiteFile(t, store, "users/alice@example.com.html")
	_ = readSiteFile(t, store, "maps/home.example.html")
}
