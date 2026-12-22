package crawler_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/crawler"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
)

// fixedNow is the deterministic clock for crawler tests.
func fixedNow() time.Time {
	return time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC)
}

// testLogger returns a logger that discards output.
func testLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

// testFullConfig returns a full config literal for crawler tests.
func testFullConfig() config.Config {
	return config.Config{
		Handle:  "",
		DataDir: "",
		Web: config.WebConfig{
			Port: "", RateLimitRPS: 0, RateLimitBurst: 0, BaseURL: "", TrustedProxies: nil,
		},
		Crawl: testCrawlConfig(),
		Profile: config.ProfileConfig{
			StatusesLimit: 0, ConnectionsLimit: 0, MaxInterests: 0, CreateStubs: false,
		},
		Match: config.MatchConfig{
			Languages: nil, MinScore: 0, TopN: 0, HighlightMinScore: 0,
		},
		Text:     config.TextConfig{ExtraStopwords: nil, DictDir: ""},
		Telegram: config.TelegramConfig{Token: "", ChatID: "", AlertOnFailure: false},
	}
}

// fakeMastodon returns a handler simulating a Mastodon instance. The robots
// body can be customized (empty means allow all).
func fakeMastodon(t *testing.T, robotsBody string) *httptest.Server {
	t.Helper()
	return fakeMastodonWithHooks(t, robotsBody, nil)
}

// fakeHooks counts and controls selected fake server endpoints in tests.
type fakeHooks struct {
	avatarHits *atomic.Int32
	avatarCode *atomic.Int32
}

// fakeMastodonWithHooks is fakeMastodon with optional endpoint hooks.
func fakeMastodonWithHooks(t *testing.T, robotsBody string, hooks *fakeHooks) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/robots.txt", func(writer http.ResponseWriter, req *http.Request) {
		body := robotsBody
		if body == "" {
			body = "User-agent: *\nAllow: /\n"
		}
		_, _ = writer.Write([]byte(body))
	})
	mux.HandleFunc("/api/v2/instance", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode(map[string]string{
			"domain": "test", "title": "Test Instance", "version": "4.3.0",
			"description": "<p>A test instance</p>",
		})
	})
	mux.HandleFunc("/api/v1/instance/peers", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode([]string{"peer1.example", "peer2.example"})
	})
	mux.HandleFunc("/api/v1/directory", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode([]map[string]any{
			{
				"id": "1", "username": "alice", "acct": "alice", "url": "",
				"avatar":       "http://" + req.Host + "/avatar.png",
				"display_name": "Alice", "note": "<p>go and photography</p>",
				"followers_count": 10, "following_count": 5, "statuses_count": 100,
				"bot": false, "created_at": "2020-01-01T00:00:00Z", "fields": []any{},
			},
			{
				"id": "2", "username": "botty", "acct": "botty", "url": "",
				"display_name": "Botty", "note": "", "followers_count": 0,
				"following_count": 0, "statuses_count": 1, "bot": true,
				"created_at": "2020-01-01T00:00:00Z", "fields": []any{},
			},
		})
	})
	mux.HandleFunc("/api/v1/accounts/1/statuses", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode([]map[string]any{
			{
				"id": "s1", "created_at": "2026-02-01T00:00:00Z",
				"content": "<p>hello world</p>", "language": "en",
				"tags": []map[string]string{{"name": "golang"}},
				"mentions": []map[string]string{
					{
						"id": "7", "username": "carol", "acct": "carol@mention.example",
						"url": "https://mention.example/@carol",
					},
				},
			},
			{
				"id": "s2", "created_at": "2026-02-02T00:00:00Z",
				"content": "", "language": "en",
				"reblog": map[string]any{
					"id": "r1", "created_at": "2026-02-02T00:00:00Z",
					"content": "<p>boosted post</p>", "language": "en",
					"account": map[string]any{
						"id": "9", "username": "bob", "acct": "bob@boost.example",
						"url": "https://boost.example/@bob", "display_name": "Bob",
					},
					"tags": []map[string]string{},
				},
			},
		})
	})
	mux.HandleFunc("/api/v1/accounts/1/following", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode([]map[string]any{
			{
				"id": "3", "username": "friend", "acct": "friend@remote.example",
				"url": "https://remote.example/@friend", "display_name": "Friend",
				"note": "", "followers_count": 1, "following_count": 1,
				"statuses_count": 1, "bot": false, "created_at": "2020-01-01T00:00:00Z",
				"fields": []any{},
			},
		})
	})
	mux.HandleFunc("/api/v1/accounts/1/followers", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode([]any{})
	})
	mux.HandleFunc("/avatar.png", func(writer http.ResponseWriter, req *http.Request) {
		if hooks != nil {
			hooks.avatarHits.Add(1)
			if code := hooks.avatarCode.Load(); code != 0 && code != http.StatusOK {
				writer.WriteHeader(int(code))
				return
			}
		}
		writer.Header().Set("Content-Type", "image/png")
		_, _ = writer.Write([]byte("fake-png-bytes"))
	})
	return httptest.NewServer(mux)
}

// setupCrawlStore creates a store whose owner lives on the fake server domain.
func setupCrawlStore(t *testing.T, domain string) *storage.Store {
	t.Helper()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	owner := &model.Me{
		Type:            model.TypeMe,
		Handle:          "@me@" + domain,
		Username:        "me",
		Instance:        domain,
		URL:             "https://" + domain + "/@me",
		DisplayName:     "Me",
		Bio:             "my bio",
		Updated:         "2026-02-05T12:00:00Z",
		FollowingCount:  0,
		FollowersCount:  0,
		Keywords:        nil,
		ContentKeywords: nil,
		ProfileTags:     nil,
		Following:       nil,
		Followers:       nil,
		Boosted:         nil,
		Mentioned:       nil,
		Hashtags:        nil,
	}
	if err := store.SaveMe(owner, "# Me\n"); err != nil {
		t.Fatalf("SaveMe failed: %v", err)
	}
	return store
}

// runCrawl sets up a fake instance and runs one crawl, returning the store,
// report and domain for assertions.
func runCrawl(t *testing.T) (*storage.Store, crawler.Report, string) {
	t.Helper()
	server := fakeMastodon(t, "")
	t.Cleanup(server.Close)
	domain := strings.TrimPrefix(server.URL, "http://")

	store := setupCrawlStore(t, domain)
	cfg := testFullConfig()
	client := crawler.NewClientWithScheme(cfg.Crawl, testLogger(), "http")
	runner := crawler.NewRunnerWithClient(cfg, store, testLogger(), client, fixedNow)

	report, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	return store, report, domain
}

func TestCrawlRunReport(t *testing.T) {
	t.Parallel()
	_, report, _ := runCrawl(t)
	if report.InstancesVisited != 1 {
		t.Errorf("expected 1 instance visited, got %d", report.InstancesVisited)
	}
	if report.UsersSeen != 2 {
		t.Errorf("expected 2 users seen, got %d", report.UsersSeen)
	}
	if report.ProfilesWritten != 1 {
		t.Errorf("expected 1 profile written (bot skipped), got %d", report.ProfilesWritten)
	}
	if report.StubsCreated != 8 {
		t.Errorf("expected 8 stubs (2 peers + 2 connection + 2 boost + 2 mention), got %d", report.StubsCreated)
	}
}

func TestCrawlRunInstanceProfile(t *testing.T) {
	t.Parallel()
	store, _, domain := runCrawl(t)
	inst, _, err := store.LoadInstance(domain)
	if err != nil {
		t.Fatalf("LoadInstance failed: %v", err)
	}
	if inst == nil {
		t.Fatalf("instance profile not written")
	}
	if inst.CrawlStatus != model.StatusOK || !inst.RobotsAllowed || !inst.DirectoryEnabled {
		t.Errorf("unexpected instance status: %+v", inst)
	}
	if inst.Software != "mastodon" || inst.PeersCount != 2 {
		t.Errorf("unexpected instance info: %+v", inst)
	}
	if inst.UsersFound != 1 || inst.ProfilesCreated != 1 {
		t.Errorf("unexpected counts: users=%d profiles=%d", inst.UsersFound, inst.ProfilesCreated)
	}
	assertLink(t, inst, "peer1.example", model.ViaPeers)
	assertLink(t, inst, "remote.example", model.ViaConnection)
	assertLink(t, inst, "boost.example", model.ViaStatus)
	assertLink(t, inst, "mention.example", model.ViaStatus)
}

func TestCrawlRunUserProfile(t *testing.T) {
	t.Parallel()
	store, _, domain := runCrawl(t)
	alice, _, err := store.LoadUser("alice@" + domain)
	if err != nil {
		t.Fatalf("LoadUser failed: %v", err)
	}
	if alice == nil || alice.Stub {
		t.Fatalf("expected full profile for alice, got %+v", alice)
	}
	if !containsString(alice.Hashtags, "golang") || !containsString(alice.Languages, "en") {
		t.Errorf("expected hashtag go and language en, got %v %v", alice.Hashtags, alice.Languages)
	}
	if len(alice.Keywords) == 0 {
		t.Errorf("expected keywords for alice")
	}
	if len(alice.ContentKeywords) == 0 {
		t.Errorf("expected content keywords for alice (own and boosted toots)")
	}
	if !containsString(alice.Following, "friend@remote.example") {
		t.Errorf("expected following connection, got %v", alice.Following)
	}
}

func TestCrawlRunStubs(t *testing.T) {
	t.Parallel()
	store, _, _ := runCrawl(t)
	friend, _, err := store.LoadUser("friend@remote.example")
	if err != nil {
		t.Fatalf("LoadUser friend failed: %v", err)
	}
	if friend == nil || !friend.Stub {
		t.Errorf("expected stub for friend@remote.example, got %+v", friend)
	}
	peer, _, err := store.LoadInstance("peer1.example")
	if err != nil {
		t.Fatalf("LoadInstance peer failed: %v", err)
	}
	if peer == nil || peer.CrawlStatus != model.StatusDiscovered {
		t.Errorf("expected discovered stub for peer1.example, got %+v", peer)
	}
	boostStub, _, err := store.LoadUser("bob@boost.example")
	if err != nil {
		t.Fatalf("LoadUser boost stub failed: %v", err)
	}
	if boostStub == nil || boostStub.Source != model.SourceBoost {
		t.Errorf("expected boost stub for bob@boost.example, got %+v", boostStub)
	}
	mentionStub, _, err := store.LoadUser("carol@mention.example")
	if err != nil {
		t.Fatalf("LoadUser mention stub failed: %v", err)
	}
	if mentionStub == nil || mentionStub.Source != model.SourceMention {
		t.Errorf("expected mention stub for carol@mention.example, got %+v", mentionStub)
	}
}

func TestCrawlRunRecrawlFilter(t *testing.T) {
	t.Parallel()
	server := fakeMastodon(t, "")
	defer server.Close()
	domain := strings.TrimPrefix(server.URL, "http://")

	store := setupCrawlStore(t, domain)
	cfg := testFullConfig()
	client := crawler.NewClientWithScheme(cfg.Crawl, testLogger(), "http")
	runner := crawler.NewRunnerWithClient(cfg, store, testLogger(), client, fixedNow)

	if _, err := runner.Run(context.Background()); err != nil {
		t.Fatalf("first Run failed: %v", err)
	}
	second, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("second Run failed: %v", err)
	}
	if second.InstancesVisited != 0 {
		t.Errorf("expected recrawl filter to skip instance, visited %d", second.InstancesVisited)
	}
}

func TestCrawlRunRobotsDenied(t *testing.T) {
	t.Parallel()
	server := fakeMastodon(t, "User-agent: *\nDisallow: /\n")
	defer server.Close()
	domain := strings.TrimPrefix(server.URL, "http://")

	store := setupCrawlStore(t, domain)
	cfg := testFullConfig()
	client := crawler.NewClientWithScheme(cfg.Crawl, testLogger(), "http")
	runner := crawler.NewRunnerWithClient(cfg, store, testLogger(), client, fixedNow)

	report, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if report.InstancesSkipped != 1 || report.InstancesVisited != 0 {
		t.Errorf("expected instance skipped, got %+v", report)
	}
	inst, _, err := store.LoadInstance(domain)
	if err != nil {
		t.Fatalf("LoadInstance failed: %v", err)
	}
	if inst == nil || inst.CrawlStatus != model.StatusRobotsDenied {
		t.Errorf("expected robots_denied status, got %+v", inst)
	}
}

func TestCrawlRunOwnInstanceRobotsException(t *testing.T) {
	t.Parallel()
	server := fakeMastodon(t, "User-agent: *\nDisallow: /\n")
	defer server.Close()
	domain := strings.TrimPrefix(server.URL, "http://")
	hostname := domain
	if idx := strings.LastIndex(domain, ":"); idx >= 0 {
		hostname = domain[:idx]
	}

	store := setupCrawlStore(t, domain)
	cfg := testFullConfig()
	cfg.Crawl.OwnDomain = hostname
	cfg.Crawl.IgnoreRobotsOwnInstance = true
	client := crawler.NewClientWithScheme(cfg.Crawl, testLogger(), "http")
	runner := crawler.NewRunnerWithClient(cfg, store, testLogger(), client, fixedNow)

	report, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if report.InstancesVisited != 1 {
		t.Errorf("expected own instance crawled despite robots.txt, got %+v", report)
	}
	inst, _, err := store.LoadInstance(domain)
	if err != nil {
		t.Fatalf("LoadInstance failed: %v", err)
	}
	if inst == nil {
		t.Fatalf("instance profile not written")
	}
	if inst.CrawlStatus == model.StatusRobotsDenied {
		t.Errorf("expected no robots_denied status for own instance, got %+v", inst)
	}
	// The true robots verdict is recorded even though the exception applies.
	if inst.RobotsAllowed {
		t.Errorf("expected RobotsAllowed=false to be recorded, got %+v", inst)
	}
}

func TestBuildQueuePrioritizesOwnerNetwork(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	owner := &model.Me{
		Type:            model.TypeMe,
		Handle:          "@me@home.example",
		Username:        "me",
		Instance:        "home.example",
		URL:             "https://home.example/@me",
		DisplayName:     "Me",
		Bio:             "",
		Updated:         "2026-02-05T12:00:00Z",
		FollowingCount:  0,
		FollowersCount:  0,
		Keywords:        nil,
		ContentKeywords: nil,
		ProfileTags:     nil,
		Following:       nil,
		Followers:       nil,
		Boosted:         []string{"bob@boost.example"},
		Mentioned:       []string{"carol@mention.example"},
		Hashtags:        nil,
	}
	if err := store.SaveMe(owner, "# Me\n"); err != nil {
		t.Fatalf("SaveMe failed: %v", err)
	}
	peer := &model.Instance{
		Type:             model.TypeInstance,
		Domain:           "peer.example",
		URL:              "https://peer.example",
		Software:         "",
		Version:          "",
		Title:            "",
		Description:      "",
		UsersFound:       0,
		ProfilesCreated:  0,
		PeersCount:       0,
		LinkedInstances:  []model.Link{{Domain: "linked.example", Via: model.ViaPeers, Count: 1}},
		FirstSeen:        "",
		LastCrawled:      "",
		CrawlStatus:      model.StatusDiscovered,
		RobotsAllowed:    false,
		DirectoryEnabled: false,
		Notes:            "",
	}
	if err := store.SaveInstance(peer, "# peer\n"); err != nil {
		t.Fatalf("SaveInstance failed: %v", err)
	}

	cfg := testFullConfig()
	cfg.Crawl.MaxInstancesPerRun = 10
	client := crawler.NewClientWithScheme(cfg.Crawl, testLogger(), "http")
	runner := crawler.NewRunnerWithClient(cfg, store, testLogger(), client, fixedNow)

	domains, err := crawler.BuildQueueForTest(runner)
	if err != nil {
		t.Fatalf("BuildQueueForTest failed: %v", err)
	}
	// Owner network (own instance + boost/mention homes) outranks
	// peer-discovered instances; ties break by domain name.
	expected := []string{
		"boost.example", "home.example", "mention.example",
		"linked.example", "peer.example",
	}
	if !slices.Equal(domains, expected) {
		t.Errorf("unexpected queue order:\n got %v\nwant %v", domains, expected)
	}
}

// assertLink checks that the instance has a link to domain via the given via.
func assertLink(t *testing.T, inst *model.Instance, domain, via string) {
	t.Helper()
	for _, link := range inst.LinkedInstances {
		if link.Domain == domain && link.Via == via {
			return
		}
	}
	t.Errorf("expected link to %s via %s, got %+v", domain, via, inst.LinkedInstances)
}

// containsString reports whether the slice contains the value.
func containsString(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func TestCrawlRunUserAvatar(t *testing.T) {
	t.Parallel()
	store, _, domain := runCrawl(t)
	alice, _, err := store.LoadUser("alice@" + domain)
	if err != nil {
		t.Fatalf("LoadUser failed: %v", err)
	}
	if alice == nil {
		t.Fatalf("expected profile for alice")
	}
	expected := storage.SanitizeName(alice.Acct) + ".png"
	if alice.Avatar != expected {
		t.Errorf("expected avatar %q, got %q", expected, alice.Avatar)
	}
	data, rerr := os.ReadFile(filepath.Join(store.AvatarsDir(), expected))
	if rerr != nil {
		t.Fatalf("read avatar file: %v", rerr)
	}
	if string(data) != "fake-png-bytes" {
		t.Errorf("unexpected avatar content: %q", data)
	}
}

// avatarCacheSetup builds a counted fake server, a store and a run function
// with a mutable clock and the given cache TTL.
func avatarCacheSetup(
	t *testing.T,
	ttl time.Duration,
) (*atomic.Int32, *atomic.Int32, *storage.Store, *time.Time, func(), string) {
	t.Helper()
	hits := &atomic.Int32{}
	code := &atomic.Int32{}
	server := fakeMastodonWithHooks(t, "", &fakeHooks{avatarHits: hits, avatarCode: code})
	domain := strings.TrimPrefix(server.URL, "http://")
	store := setupCrawlStore(t, domain)
	cfg := testFullConfig()
	cfg.Crawl.CacheTTL = ttl
	// The queue prioritizes never-crawled discovery stubs; raise the caps so
	// the recrawl of the fake instance is reached in later runs.
	cfg.Crawl.MaxInstancesPerRun = 10
	cfg.Crawl.RequestBudget = 100
	now := fixedNow()
	run := func() {
		client := crawler.NewClientWithScheme(cfg.Crawl, testLogger(), "http")
		runner := crawler.NewRunnerWithClient(cfg, store, testLogger(), client, func() time.Time { return now })
		if _, err := runner.Run(context.Background()); err != nil {
			t.Fatalf("Run failed: %v", err)
		}
	}
	return hits, code, store, &now, run, domain
}

func loadAlice(t *testing.T, store *storage.Store, domain string) *model.User {
	t.Helper()
	alice, _, err := store.LoadUser("alice@" + domain)
	if err != nil || alice == nil {
		t.Fatalf("LoadUser failed: %v", err)
	}
	return alice
}

func TestCrawlAvatarCacheFresh(t *testing.T) {
	t.Parallel()
	hits, _, store, now, run, domain := avatarCacheSetup(t, 672*time.Hour)
	run()
	if hits.Load() != 1 {
		t.Fatalf("expected 1 avatar fetch, got %d", hits.Load())
	}
	alice := loadAlice(t, store, domain)
	if alice.AvatarFetchedAt != fixedNow().UTC().Format(time.RFC3339) {
		t.Errorf("expected fetch timestamp recorded, got %q", alice.AvatarFetchedAt)
	}

	// Advance past the recrawl interval (168h) but within the cache TTL:
	// the user is recrawled, the avatar is not refetched.
	*now = now.Add(200 * time.Hour)
	run()
	if hits.Load() != 1 {
		t.Errorf("expected fresh avatar cache to avoid refetch, got %d hits", hits.Load())
	}
	alice = loadAlice(t, store, domain)
	if alice.AvatarFetchedAt != fixedNow().UTC().Format(time.RFC3339) {
		t.Errorf("expected fetch timestamp unchanged, got %q", alice.AvatarFetchedAt)
	}
}

func TestCrawlAvatarCacheExpiry(t *testing.T) {
	t.Parallel()
	hits, _, store, now, run, domain := avatarCacheSetup(t, 672*time.Hour)
	run()
	*now = now.Add(700 * time.Hour)
	run()
	if hits.Load() != 2 {
		t.Errorf("expected refetch after TTL, got %d hits", hits.Load())
	}
	alice := loadAlice(t, store, domain)
	want := fixedNow().Add(700 * time.Hour).UTC().Format(time.RFC3339)
	if alice.AvatarFetchedAt != want {
		t.Errorf("expected refreshed fetch timestamp %q, got %q", want, alice.AvatarFetchedAt)
	}
}

func TestCrawlAvatarCacheFailureKeepsCached(t *testing.T) {
	t.Parallel()
	hits, code, store, now, run, domain := avatarCacheSetup(t, 672*time.Hour)
	run()
	*now = now.Add(700 * time.Hour)
	code.Store(http.StatusInternalServerError)
	run() // avatar failure must not abort the crawl
	if hits.Load() != 2 {
		t.Errorf("expected exactly one refresh attempt, got %d hits", hits.Load())
	}
	alice := loadAlice(t, store, domain)
	if alice.Avatar == "" {
		t.Errorf("expected cached avatar to be kept")
	}
	if alice.AvatarFetchedAt != fixedNow().UTC().Format(time.RFC3339) {
		t.Errorf("expected old fetch timestamp kept, got %q", alice.AvatarFetchedAt)
	}
	data, err := os.ReadFile(filepath.Join(store.AvatarsDir(), alice.Avatar))
	if err != nil {
		t.Fatalf("read cached avatar: %v", err)
	}
	if string(data) != "fake-png-bytes" {
		t.Errorf("expected cached avatar content kept, got %q", data)
	}
}

func TestCrawlDeniedHostSkipped(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		hits.Add(1)
		if req.URL.Path == "/robots.txt" {
			_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		writer.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	domain := strings.TrimPrefix(server.URL, "http://")
	store := setupCrawlStore(t, domain)
	cfg := testFullConfig()
	cfg.Crawl.MaxDeniedPerHost = 2

	client := crawler.NewClientWithScheme(cfg.Crawl, testLogger(), "http")
	runner := crawler.NewRunnerWithClient(cfg, store, testLogger(), client, fixedNow)
	report, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if report.InstancesSkipped != 1 || report.InstancesVisited != 0 || report.ProfilesWritten != 0 {
		t.Errorf("expected the instance to be skipped, got %+v", report)
	}
	// robots.txt + two instance-info attempts; everything else fast-fails.
	if hits.Load() != 3 {
		t.Errorf("expected 3 server hits, got %d", hits.Load())
	}
	inst, _, loadErr := store.LoadInstance(domain)
	if loadErr != nil || inst == nil {
		t.Fatalf("LoadInstance failed: %v", loadErr)
	}
	if inst.CrawlStatus != model.StatusError {
		t.Errorf("expected status error, got %q", inst.CrawlStatus)
	}
	if !strings.Contains(inst.Notes, "too many access denied") {
		t.Errorf("expected denied note, got %q", inst.Notes)
	}
}

func TestCrawlPrunesExpiredStubs(t *testing.T) {
	t.Parallel()
	server := fakeMastodon(t, "")
	domain := strings.TrimPrefix(server.URL, "http://")
	store := setupCrawlStore(t, domain)

	// An expired user stub and an expired instance stub must be deleted
	// before the queue is built; the crawled instance stays.
	userStub, _, err := store.EnsureUserStub("old@example.com", model.ViaStatus)
	if err != nil {
		t.Fatalf("EnsureUserStub failed: %v", err)
	}
	userStub.FirstSeen = "2025-12-01T00:00:00Z"
	if serr := store.SaveUser(userStub, "# old\n"); serr != nil {
		t.Fatalf("SaveUser failed: %v", serr)
	}
	instStub, _, err := store.EnsureInstanceStub("old.example", model.ViaPeers)
	if err != nil {
		t.Fatalf("EnsureInstanceStub failed: %v", err)
	}
	instStub.FirstSeen = "2025-12-01T00:00:00Z"
	if serr := store.SaveInstance(instStub, "# old\n"); serr != nil {
		t.Fatalf("SaveInstance failed: %v", serr)
	}

	cfg := testFullConfig()
	cfg.Crawl.StubTTL = 30 * 24 * time.Hour
	client := crawler.NewClientWithScheme(cfg.Crawl, testLogger(), "http")
	runner := crawler.NewRunnerWithClient(cfg, store, testLogger(), client, fixedNow)
	if _, rerr := runner.Run(context.Background()); rerr != nil {
		t.Fatalf("Run failed: %v", rerr)
	}

	if user, _, lerr := store.LoadUser("old@example.com"); lerr != nil || user != nil {
		t.Errorf("expected expired user stub pruned, got user=%v err=%v", user, lerr)
	}
	if inst, _, lerr := store.LoadInstance("old.example"); lerr != nil || inst != nil {
		t.Errorf("expected expired instance stub pruned, got inst=%v err=%v", inst, lerr)
	}
	if inst, _, lerr := store.LoadInstance(domain); lerr != nil || inst == nil {
		t.Errorf("expected crawled instance kept, got inst=%v err=%v", inst, lerr)
	}
}

func TestCrawlConcurrentInstances(t *testing.T) {
	t.Parallel()
	domains := make([]string, 0, 3)
	for range 3 {
		server := fakeMastodon(t, "")
		domains = append(domains, strings.TrimPrefix(server.URL, "http://"))
	}
	store := setupCrawlStore(t, domains[0])
	for _, domain := range domains[1:] {
		if _, _, err := store.EnsureInstanceStub(domain, model.ViaPeers); err != nil {
			t.Fatalf("EnsureInstanceStub failed: %v", err)
		}
	}
	cfg := testFullConfig()
	cfg.Crawl.MaxInstancesPerRun = 10
	cfg.Crawl.MaxConcurrentInstances = 3
	cfg.Crawl.RequestBudget = 500
	client := crawler.NewClientWithScheme(cfg.Crawl, testLogger(), "http")
	runner := crawler.NewRunnerWithClient(cfg, store, testLogger(), client, fixedNow)
	report, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if report.InstancesVisited != 3 {
		t.Errorf("expected 3 instances visited concurrently, got %+v", report)
	}
	for _, domain := range domains {
		inst, _, lerr := store.LoadInstance(domain)
		if lerr != nil || inst == nil {
			t.Fatalf("LoadInstance(%s) failed: %v", domain, lerr)
		}
		if inst.CrawlStatus != model.StatusOK {
			t.Errorf("expected %s crawled ok, got status %q notes %q", domain, inst.CrawlStatus, inst.Notes)
		}
	}
}

func TestCrawlContinuesAfterRateLimit(t *testing.T) {
	t.Parallel()
	// Instance A answers every API request with HTTP 429; instance B is a
	// healthy fake Mastodon. The run must skip A (backing its host off for
	// the rest of the run) but still crawl B — a 429 must not abort the run.
	var hitsA atomic.Int32
	serverA := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		hitsA.Add(1)
		if req.URL.Path == "/robots.txt" {
			_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		writer.WriteHeader(http.StatusTooManyRequests)
	}))
	defer serverA.Close()
	domainA := strings.TrimPrefix(serverA.URL, "http://")

	serverB := fakeMastodon(t, "")
	defer serverB.Close()
	domainB := strings.TrimPrefix(serverB.URL, "http://")

	store := setupCrawlStore(t, domainB)
	if _, _, err := store.EnsureInstanceStub(domainA, model.ViaPeers); err != nil {
		t.Fatalf("EnsureInstanceStub failed: %v", err)
	}

	cfg := testFullConfig()
	cfg.Crawl.MaxInstancesPerRun = 10
	cfg.Crawl.MaxConcurrentInstances = 1
	cfg.Crawl.RequestBudget = 500
	client := crawler.NewClientWithScheme(cfg.Crawl, testLogger(), "http")
	runner := crawler.NewRunnerWithClient(cfg, store, testLogger(), client, fixedNow)
	report, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("Run must not abort on HTTP 429: %v", err)
	}
	if report.InstancesVisited != 1 || report.InstancesSkipped != 1 {
		t.Errorf("expected 1 visited (B) and 1 skipped (A), got %+v", report)
	}
	// A: robots.txt + one API attempt; all further requests fast-failed.
	if hitsA.Load() != 2 {
		t.Errorf("expected 2 hits on the rate-limited host, got %d", hitsA.Load())
	}
	instB, _, lerr := store.LoadInstance(domainB)
	if lerr != nil || instB == nil || instB.CrawlStatus != model.StatusOK {
		t.Errorf("expected instance B crawled ok, got %+v err %v", instB, lerr)
	}
}
