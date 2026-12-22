package matching_test

import (
	"log/slog"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/matching"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
)

const (
	testMinScore = 0.1
	testTopN     = 20
)

// fixedNow is the deterministic clock used in tests.
func fixedNow() time.Time {
	return time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC)
}

// testConfig returns a full config literal (exhaustruct) with test match settings.
func testConfig() config.Config {
	return config.Config{
		Handle:  "",
		DataDir: "",
		Web: config.WebConfig{
			Port: "", RateLimitRPS: 0, RateLimitBurst: 0, BaseURL: "", TrustedProxies: nil,
		},
		Crawl: config.CrawlConfig{
			MaxInstancesPerRun: 0, MaxUsersPerInstance: 0, Delay: 0, Jitter: 0,
			BetweenInstances: 0, RequestBudget: 0, RecrawlInterval: 0, CacheTTL: 0, StatusesPerUser: 0,
			ConnectionsPerUser: 0, MaxStoredPeers: 0, SkipBots: false, FetchConnections: false,
			Timeout: 0, UserAgent: "", StubTTL: 0, MaxConcurrentInstances: 0,
			NetworkRetries: 0, RetryBackoff: 0,
			OwnDomain: "", IgnoreRobotsOwnInstance: false, InstanceBlacklist: nil, MaxDeniedPerHost: 0,
		},
		Profile: config.ProfileConfig{
			StatusesLimit: 0, ConnectionsLimit: 0, MaxInterests: 0, CreateStubs: false,
		},
		Match: config.MatchConfig{
			Languages: []string{"en", "de"}, MinScore: testMinScore, TopN: testTopN,
			HighlightMinScore: 0,
		},
		Text:     config.TextConfig{ExtraStopwords: nil, DictDir: ""},
		Telegram: config.TelegramConfig{Token: "", ChatID: "", AlertOnFailure: false},
	}
}

// testUser returns a user with all fields initialized (exhaustruct).
func testUser(acct string) model.User {
	return model.User{
		Type:            model.TypeUser,
		Acct:            acct,
		Username:        model.UsernameOf(acct),
		Instance:        model.DomainOf(acct, ""),
		URL:             model.ProfileURL(acct),
		Avatar:          "",
		AvatarFetchedAt: "",
		DisplayName:     "Test User",
		Bio:             "go and photography",
		Fields:          nil,
		Hashtags:        []string{"go"},
		Keywords:        []model.Keyword{{Term: "go", Weight: 0.9}, {Term: "photography", Weight: 0.7}},
		ContentKeywords: []model.Keyword{
			{Term: "go", Weight: 0.6},
			{Term: "photography", Weight: 0.4},
		},
		ProfileTags:    []string{"photography"},
		FollowersCount: 100,
		FollowingCount: 50,
		StatusesCount:  300,
		Bot:            false,
		CreatedAt:      "2020-01-01T00:00:00Z",
		LastStatusAt:   "2026-02-01T00:00:00Z",
		LastCrawled:    "2026-02-05T12:00:00Z",
		FirstSeen:      "2026-02-05T12:00:00Z",
		FirstMatched:   "",
		Stub:           false,
		Source:         model.SourceDirectory,
		Following:      []string{"alice@mas.example"},
		Followers:      nil,
		Languages:      []string{"en"},
	}
}

// testOwner returns the owner profile used in tests.
func testOwner() model.Me {
	return model.Me{
		Type:           model.TypeMe,
		Handle:         "@me@home.example",
		Username:       "me",
		Instance:       "home.example",
		URL:            "https://home.example/@me",
		DisplayName:    "Me",
		Bio:            "my bio",
		Updated:        "2026-02-05T12:00:00Z",
		FollowingCount: 1,
		FollowersCount: 1,
		Keywords: []model.Keyword{
			{Term: "go", Weight: 1.0},
			{Term: "photography", Weight: 0.8},
		},
		ContentKeywords: []model.Keyword{
			{Term: "go", Weight: 0.5},
		},
		ProfileTags: []string{"photography"},
		Following:   []string{"alice@mas.example"},
		Followers:   []string{"fan@mas.example"},
		Boosted:     nil,
		Mentioned:   nil,
		Hashtags:    []string{"go"},
	}
}

// setupStore creates a store with the owner profile and the given users.
func setupStore(t *testing.T, users ...model.User) *storage.Store {
	t.Helper()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	owner := testOwner()
	if err := store.SaveMe(&owner, "# Me\n"); err != nil {
		t.Fatalf("SaveMe failed: %v", err)
	}
	for idx := range users {
		if err := store.SaveUser(&users[idx], "# User\n"); err != nil {
			t.Fatalf("SaveUser failed: %v", err)
		}
	}
	return store
}

func newTestScorer(store *storage.Store) *matching.Scorer {
	return matching.NewScorerWithClock(testConfig(), store, slog.New(slog.NewTextHandler(os.Stderr, nil)), fixedNow)
}

func TestScoreAllOrderingAndExclusions(t *testing.T) {
	t.Parallel()
	good := testUser("bob@mas.example")
	bot := testUser("botty@mas.example")
	bot.Bot = true
	stub := testUser("stubby@mas.example")
	stub.Stub = true
	followed := testUser("alice@mas.example")
	empty := testUser("empty@mas.example")
	empty.Bio = ""
	empty.Hashtags = nil
	empty.Keywords = nil
	empty.ContentKeywords = nil
	empty.ProfileTags = nil
	foreignLang := testUser("jp@mas.example")
	foreignLang.Languages = []string{"ja"}

	store := setupStore(t, good, bot, stub, followed, empty, foreignLang)
	results, err := newTestScorer(store).ScoreAll()
	if err != nil {
		t.Fatalf("ScoreAll failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 eligible results (good + language-penalized), got %d: %v", len(results), results)
	}
	if results[0].User.Acct != "bob@mas.example" {
		t.Errorf("expected bob@mas.example first, got %s", results[0].User.Acct)
	}
	if results[0].Score <= results[1].Score {
		t.Errorf("expected language-penalized score lower, got %v vs %v",
			results[0].Score, results[1].Score)
	}
	if len(results[0].Reasons) == 0 {
		t.Errorf("expected reasons for the best match")
	}
}

func TestScoreAllWithoutOwner(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	if _, err := newTestScorer(store).ScoreAll(); err == nil {
		t.Fatalf("expected error when me.md is missing")
	}
}

// loadStamp returns the persisted first-matched date and body of a user.
func loadStamp(t *testing.T, store *storage.Store, acct string) (string, string) {
	t.Helper()
	loaded, body, err := store.LoadUser(acct)
	if err != nil {
		t.Fatalf("LoadUser %s failed: %v", acct, err)
	}
	if loaded == nil {
		t.Fatalf("user %s not found", acct)
	}
	return loaded.FirstMatched, body
}

func TestScoreAllStampsFirstMatched(t *testing.T) {
	t.Parallel()
	fresh := testUser("fresh@mas.example")
	known := testUser("known@mas.example")
	known.FirstMatched = "2026-01-15T08:00:00Z"

	store := setupStore(t, fresh, known)
	results, err := newTestScorer(store).ScoreAll()
	if err != nil {
		t.Fatalf("ScoreAll failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	for _, result := range results {
		want := "2026-02-05T12:00:00Z"
		if result.User.Acct == "known@mas.example" {
			want = "2026-01-15T08:00:00Z"
		}
		if result.User.FirstMatched != want {
			t.Errorf("%s: want first-matched %q, got %q", result.User.Acct, want, result.User.FirstMatched)
		}
	}

	// The stamp is persisted to the user profile, body preserved.
	stamp, body := loadStamp(t, store, "fresh@mas.example")
	if stamp != "2026-02-05T12:00:00Z" {
		t.Errorf("expected persisted stamp 2026-02-05T12:00:00Z, got %q", stamp)
	}
	if body != "# User\n" {
		t.Errorf("expected body preserved, got %q", body)
	}
	if knownStamp, _ := loadStamp(t, store, "known@mas.example"); knownStamp != "2026-01-15T08:00:00Z" {
		t.Errorf("expected original date persisted, got %q", knownStamp)
	}

	// A second run never overwrites an existing stamp.
	if _, serr := newTestScorer(store).ScoreAll(); serr != nil {
		t.Fatalf("second ScoreAll failed: %v", serr)
	}
	if again, _ := loadStamp(t, store, "fresh@mas.example"); again != "2026-02-05T12:00:00Z" {
		t.Errorf("expected stamp unchanged on second run, got %q", again)
	}
}

func TestNextUnsentSkipsHistory(t *testing.T) {
	t.Parallel()
	first := testUser("bob@mas.example")
	second := testUser("carol@mas.example")
	second.Keywords = []model.Keyword{{Term: "go", Weight: 0.5}}
	store := setupStore(t, first, second)
	scorer := newTestScorer(store)

	results, err := scorer.ScoreAll()
	if err != nil {
		t.Fatalf("ScoreAll failed: %v", err)
	}
	next, found, err := scorer.NextUnsent(results)
	if err != nil {
		t.Fatalf("NextUnsent failed: %v", err)
	}
	if !found || next.User.Acct != "bob@mas.example" {
		t.Fatalf("expected bob@mas.example as next unsent, got %+v (found=%v)", next, found)
	}

	sent := &model.Match{
		Type: model.TypeMatch, Date: "2026-02-05", Acct: "bob@mas.example",
		Score: next.Score, Sent: true, Reasons: nil,
	}
	if serr := store.SaveMatch(sent); serr != nil {
		t.Fatalf("SaveMatch failed: %v", serr)
	}
	nextAgain, foundAgain, err := scorer.NextUnsent(results)
	if err != nil {
		t.Fatalf("NextUnsent after save failed: %v", err)
	}
	if !foundAgain || nextAgain.User.Acct != "carol@mas.example" {
		t.Fatalf("expected carol@mas.example after bob was sent, got %+v (found=%v)", nextAgain, foundAgain)
	}
}

func TestWriteLatest(t *testing.T) {
	t.Parallel()
	user := testUser("bob@mas.example")
	store := setupStore(t, user)
	scorer := newTestScorer(store)

	results, err := scorer.ScoreAll()
	if err != nil {
		t.Fatalf("ScoreAll failed: %v", err)
	}
	if werr := scorer.WriteLatest(results); werr != nil {
		t.Fatalf("WriteLatest failed: %v", werr)
	}
	data, err := os.ReadFile(store.LatestMatchesPath())
	if err != nil {
		t.Fatalf("latest.md not written: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "bob@mas.example") || !strings.Contains(content, "| # | User |") {
		t.Errorf("unexpected latest.md content:\n%s", content)
	}
	if !strings.Contains(content, "| Category | Section | Cosine | Weight | Contribution |") {
		t.Errorf("expected component detail table in latest.md:\n%s", content)
	}
	if !strings.Contains(content, "words total") || !strings.Contains(content, "hashtags total") {
		t.Errorf("expected category subtotals in latest.md:\n%s", content)
	}
}

func TestScoreAllHashtagReasons(t *testing.T) {
	t.Parallel()
	user := testUser("bob@mas.example")
	store := setupStore(t, user)
	results, err := newTestScorer(store).ScoreAll()
	if err != nil {
		t.Fatalf("ScoreAll failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	// owner and user share the hashtag #go.
	found := false
	for _, reason := range results[0].Reasons {
		if reason == "shared hashtag: #go" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected shared hashtag reason, got %v", results[0].Reasons)
	}
}

func TestScoreAllBreakdown(t *testing.T) {
	t.Parallel()
	user := testUser("bob@mas.example")
	store := setupStore(t, user)
	results, err := newTestScorer(store).ScoreAll()
	if err != nil {
		t.Fatalf("ScoreAll failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	breakdown := results[0].Breakdown
	if len(breakdown.Components) != 4 {
		t.Fatalf("expected 4 components, got %d", len(breakdown.Components))
	}
	wantWeights := []float64{0.36, 0.24, 0.24, 0.16}
	wantCategories := []string{
		model.CategoryWords, model.CategoryWords, model.CategoryHashtags, model.CategoryHashtags,
	}
	wantSections := []string{
		model.SectionProfile, model.SectionContent, model.SectionProfile, model.SectionContent,
	}
	total := 0.0
	for idx, component := range breakdown.Components {
		if component.Weight != wantWeights[idx] {
			t.Errorf("component %d: expected weight %v, got %v", idx, wantWeights[idx], component.Weight)
		}
		if component.Category != wantCategories[idx] || component.Section != wantSections[idx] {
			t.Errorf("component %d: unexpected category/section %s/%s",
				idx, component.Category, component.Section)
		}
		total += component.Contribution()
	}
	if math.Abs(total-breakdown.Similarity) > 1e-9 {
		t.Errorf("similarity %v does not match component sum %v", breakdown.Similarity, total)
	}
	if breakdown.Similarity <= 0 {
		t.Errorf("expected positive similarity for overlapping vectors")
	}
	if breakdown.CategorySubtotal(model.CategoryWords) <= 0 ||
		breakdown.CategorySubtotal(model.CategoryHashtags) <= 0 {
		t.Errorf("expected positive category subtotals: %+v", breakdown)
	}
}

func TestScoreAllWithoutVectors(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	owner := testOwner()
	owner.Keywords = nil
	owner.ContentKeywords = nil
	owner.ProfileTags = nil
	owner.Hashtags = nil
	if err := store.SaveMe(&owner, "# Me\n"); err != nil {
		t.Fatalf("SaveMe failed: %v", err)
	}
	if _, err := newTestScorer(store).ScoreAll(); err == nil {
		t.Fatalf("expected error when the owner profile has no interest vectors")
	}
}
