package profile_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/crawler"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/profile"
	"github.com/exiguus/fedimatch/internal/storage"
)

// fixedNow is the deterministic clock for profile tests.
func fixedNow() time.Time {
	return time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC)
}

// testLogger returns a logger that discards output.
func testLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

// testConfig returns a full config literal for profile tests.
func testConfig(handle string) config.Config {
	return config.Config{
		Handle:  handle,
		DataDir: "",
		Web: config.WebConfig{
			Port: "", RateLimitRPS: 0, RateLimitBurst: 0, BaseURL: "", TrustedProxies: nil,
		},
		Crawl: config.CrawlConfig{
			MaxInstancesPerRun: 1, MaxUsersPerInstance: 10, Delay: 0, Jitter: 0,
			BetweenInstances: 0, RequestBudget: 50, RecrawlInterval: 168 * time.Hour, CacheTTL: 0, MaxDeniedPerHost: 0,
			StatusesPerUser: 5, ConnectionsPerUser: 5, MaxStoredPeers: 50,
			SkipBots: true, FetchConnections: true, Timeout: 5 * time.Second,
			UserAgent: "fedimatch/0.2 (test)", StubTTL: 0, MaxConcurrentInstances: 0,
			NetworkRetries: 0, RetryBackoff: 0,
			OwnDomain: "", IgnoreRobotsOwnInstance: false, InstanceBlacklist: nil,
		},
		Profile: config.ProfileConfig{
			StatusesLimit: 10, ConnectionsLimit: 10, MaxInterests: 25, CreateStubs: true,
		},
		Match: config.MatchConfig{
			Languages: nil, MinScore: 0, TopN: 0, HighlightMinScore: 0,
		},
		Text:     config.TextConfig{ExtraStopwords: nil, DictDir: ""},
		Telegram: config.TelegramConfig{Token: "", ChatID: "", AlertOnFailure: false},
	}
}

// fakeOwnInstance returns a handler simulating the owner's instance.
func fakeOwnInstance(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/robots.txt", func(writer http.ResponseWriter, req *http.Request) {
		_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
	})
	mux.HandleFunc("/api/v1/accounts/lookup", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"id": "1", "username": "me", "acct": "me", "url": "https://example.test/@me",
			"display_name": "Me", "note": "<p>I love golang and photography</p>",
			"followers_count": 7, "following_count": 2, "statuses_count": 42,
			"bot": false, "created_at": "2020-01-01T00:00:00Z",
			"fields": []map[string]string{{"name": "Interests", "value": "golang, rust"}},
		})
	})
	mux.HandleFunc("/api/v1/accounts/1/statuses", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode([]map[string]any{
			{
				"id": "s1", "created_at": "2026-02-01T00:00:00Z",
				"content": "<p>shipping some golang code</p>", "language": "en",
				"tags": []map[string]string{{"name": "golang"}},
				"mentions": []map[string]string{
					{
						"id": "5", "username": "carol", "acct": "carol@mention.example",
						"url": "https://mention.example/@carol",
					},
					{"id": "1", "username": "me", "acct": "me", "url": ""},
				},
			},
			{
				"id": "s2", "created_at": "2026-02-02T00:00:00Z",
				"content": "", "language": "en",
				"reblog": map[string]any{
					"id": "r1", "created_at": "2026-02-02T00:00:00Z",
					"content": "<p>astrophotography night sky</p>", "language": "en",
					"account": map[string]any{
						"id": "9", "username": "bob", "acct": "bob@boost.example",
						"url": "https://boost.example/@bob", "display_name": "Bob",
					},
					"tags": []map[string]string{{"name": "space"}},
				},
			},
		})
	})
	mux.HandleFunc("/api/v1/accounts/1/following", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode([]map[string]any{
			{
				"id": "2", "username": "alice", "acct": "alice@remote.example",
				"url": "https://remote.example/@alice", "display_name": "Alice",
				"note": "<p>photography and linux</p>", "followers_count": 1,
				"following_count": 1, "statuses_count": 1, "bot": false,
				"created_at": "2020-01-01T00:00:00Z", "fields": []any{},
			},
		})
	})
	mux.HandleFunc("/api/v1/accounts/1/followers", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode([]map[string]any{
			{
				"id": "3", "username": "fan", "acct": "fan", "url": "",
				"display_name": "Fan", "note": "", "followers_count": 1,
				"following_count": 1, "statuses_count": 1, "bot": false,
				"created_at": "2020-01-01T00:00:00Z", "fields": []any{},
			},
		})
	})
	return httptest.NewServer(mux)
}

func TestProfileRun(t *testing.T) {
	t.Parallel()
	server := fakeOwnInstance(t)
	defer server.Close()
	domain := strings.TrimPrefix(server.URL, "http://")

	store := storage.NewWithClock(t.TempDir(), fixedNow)
	cfg := testConfig("@me@" + domain)
	client := crawler.NewClientWithScheme(cfg.Crawl, testLogger(), "http")
	builder := profile.NewBuilderWithClient(cfg, store, testLogger(), client, fixedNow)

	if err := builder.Run(context.Background()); err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	owner, _, err := store.LoadMe()
	if err != nil {
		t.Fatalf("LoadMe failed: %v", err)
	}
	if owner == nil {
		t.Fatalf("me.md not written")
	}
	if owner.Handle != "@me@"+domain || owner.Instance != domain {
		t.Errorf("unexpected owner identity: %+v", owner)
	}
	if owner.FollowingCount != 2 || owner.FollowersCount != 7 {
		t.Errorf("unexpected counts: %+v", owner)
	}
	if len(owner.Keywords) == 0 {
		t.Errorf("expected profile interests")
	}
	assertInterest(t, owner.Keywords, "golang")
	assertInterest(t, owner.Keywords, "photography")
	if len(owner.ContentKeywords) == 0 {
		t.Errorf("expected content interests")
	}
	if len(owner.Following) != 1 || owner.Following[0] != "alice@remote.example" {
		t.Errorf("unexpected following list: %v", owner.Following)
	}
	if len(owner.Followers) != 1 || owner.Followers[0] != "fan@"+domain {
		t.Errorf("unexpected followers list: %v", owner.Followers)
	}
	assertStatusDiscovery(t, store, owner)

	// Stubs must exist for the follow and its home instance.
	stub, _, err := store.LoadUser("alice@remote.example")
	if err != nil {
		t.Fatalf("LoadUser stub failed: %v", err)
	}
	if stub == nil || !stub.Stub {
		t.Errorf("expected stub for alice@remote.example")
	}
	inst, _, err := store.LoadInstance("remote.example")
	if err != nil {
		t.Fatalf("LoadInstance stub failed: %v", err)
	}
	if inst == nil || inst.CrawlStatus != model.StatusDiscovered {
		t.Errorf("expected discovered instance stub for remote.example")
	}
}

// assertStatusDiscovery checks the toot-based discovery: boost authors and
// mentioned accounts are extracted from statuses (self-mentions excluded),
// boosted content feeds the interests, and stubs carry their sources.
func assertStatusDiscovery(t *testing.T, store *storage.Store, owner *model.Me) {
	t.Helper()
	if len(owner.Boosted) != 1 || owner.Boosted[0] != "bob@boost.example" {
		t.Errorf("unexpected boosted list: %v", owner.Boosted)
	}
	if len(owner.Mentioned) != 1 || owner.Mentioned[0] != "carol@mention.example" {
		t.Errorf("unexpected mentioned list: %v", owner.Mentioned)
	}
	// Own and boosted status tags are collected as content hashtags.
	if len(owner.Hashtags) != 2 || owner.Hashtags[0] != "golang" || owner.Hashtags[1] != "space" {
		t.Errorf("unexpected hashtags: %v", owner.Hashtags)
	}
	assertInterest(t, owner.ContentKeywords, "astrophotography")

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
	for _, domain := range []string{"boost.example", "mention.example"} {
		stubInst, _, lerr := store.LoadInstance(domain)
		if lerr != nil {
			t.Fatalf("LoadInstance stub failed: %v", lerr)
		}
		if stubInst == nil || stubInst.CrawlStatus != model.StatusDiscovered {
			t.Errorf("expected discovered instance stub for %s", domain)
		}
	}
}

func TestProfileRunInvalidHandle(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	cfg := testConfig("not-a-handle")
	builder := profile.NewBuilderWithClient(cfg, store, testLogger(), nil, fixedNow)
	if err := builder.Run(context.Background()); err == nil {
		t.Fatalf("expected error for invalid handle")
	}
}

// assertInterest checks that the interest list contains the term.
func assertInterest(t *testing.T, interests []model.Keyword, term string) {
	t.Helper()
	for _, keyword := range interests {
		if keyword.Term == term {
			return
		}
	}
	t.Errorf("expected interest %q in %v", term, interests)
}
