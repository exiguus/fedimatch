package maps_test

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/maps"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
)

const (
	testUsersFound      = 7
	testProfilesCreated = 3
	testPeersCount      = 4
	testLinkCount       = 1
	testManyInstances   = 120
)

// mapFrontmatter mirrors the generated map frontmatter for round-trip checks.
type mapFrontmatter struct {
	Type      string `json:"type"           yaml:"type"`
	Kind      string `json:"kind"           yaml:"kind"`
	Generated string `json:"generated"      yaml:"generated"`
	Name      string `json:"name,omitempty" yaml:"name,omitempty"`
}

func fixedNow() time.Time {
	return time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC)
}

func testLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func testInstance(domain string) model.Instance {
	return model.Instance{
		Type:             model.TypeInstance,
		Domain:           domain,
		URL:              "https://" + domain,
		Software:         "mastodon",
		Version:          "4.3.0",
		Title:            domain,
		Description:      "Test instance",
		UsersFound:       testUsersFound,
		ProfilesCreated:  testProfilesCreated,
		PeersCount:       testPeersCount,
		LinkedInstances:  nil,
		FirstSeen:        "2026-02-01T00:00:00Z",
		LastCrawled:      "2026-02-05T11:00:00Z",
		CrawlStatus:      model.StatusOK,
		RobotsAllowed:    true,
		DirectoryEnabled: true,
		Notes:            "",
	}
}

func testUser(acct string) model.User {
	return model.User{
		Type:            model.TypeUser,
		Acct:            acct,
		Username:        model.UsernameOf(acct),
		Instance:        model.DomainOf(acct, ""),
		URL:             model.ProfileURL(acct),
		Avatar:          "",
		AvatarFetchedAt: "",
		DisplayName:     model.UsernameOf(acct),
		Bio:             "Go and photography",
		Fields:          nil,
		Hashtags:        []string{"go"},
		Keywords:        []model.Keyword{{Term: "go", Weight: 0.9}},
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
		Stub:            false,
		Source:          model.SourceDirectory,
		Following:       nil,
		Followers:       nil,
		Languages:       []string{"en"},
	}
}

func saveFixtures(t *testing.T, store *storage.Store) {
	t.Helper()
	firstInstance := testInstance("one.example")
	secondInstance := testInstance("two.example")
	firstInstance.LinkedInstances = []model.Link{
		{Domain: secondInstance.Domain, Via: model.ViaPeers, Count: testLinkCount},
	}
	if err := store.SaveInstance(&firstInstance, "# One\n"); err != nil {
		t.Fatalf("SaveInstance first failed: %v", err)
	}
	if err := store.SaveInstance(&secondInstance, "# Two\n"); err != nil {
		t.Fatalf("SaveInstance second failed: %v", err)
	}

	alice := testUser("alice@one.example")
	bob := testUser("bob@two.example")
	alice.Following = []string{bob.Acct}
	if err := store.SaveUser(&alice, "# Alice\n"); err != nil {
		t.Fatalf("SaveUser alice failed: %v", err)
	}
	if err := store.SaveUser(&bob, "# Bob\n"); err != nil {
		t.Fatalf("SaveUser bob failed: %v", err)
	}
}

func assertContains(t *testing.T, content string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(content, part) {
			t.Errorf("expected content to contain %q:\n%s", part, content)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s failed: %v", path, err)
	}
	return string(data)
}

func TestGenerateWritesBothMaps(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	saveFixtures(t, store)

	if err := maps.Generate(store, testLogger(), nil); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	instanceContent := readFile(t, store.MapInstancesPath())
	subContent := readFile(t, store.MapSubPath("one.example"))
	userContent := readFile(t, store.MapUsersPath())
	userSubContent := readFile(t, store.MapSubPath("alice@one.example"))

	// The main maps hold only the overview links named after each entity;
	// the graphs live in the per-entity sub-map files under maps/.
	assertContains(t, instanceContent,
		"- [one.example](maps/one.example.md)",
		"- [two.example](maps/two.example.md)")
	assertContains(t, subContent,
		"# Instance map — one.example", "flowchart LR", "one_example", "two_example", "-->|peers|")
	assertContains(t, userContent, "- [`alice@one.example`](maps/alice@one.example.md)")
	assertContains(t, userSubContent,
		"# User map — `alice@one.example`", "flowchart LR", "alice_one_example", "bob_two_example", "-->|follows|")
	// Bob has no connections, so he gets no sub-map and no overview link.
	if strings.Contains(userContent, "bob@two.example") {
		t.Errorf("unconnected user leaked into user map overview:\n%s", userContent)
	}
	if _, err := os.Stat(store.MapSubPath("bob@two.example")); !os.IsNotExist(err) {
		t.Errorf("expected no sub-map for unconnected user, stat err: %v", err)
	}
	for name, content := range map[string]string{"instance": instanceContent, "user": userContent} {
		if strings.Contains(content, "| ") {
			t.Errorf("main %s map still contains a table:\n%s", name, content)
		}
	}
}

func TestGenerateFrontmatterRoundTrip(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	saveFixtures(t, store)
	if err := maps.GenerateWithClock(store, testLogger(), fixedNow, nil); err != nil {
		t.Fatalf("GenerateWithClock failed: %v", err)
	}

	var instanceFM mapFrontmatter
	instanceBody, err := store.ReadMarkdown(store.MapInstancesPath(), &instanceFM)
	if err != nil {
		t.Fatalf("ReadMarkdown instance map failed: %v", err)
	}
	if instanceFM.Type != model.TypeMap || instanceFM.Kind != "instances" || instanceFM.Name != "" {
		t.Errorf("unexpected instance frontmatter: %+v", instanceFM)
	}
	if instanceFM.Generated != fixedNow().UTC().Format(time.RFC3339) {
		t.Errorf("unexpected generated timestamp: %q", instanceFM.Generated)
	}
	if !strings.Contains(instanceBody, "Fediverse instance map") {
		t.Errorf("instance body was not returned: %q", instanceBody)
	}

	var subFM mapFrontmatter
	subBody, err := store.ReadMarkdown(store.MapSubPath("one.example"), &subFM)
	if err != nil {
		t.Fatalf("ReadMarkdown instance sub-map failed: %v", err)
	}
	if subFM.Name != "one.example" {
		t.Errorf("unexpected sub-map name: %+v", subFM)
	}
	if !strings.Contains(subBody, "flowchart LR") {
		t.Errorf("sub-map body has no graph: %q", subBody)
	}

	var userFM mapFrontmatter
	userBody, err := store.ReadMarkdown(store.MapUsersPath(), &userFM)
	if err != nil {
		t.Fatalf("ReadMarkdown user map failed: %v", err)
	}
	if userFM.Type != model.TypeMap || userFM.Kind != "users" || userFM.Name != "" {
		t.Errorf("unexpected user frontmatter: %+v", userFM)
	}
	if userFM.Generated != fixedNow().UTC().Format(time.RFC3339) {
		t.Errorf("unexpected generated timestamp: %q", userFM.Generated)
	}
	if !strings.Contains(userBody, "Fediverse user map") {
		t.Errorf("user body was not returned: %q", userBody)
	}

	var userSubFM mapFrontmatter
	userSubBody, err := store.ReadMarkdown(store.MapSubPath("alice@one.example"), &userSubFM)
	if err != nil {
		t.Fatalf("ReadMarkdown user sub-map failed: %v", err)
	}
	if userSubFM.Name != "alice@one.example" {
		t.Errorf("unexpected user sub-map name: %+v", userSubFM)
	}
	if !strings.Contains(userSubBody, "flowchart LR") {
		t.Errorf("user sub-map body has no graph: %q", userSubBody)
	}
}

func TestGenerateWritesOneSubMapPerInstance(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	for idx := range testManyInstances {
		inst := testInstance(fmt.Sprintf("host%03d.example", idx))
		if err := store.SaveInstance(&inst, "# host\n"); err != nil {
			t.Fatalf("SaveInstance failed: %v", err)
		}
	}
	// A stale sub-map from an earlier run must be removed.
	stalePath := store.MapSubPath("stale.example")
	if err := os.MkdirAll(filepath.Dir(stalePath), 0o755); err != nil {
		t.Fatalf("mkdir maps dir: %v", err)
	}
	if err := os.WriteFile(stalePath, []byte("stale"), 0o644); err != nil {
		t.Fatalf("write stale sub-map: %v", err)
	}

	if err := maps.Generate(store, testLogger(), nil); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	mainContent := readFile(t, store.MapInstancesPath())
	assertContains(t, mainContent,
		"- [host000.example](maps/host000.example.md)",
		"- [host119.example](maps/host119.example.md)")
	if strings.Contains(mainContent, "| ") {
		t.Errorf("main instance map still contains a table:\n%s", mainContent)
	}
	for idx := range testManyInstances {
		name := fmt.Sprintf("host%03d.example", idx)
		if _, err := os.Stat(store.MapSubPath(name)); err != nil {
			t.Errorf("expected sub-map for %s: %v", name, err)
		}
	}
	if _, err := os.Stat(store.MapSubPath("host120.example")); !os.IsNotExist(err) {
		t.Errorf("expected no sub-map for host120.example, stat err: %v", err)
	}
	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Errorf("expected stale sub-map removed, stat err: %v", err)
	}
}

func TestGenerateWritesOneSubMapPerConnectedUser(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	// 45 connected users in a follow ring: one sub-map per user.
	for idx := range 45 {
		user := testUser(fmt.Sprintf("user%02d@example.com", idx))
		user.Following = []string{fmt.Sprintf("user%02d@example.com", (idx+1)%45)}
		if err := store.SaveUser(&user, "# user\n"); err != nil {
			t.Fatalf("SaveUser failed: %v", err)
		}
	}
	// An unconnected user gets no sub-map and no overview link.
	lonely := testUser("lonely@example.com")
	if err := store.SaveUser(&lonely, "# lonely\n"); err != nil {
		t.Fatalf("SaveUser lonely failed: %v", err)
	}
	// A stale sub-map from an earlier run must be removed.
	stalePath := store.MapSubPath("stale@example.com")
	if err := os.MkdirAll(filepath.Dir(stalePath), 0o755); err != nil {
		t.Fatalf("mkdir maps dir: %v", err)
	}
	if err := os.WriteFile(stalePath, []byte("stale"), 0o644); err != nil {
		t.Fatalf("write stale sub-map: %v", err)
	}

	if err := maps.Generate(store, testLogger(), nil); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	mainContent := readFile(t, store.MapUsersPath())
	assertContains(t, mainContent,
		"- [`user00@example.com`](maps/user00@example.com.md)",
		"- [`user44@example.com`](maps/user44@example.com.md)")
	if strings.Contains(mainContent, "lonely@example.com") {
		t.Errorf("unconnected user leaked into user map overview:\n%s", mainContent)
	}
	if strings.Contains(mainContent, "| ") {
		t.Errorf("main user map still contains a table:\n%s", mainContent)
	}
	for idx := range 45 {
		name := fmt.Sprintf("user%02d@example.com", idx)
		if _, err := os.Stat(store.MapSubPath(name)); err != nil {
			t.Errorf("expected sub-map for %s: %v", name, err)
		}
	}
	if _, err := os.Stat(store.MapSubPath("lonely@example.com")); !os.IsNotExist(err) {
		t.Errorf("expected no sub-map for unconnected user, stat err: %v", err)
	}
	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Errorf("expected stale sub-map removed, stat err: %v", err)
	}
	// Each per-user chart stays small: at most 30 follow edges (maxUserMapEdges).
	for idx := range 45 {
		name := fmt.Sprintf("user%02d@example.com", idx)
		content := readFile(t, store.MapSubPath(name))
		if strings.Count(content, "-->") > 30 {
			t.Errorf("user sub-map %s has too many edges:\n%s", name, content)
		}
	}
}

func TestGenerateExcludesBlacklistedDomains(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	saveFixtures(t, store)
	blacklisted := func(domain string) bool {
		return domain == "two.example" || strings.HasSuffix(domain, ".two.example")
	}
	if err := maps.Generate(store, testLogger(), blacklisted); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	mainContent := readFile(t, store.MapInstancesPath())
	subContent := readFile(t, store.MapSubPath("one.example"))
	userContent := readFile(t, store.MapUsersPath())
	userSubContent := readFile(t, store.MapSubPath("alice@one.example"))
	for name, content := range map[string]string{"main": mainContent, "sub": subContent} {
		if strings.Contains(content, "two.example") || strings.Contains(content, "two_example") {
			t.Errorf("blacklisted instance leaked into %s map:\n%s", name, content)
		}
	}
	for name, content := range map[string]string{"main": userContent, "sub": userSubContent} {
		if strings.Contains(content, "bob@two.example") || strings.Contains(content, "bob_two_example") {
			t.Errorf("blacklisted user leaked into user %s map:\n%s", name, content)
		}
	}
	assertContains(t, mainContent, "one.example")
	assertContains(t, userContent, "alice@one.example")
	// Alice's only follow target is blacklisted, so the sub-map chart has
	// no edges and declares no nodes at all.
	if strings.Contains(userSubContent, "-->") {
		t.Errorf("blacklisted follow leaked into user sub-map:\n%s", userSubContent)
	}
}

func TestGenerateExcludesUnreachableInstances(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	reachable := testInstance("reachable.example")
	unreachable := testInstance("unreachable.example")
	unreachable.CrawlStatus = model.StatusDiscovered
	reachable.LinkedInstances = []model.Link{
		{Domain: unreachable.Domain, Via: model.ViaPeers, Count: testLinkCount},
	}
	if err := store.SaveInstance(&reachable, "# reachable\n"); err != nil {
		t.Fatalf("SaveInstance reachable failed: %v", err)
	}
	if err := store.SaveInstance(&unreachable, "# unreachable\n"); err != nil {
		t.Fatalf("SaveInstance unreachable failed: %v", err)
	}

	if err := maps.Generate(store, testLogger(), nil); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	mainContent := readFile(t, store.MapInstancesPath())
	subContent := readFile(t, store.MapSubPath("reachable.example"))
	for name, content := range map[string]string{"main": mainContent, "sub": subContent} {
		if strings.Contains(content, "unreachable.example") ||
			strings.Contains(content, "unreachable_example") {
			t.Errorf("unreachable instance leaked into %s map:\n%s", name, content)
		}
	}
	assertContains(t, mainContent, "reachable.example")
	assertContains(t, subContent, "reachable_example")
}
