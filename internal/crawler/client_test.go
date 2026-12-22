package crawler_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/crawler"
	"github.com/exiguus/fedimatch/internal/storage"
)

const (
	testBudget  = 20
	testTimeout = 5 * time.Second
)

// testCrawlConfig returns a full crawl config literal for tests (exhaustruct).
func testCrawlConfig() config.CrawlConfig {
	return config.CrawlConfig{
		MaxInstancesPerRun:      1,
		MaxUsersPerInstance:     10,
		Delay:                   0,
		Jitter:                  0,
		BetweenInstances:        0,
		RequestBudget:           testBudget,
		RecrawlInterval:         168 * time.Hour,
		CacheTTL:                0,
		MaxDeniedPerHost:        3,
		StubTTL:                 0,
		MaxConcurrentInstances:  1,
		NetworkRetries:          0,
		RetryBackoff:            0,
		StatusesPerUser:         5,
		ConnectionsPerUser:      5,
		MaxStoredPeers:          50,
		SkipBots:                true,
		FetchConnections:        true,
		Timeout:                 testTimeout,
		UserAgent:               "fedimatch/0.1 (test)",
		OwnDomain:               "",
		IgnoreRobotsOwnInstance: false,
		InstanceBlacklist:       nil,
	}
}

// newTestClient returns a polite client talking HTTP to test servers.
func newTestClient(t *testing.T, mutate func(*config.CrawlConfig)) *crawler.Client {
	t.Helper()
	cfg := testCrawlConfig()
	if mutate != nil {
		mutate(&cfg)
	}
	return crawler.NewClientWithScheme(cfg, testLogger(), "http")
}

func TestClientGetJSON(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/robots.txt":
			_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
		case "/api/v1/instance":
			_ = json.NewEncoder(writer).Encode(map[string]string{"version": "4.3.0"})
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := newTestClient(t, nil)
	var target map[string]string
	if err := client.GetJSON(context.Background(), server.URL+"/api/v1/instance", &target); err != nil {
		t.Fatalf("GetJSON failed: %v", err)
	}
	if target["version"] != "4.3.0" {
		t.Errorf("unexpected response: %v", target)
	}
	if client.BudgetLeft() != testBudget-2 {
		t.Errorf("expected budget %d (robots + api), got %d", testBudget-2, client.BudgetLeft())
	}
}

func TestClientRobotsDenied(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		_, _ = writer.Write([]byte("User-agent: *\nDisallow: /\n"))
	}))
	defer server.Close()

	client := newTestClient(t, nil)
	err := client.GetJSON(context.Background(), server.URL+"/api/v1/instance", &map[string]string{})
	var denied *crawler.RobotsDeniedError
	if !errors.As(err, &denied) {
		t.Fatalf("expected RobotsDeniedError, got %v", err)
	}
}

func TestClientRobotsMissing(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/robots.txt" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(writer).Encode(map[string]string{"ok": "yes"})
	}))
	defer server.Close()

	client := newTestClient(t, nil)
	var target map[string]string
	if err := client.GetJSON(context.Background(), server.URL+"/api", &target); err != nil {
		t.Fatalf("expected missing robots.txt to allow all, got: %v", err)
	}
}

func TestClientRateLimited(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/robots.txt" {
			_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		writer.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	client := newTestClient(t, nil)
	err := client.GetJSON(context.Background(), server.URL+"/api", &map[string]string{})
	var rateErr *crawler.RateLimitedError
	if !errors.As(err, &rateErr) {
		t.Fatalf("expected RateLimitedError, got %v", err)
	}
}

func TestClientBudgetExhausted(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode(map[string]string{"ok": "yes"})
	}))
	defer server.Close()

	client := newTestClient(t, func(cfg *config.CrawlConfig) {
		cfg.RequestBudget = 2
	})
	// The first call fetches robots.txt and the API (2 requests), which
	// consumes the whole budget. The robots.txt response is not valid
	// robots syntax, so everything is allowed.
	var target map[string]string
	if err := client.GetJSON(context.Background(), server.URL+"/api", &target); err != nil {
		t.Fatalf("first request failed: %v", err)
	}
	// The second call must fail: the budget is exhausted.
	err := client.GetJSON(context.Background(), server.URL+"/api", &target)
	var budgetErr *crawler.BudgetExhaustedError
	if !errors.As(err, &budgetErr) {
		t.Fatalf("expected BudgetExhaustedError, got %v", err)
	}
}

// denyingServer returns a test server whose robots.txt disallows everything
// and counts how often robots.txt was fetched.
func denyingServer(t *testing.T, robotsFetches *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/robots.txt" {
			robotsFetches.Add(1)
			_, _ = writer.Write([]byte("User-agent: *\nDisallow: /\n"))
			return
		}
		_ = json.NewEncoder(writer).Encode(map[string]string{"ok": "yes"})
	}))
	t.Cleanup(server.Close)
	return server
}

// serverHostname extracts the hostname (without port) of a test server.
func serverHostname(t *testing.T, server *httptest.Server) string {
	t.Helper()
	hostname := strings.TrimPrefix(server.URL, "http://")
	if idx := strings.LastIndex(hostname, ":"); idx >= 0 {
		hostname = hostname[:idx]
	}
	return hostname
}

func TestClientOwnInstanceSkipsRobots(t *testing.T) {
	t.Parallel()
	var robotsFetches atomic.Int32
	server := denyingServer(t, &robotsFetches)

	client := newTestClient(t, func(cfg *config.CrawlConfig) {
		cfg.OwnDomain = serverHostname(t, server)
		cfg.IgnoreRobotsOwnInstance = true
	})
	var target map[string]string
	if err := client.GetJSON(context.Background(), server.URL+"/api", &target); err != nil {
		t.Fatalf("expected own-instance request to skip robots.txt, got: %v", err)
	}
	if target["ok"] != "yes" {
		t.Errorf("unexpected response: %v", target)
	}
	if robotsFetches.Load() != 0 {
		t.Errorf("expected robots.txt to not be fetched for own instance, got %d fetches",
			robotsFetches.Load())
	}
}

func TestClientOwnInstanceRobotsEnforcedWhenDisabled(t *testing.T) {
	t.Parallel()
	var robotsFetches atomic.Int32
	server := denyingServer(t, &robotsFetches)

	client := newTestClient(t, func(cfg *config.CrawlConfig) {
		cfg.OwnDomain = serverHostname(t, server)
		cfg.IgnoreRobotsOwnInstance = false
	})
	err := client.GetJSON(context.Background(), server.URL+"/api", &map[string]string{})
	var denied *crawler.RobotsDeniedError
	if !errors.As(err, &denied) {
		t.Fatalf("expected RobotsDeniedError when exception is disabled, got %v", err)
	}
}

func TestClientOtherInstanceRobotsStillEnforced(t *testing.T) {
	t.Parallel()
	var robotsFetches atomic.Int32
	server := denyingServer(t, &robotsFetches)

	client := newTestClient(t, func(cfg *config.CrawlConfig) {
		cfg.OwnDomain = "some-other-instance.example"
		cfg.IgnoreRobotsOwnInstance = true
	})
	err := client.GetJSON(context.Background(), server.URL+"/api", &map[string]string{})
	var denied *crawler.RobotsDeniedError
	if !errors.As(err, &denied) {
		t.Fatalf("expected RobotsDeniedError for other instances, got %v", err)
	}
}

func TestClientGetImage(t *testing.T) {
	t.Parallel()
	var gotAccept string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/robots.txt":
			_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
		case "/avatar.png":
			gotAccept = req.Header.Get("Accept")
			writer.Header().Set("Content-Type", "image/png")
			_, _ = writer.Write([]byte("png-bytes"))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := newTestClient(t, nil)
	body, contentType, err := client.GetImage(context.Background(), server.URL+"/avatar.png")
	if err != nil {
		t.Fatalf("GetImage failed: %v", err)
	}
	if string(body) != "png-bytes" {
		t.Errorf("unexpected body: %q", body)
	}
	if contentType != "image/png" {
		t.Errorf("unexpected content type: %q", contentType)
	}
	if gotAccept != "image/*" {
		t.Errorf("expected Accept image/*, got %q", gotAccept)
	}
}

func TestAvatarExtension(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"image/png":                  ".png",
		"image/jpeg":                 ".jpg",
		"image/jpeg; charset=binary": ".jpg",
		"image/webp":                 ".webp",
		"image/gif":                  ".gif",
		"image/avif":                 ".avif",
		"image/svg+xml":              "",
		"text/html":                  "",
		"not a content type":         "",
		"":                           "",
	}
	for contentType, expected := range cases {
		if got := crawler.AvatarExtensionForTest(contentType); got != expected {
			t.Errorf("avatarExtension(%q) = %q, expected %q", contentType, got, expected)
		}
	}
}

// robotsCacheServer is a test server with a controllable robots.txt endpoint
// and a hit counter; any other path returns a small JSON document.
type robotsCacheServer struct {
	httpServer *httptest.Server
	robotsHits atomic.Int32
	robotsBody atomic.Value
	robotsCode atomic.Int32
}

func newRobotsCacheServer(t *testing.T) *robotsCacheServer {
	t.Helper()
	server := &robotsCacheServer{
		httpServer: nil,
		robotsHits: atomic.Int32{},
		robotsBody: atomic.Value{},
		robotsCode: atomic.Int32{},
	}
	server.robotsBody.Store("User-agent: *\nAllow: /\n")
	server.robotsCode.Store(int32(http.StatusOK))
	server.httpServer = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/robots.txt" {
			server.robotsHits.Add(1)
			if code := int(server.robotsCode.Load()); code != http.StatusOK {
				writer.WriteHeader(code)
				return
			}
			_, _ = writer.Write([]byte(server.robotsBody.Load().(string)))
			return
		}
		_ = json.NewEncoder(writer).Encode(map[string]string{"ok": "true"})
	}))
	t.Cleanup(server.httpServer.Close)
	return server
}

// newCachedClient returns a client with the persistent robots cache enabled
// (one hour TTL).
func newCachedClient(store *storage.Store, now func() time.Time) *crawler.Client {
	cfg := testCrawlConfig()
	cfg.CacheTTL = time.Hour
	return crawler.NewClientWithCache(cfg, testLogger(), "http", store, now)
}

func TestRobotsCacheFreshEntryAvoidsRefetch(t *testing.T) {
	t.Parallel()
	server := newRobotsCacheServer(t)
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	host := strings.TrimPrefix(server.httpServer.URL, "http://")

	first := newCachedClient(store, fixedNow)
	if _, err := first.GetText(context.Background(), server.httpServer.URL+"/api"); err != nil {
		t.Fatalf("first fetch failed: %v", err)
	}
	if server.robotsHits.Load() != 1 {
		t.Fatalf("expected 1 robots fetch, got %d", server.robotsHits.Load())
	}
	if _, err := os.Stat(store.RobotsCachePath(host)); err != nil {
		t.Fatalf("expected persistent cache entry: %v", err)
	}

	// A new client (a new run) with the same store must not refetch.
	second := newCachedClient(store, fixedNow)
	if _, err := second.GetText(context.Background(), server.httpServer.URL+"/api"); err != nil {
		t.Fatalf("second fetch failed: %v", err)
	}
	if server.robotsHits.Load() != 1 {
		t.Errorf("expected fresh cache to avoid refetch, got %d hits", server.robotsHits.Load())
	}
}

func TestRobotsCacheExpiryRefreshesAndReplaces(t *testing.T) {
	t.Parallel()
	server := newRobotsCacheServer(t)
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	host := strings.TrimPrefix(server.httpServer.URL, "http://")
	now := fixedNow()
	clock := func() time.Time { return now }

	first := newCachedClient(store, clock)
	if _, err := first.GetText(context.Background(), server.httpServer.URL+"/api"); err != nil {
		t.Fatalf("first fetch failed: %v", err)
	}

	now = now.Add(2 * time.Hour)
	server.robotsBody.Store("User-agent: *\nDisallow: /private\n")
	second := newCachedClient(store, clock)
	if _, err := second.GetText(context.Background(), server.httpServer.URL+"/api"); err != nil {
		t.Fatalf("refresh fetch failed: %v", err)
	}
	if server.robotsHits.Load() != 2 {
		t.Errorf("expected refetch after TTL, got %d hits", server.robotsHits.Load())
	}
	raw, err := os.ReadFile(store.RobotsCachePath(host))
	if err != nil {
		t.Fatalf("read cache entry: %v", err)
	}
	if !strings.Contains(string(raw), "Disallow: /private") {
		t.Errorf("expected cache entry to be replaced, got:\n%s", raw)
	}
}

func TestRobotsCacheFailureKeepsStaleEntry(t *testing.T) {
	t.Parallel()
	server := newRobotsCacheServer(t)
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	host := strings.TrimPrefix(server.httpServer.URL, "http://")
	now := fixedNow()
	clock := func() time.Time { return now }

	first := newCachedClient(store, clock)
	if _, err := first.GetText(context.Background(), server.httpServer.URL+"/api"); err != nil {
		t.Fatalf("first fetch failed: %v", err)
	}
	before, err := os.ReadFile(store.RobotsCachePath(host))
	if err != nil {
		t.Fatalf("read cache entry: %v", err)
	}

	// Refresh fails: the stale entry must be kept and used.
	now = now.Add(2 * time.Hour)
	server.robotsCode.Store(int32(http.StatusInternalServerError))
	second := newCachedClient(store, clock)
	if _, fetchErr := second.GetText(context.Background(), server.httpServer.URL+"/api"); fetchErr != nil {
		t.Errorf("expected stale cache to be used after failed refresh: %v", fetchErr)
	}
	if server.robotsHits.Load() != 2 {
		t.Errorf("expected exactly one refresh attempt, got %d hits", server.robotsHits.Load())
	}
	after, err := os.ReadFile(store.RobotsCachePath(host))
	if err != nil {
		t.Fatalf("read cache entry: %v", err)
	}
	if string(before) != string(after) {
		t.Errorf("expected cache entry to be kept unchanged")
	}
}

func TestRobotsCacheFailureWithoutEntry(t *testing.T) {
	t.Parallel()
	server := newRobotsCacheServer(t)
	server.robotsCode.Store(int32(http.StatusInternalServerError))
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	host := strings.TrimPrefix(server.httpServer.URL, "http://")
	client := newCachedClient(store, fixedNow)

	for attempt := range 2 {
		if _, err := client.GetText(context.Background(), server.httpServer.URL+"/api"); err == nil {
			t.Errorf("attempt %d: expected error without cache entry", attempt)
		}
	}
	if server.robotsHits.Load() != 1 {
		t.Errorf("expected one fetch attempt per run, got %d hits", server.robotsHits.Load())
	}
	if _, err := os.Stat(store.RobotsCachePath(host)); !os.IsNotExist(err) {
		t.Errorf("expected no cache entry for failed fetches")
	}
}

func TestRobotsCacheMissingNotPersisted(t *testing.T) {
	t.Parallel()
	server := newRobotsCacheServer(t)
	server.robotsCode.Store(int32(http.StatusNotFound))
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	host := strings.TrimPrefix(server.httpServer.URL, "http://")

	first := newCachedClient(store, fixedNow)
	if _, err := first.GetText(context.Background(), server.httpServer.URL+"/api"); err != nil {
		t.Fatalf("missing robots.txt must allow everything: %v", err)
	}
	if _, err := os.Stat(store.RobotsCachePath(host)); !os.IsNotExist(err) {
		t.Errorf("expected missing robots.txt not to be persisted")
	}
	// A new run fetches again: missing results are not cached persistently.
	second := newCachedClient(store, fixedNow)
	if _, err := second.GetText(context.Background(), server.httpServer.URL+"/api"); err != nil {
		t.Fatalf("second fetch failed: %v", err)
	}
	if server.robotsHits.Load() != 2 {
		t.Errorf("expected refetch of missing robots.txt, got %d hits", server.robotsHits.Load())
	}
}

func TestRobotsCacheClientErrorAllowsAll(t *testing.T) {
	t.Parallel()
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			t.Parallel()
			server := newRobotsCacheServer(t)
			server.robotsCode.Store(int32(code))
			store := storage.NewWithClock(t.TempDir(), fixedNow)
			host := strings.TrimPrefix(server.httpServer.URL, "http://")

			first := newCachedClient(store, fixedNow)
			for attempt := range 2 {
				if _, err := first.GetText(context.Background(), server.httpServer.URL+"/api"); err != nil {
					t.Fatalf("attempt %d: client error on robots.txt must allow all: %v", attempt, err)
				}
			}
			if server.robotsHits.Load() != 1 {
				t.Errorf("expected fetch-once per run, got %d hits", server.robotsHits.Load())
			}
			if _, err := os.Stat(store.RobotsCachePath(host)); !os.IsNotExist(err) {
				t.Errorf("expected client-error robots.txt not to be persisted")
			}
			// A new run fetches again: client-error results are not cached persistently.
			second := newCachedClient(store, fixedNow)
			if _, err := second.GetText(context.Background(), server.httpServer.URL+"/api"); err != nil {
				t.Fatalf("second run failed: %v", err)
			}
			if server.robotsHits.Load() != 2 {
				t.Errorf("expected refetch in new run, got %d hits", server.robotsHits.Load())
			}
		})
	}
}

func TestRobotsCacheRateLimitedStaysFailure(t *testing.T) {
	t.Parallel()
	server := newRobotsCacheServer(t)
	server.robotsCode.Store(int32(http.StatusTooManyRequests))
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	host := strings.TrimPrefix(server.httpServer.URL, "http://")
	client := newCachedClient(store, fixedNow)

	for attempt := range 2 {
		if _, err := client.GetText(context.Background(), server.httpServer.URL+"/api"); err == nil {
			t.Errorf("attempt %d: expected 429 on robots.txt to stay a failure", attempt)
		}
	}
	if server.robotsHits.Load() != 1 {
		t.Errorf("expected one fetch attempt per run, got %d hits", server.robotsHits.Load())
	}
	if _, err := os.Stat(store.RobotsCachePath(host)); !os.IsNotExist(err) {
		t.Errorf("expected no cache entry for rate-limited fetches")
	}
}

func TestClientDeniedHostSkipped(t *testing.T) {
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

	client := newTestClient(t, func(cfg *config.CrawlConfig) { cfg.MaxDeniedPerHost = 2 })

	// The first denial is below the threshold: a plain status error.
	_, firstErr := client.GetText(context.Background(), server.URL+"/api/1")
	var deniedErr *crawler.HostDeniedError
	if firstErr == nil || errors.As(firstErr, &deniedErr) {
		t.Fatalf("first denial must stay a plain status error, got %v", firstErr)
	}
	// The second denial reaches the threshold and skips the host.
	_, secondErr := client.GetText(context.Background(), server.URL+"/api/2")
	if !errors.As(secondErr, &deniedErr) {
		t.Fatalf("second denial must skip the host, got %v", secondErr)
	}
	// The third request fast-fails without hitting the server again.
	_, thirdErr := client.GetText(context.Background(), server.URL+"/api/3")
	if !errors.As(thirdErr, &deniedErr) {
		t.Fatalf("third request must fast-fail as denied, got %v", thirdErr)
	}
	// robots.txt (1) + two API requests (2); the fast-fail adds no hit.
	if hits.Load() != 3 {
		t.Errorf("expected 3 server hits, got %d", hits.Load())
	}
}

func TestClientDeniedCountIgnoresOtherStatuses(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		hits.Add(1)
		if req.URL.Path == "/robots.txt" {
			_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		writer.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	// A threshold of 1 would skip the host on the first 401/403; 404 must
	// never count towards it.
	client := newTestClient(t, func(cfg *config.CrawlConfig) { cfg.MaxDeniedPerHost = 1 })
	for attempt := range 3 {
		_, err := client.GetText(context.Background(), server.URL+"/api")
		var deniedErr *crawler.HostDeniedError
		if errors.As(err, &deniedErr) {
			t.Fatalf("attempt %d: 404 must not count as access denied", attempt)
		}
		if err == nil {
			t.Fatalf("attempt %d: expected a status error", attempt)
		}
	}
	// robots.txt (1) + three API requests (3).
	if hits.Load() != 4 {
		t.Errorf("expected 4 server hits, got %d", hits.Load())
	}
}

func TestClientPerHostDelay(t *testing.T) {
	t.Parallel()
	newServer := func() *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/robots.txt" {
				_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
				return
			}
			_, _ = writer.Write([]byte("ok"))
		}))
	}
	server1 := newServer()
	defer server1.Close()
	server2 := newServer()
	defer server2.Close()

	const delay = 300 * time.Millisecond
	now := time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	cfg := testCrawlConfig()
	cfg.Delay = delay
	cfg.Jitter = 0
	client := crawler.NewClientWithCache(cfg, testLogger(), "http", store, clock)

	// Warm up the in-memory robots cache for both hosts, letting the fake
	// clock advance past the delay between contacts.
	if _, err := client.GetText(context.Background(), server1.URL+"/api"); err != nil {
		t.Fatalf("warmup 1 failed: %v", err)
	}
	now = now.Add(time.Second)
	if _, err := client.GetText(context.Background(), server2.URL+"/api"); err != nil {
		t.Fatalf("warmup 2 failed: %v", err)
	}
	now = now.Add(time.Second)

	// Same host with the delay elapsed: no wait.
	start := time.Now()
	if _, err := client.GetText(context.Background(), server1.URL+"/api"); err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > delay/2 {
		t.Errorf("expected no wait after delay elapsed, took %v", elapsed)
	}
	// Same host immediately again (clock frozen): full per-host delay.
	start = time.Now()
	if _, err := client.GetText(context.Background(), server1.URL+"/api"); err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed < delay {
		t.Errorf("expected full per-host delay, took %v", elapsed)
	}
	// Different host with its delay elapsed: no wait.
	start = time.Now()
	if _, err := client.GetText(context.Background(), server2.URL+"/api"); err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > delay/2 {
		t.Errorf("expected no wait for other host, took %v", elapsed)
	}
}

func TestClientConcurrentHostLocking(t *testing.T) {
	t.Parallel()
	const latency = 250 * time.Millisecond
	newServer := func() *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/robots.txt" {
				_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
				return
			}
			time.Sleep(latency)
			_, _ = writer.Write([]byte("ok"))
		}))
	}
	server1 := newServer()
	defer server1.Close()
	server2 := newServer()
	defer server2.Close()
	client := newTestClient(t, nil)

	// Warm up the robots cache so only the API requests are measured.
	for _, server := range []*httptest.Server{server1, server2} {
		if _, err := client.GetText(context.Background(), server.URL+"/api"); err != nil {
			t.Fatalf("warmup failed: %v", err)
		}
	}

	// Two concurrent requests to the SAME host must serialize.
	start := time.Now()
	var group sync.WaitGroup
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			_, _ = client.GetText(context.Background(), server1.URL+"/api")
		}()
	}
	group.Wait()
	if elapsed := time.Since(start); elapsed < 2*latency {
		t.Errorf("same-host requests must serialize, took %v", elapsed)
	}

	// Two concurrent requests to DIFFERENT hosts run in parallel.
	start = time.Now()
	group.Add(2)
	go func() {
		defer group.Done()
		_, _ = client.GetText(context.Background(), server1.URL+"/api")
	}()
	go func() {
		defer group.Done()
		_, _ = client.GetText(context.Background(), server2.URL+"/api")
	}()
	group.Wait()
	if elapsed := time.Since(start); elapsed >= 2*latency {
		t.Errorf("different-host requests should run in parallel, took %v", elapsed)
	}
}

func TestClientConcurrentBudgetAtomic(t *testing.T) {
	t.Parallel()
	const hosts = 5
	servers := make([]*httptest.Server, 0, hosts)
	for range hosts {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/robots.txt" {
				_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
				return
			}
			_, _ = writer.Write([]byte("ok"))
		}))
		defer server.Close()
		servers = append(servers, server)
	}
	// Warmup consumes 2 per host (robots + api), leaving exactly 2.
	client := newTestClient(t, func(cfg *config.CrawlConfig) { cfg.RequestBudget = 2*hosts + 2 })
	for _, server := range servers {
		if _, err := client.GetText(context.Background(), server.URL+"/api"); err != nil {
			t.Fatalf("warmup failed: %v", err)
		}
	}
	if left := client.BudgetLeft(); left != 2 {
		t.Fatalf("expected budget 2 after warmup, got %d", left)
	}

	// Five concurrent requests (robots cached) compete for the last 2.
	var successes atomic.Int32
	var group sync.WaitGroup
	for _, server := range servers {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := client.GetText(context.Background(), server.URL+"/api"); err == nil {
				successes.Add(1)
			}
		}()
	}
	group.Wait()
	if got := successes.Load(); got != 2 {
		t.Errorf("expected exactly 2 successes, got %d", got)
	}
	if left := client.BudgetLeft(); left != 0 {
		t.Errorf("expected budget 0, got %d", left)
	}
}

// dropConn simulates a transient network failure by closing the connection
// without a response.
func dropConn(t *testing.T, writer http.ResponseWriter) {
	t.Helper()
	hijacker, ok := writer.(http.Hijacker)
	if !ok {
		t.Errorf("response writer does not support hijacking")
		return
	}
	conn, _, err := hijacker.Hijack()
	if err != nil {
		t.Errorf("hijack failed: %v", err)
		return
	}
	_ = conn.Close()
}

// flakyServer returns a test server whose /api endpoint drops the first
// dropTimes requests by closing the connection without a response (a
// transient network failure), then answers "ok". robots.txt is always
// served. Every response sets Connection: close so each request dials a
// fresh connection and the http transport cannot mask the failure with its
// own idempotent-request retry.
func flakyServer(
	t *testing.T,
	dropTimes int32,
	apiHits, robotsHits *atomic.Int32,
) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		writer.Header().Set("Connection", "close")
		if req.URL.Path == "/robots.txt" {
			robotsHits.Add(1)
			_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		if apiHits.Add(1) <= dropTimes {
			dropConn(t, writer)
			return
		}
		_, _ = writer.Write([]byte("ok"))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestClientRetriesTransientNetworkError(t *testing.T) {
	t.Parallel()
	var apiHits, robotsHits atomic.Int32
	server := flakyServer(t, 1, &apiHits, &robotsHits)

	client := newTestClient(t, func(cfg *config.CrawlConfig) {
		cfg.NetworkRetries = 1
		cfg.RetryBackoff = 0
	})
	body, err := client.GetText(context.Background(), server.URL+"/api")
	if err != nil {
		t.Fatalf("expected the retry to succeed, got: %v", err)
	}
	if body != "ok" {
		t.Errorf("unexpected body: %q", body)
	}
	if apiHits.Load() != 2 {
		t.Errorf("expected 2 api attempts (1 dropped + 1 retried), got %d", apiHits.Load())
	}
	// robots (1) + two api attempts (2) consume three budget units.
	if left := client.BudgetLeft(); left != testBudget-3 {
		t.Errorf("expected budget %d, got %d", testBudget-3, left)
	}
}

func TestClientRetryExhausted(t *testing.T) {
	t.Parallel()
	var apiHits, robotsHits atomic.Int32
	server := flakyServer(t, 100, &apiHits, &robotsHits)

	client := newTestClient(t, func(cfg *config.CrawlConfig) {
		cfg.NetworkRetries = 2
		cfg.RetryBackoff = 0
	})
	_, err := client.GetText(context.Background(), server.URL+"/api")
	if err == nil {
		t.Fatalf("expected an error after exhausted retries")
	}
	var budgetErr *crawler.BudgetExhaustedError
	if errors.As(err, &budgetErr) {
		t.Errorf("expected the network error, not budget exhaustion: %v", err)
	}
	// 1 initial attempt + 2 retries.
	if apiHits.Load() != 3 {
		t.Errorf("expected 3 api attempts, got %d", apiHits.Load())
	}
	if left := client.BudgetLeft(); left != testBudget-4 {
		t.Errorf("expected budget %d (robots + 3 attempts), got %d", testBudget-4, left)
	}
}

func TestClientNoRetryOnHTTPStatus(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusInternalServerError, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
				if req.URL.Path == "/robots.txt" {
					_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
					return
				}
				hits.Add(1)
				writer.WriteHeader(status)
			}))
			defer server.Close()

			client := newTestClient(t, func(cfg *config.CrawlConfig) {
				cfg.NetworkRetries = 3
				cfg.RetryBackoff = 0
			})
			_, err := client.GetText(context.Background(), server.URL+"/api")
			if err == nil {
				t.Fatalf("expected an error for HTTP %d", status)
			}
			if hits.Load() != 1 {
				t.Errorf("HTTP %d must not be retried, got %d attempts", status, hits.Load())
			}
		})
	}
}

func TestClientRetryRespectsBudget(t *testing.T) {
	t.Parallel()
	var apiHits, robotsHits atomic.Int32
	server := flakyServer(t, 100, &apiHits, &robotsHits)

	client := newTestClient(t, func(cfg *config.CrawlConfig) {
		cfg.RequestBudget = 2 // robots + one api attempt.
		cfg.NetworkRetries = 5
		cfg.RetryBackoff = 0
	})
	_, err := client.GetText(context.Background(), server.URL+"/api")
	var budgetErr *crawler.BudgetExhaustedError
	if !errors.As(err, &budgetErr) {
		t.Fatalf("expected BudgetExhaustedError, got %v", err)
	}
	if apiHits.Load() != 1 {
		t.Errorf("expected exactly 1 api attempt before the budget ran out, got %d", apiHits.Load())
	}
}

func TestClientRetryBackoffSpacing(t *testing.T) {
	t.Parallel()
	t.Run("backoff applies", func(t *testing.T) {
		t.Parallel()
		var apiHits, robotsHits atomic.Int32
		server := flakyServer(t, 1, &apiHits, &robotsHits)
		const backoff = 150 * time.Millisecond

		client := newTestClient(t, func(cfg *config.CrawlConfig) {
			cfg.NetworkRetries = 1
			cfg.RetryBackoff = backoff
		})
		start := time.Now()
		if _, err := client.GetText(context.Background(), server.URL+"/api"); err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if elapsed := time.Since(start); elapsed < backoff {
			t.Errorf("expected at least %v between attempts, took %v", backoff, elapsed)
		}
	})
	t.Run("per-host delay wins over smaller backoff", func(t *testing.T) {
		t.Parallel()
		var apiHits, robotsHits atomic.Int32
		server := flakyServer(t, 1, &apiHits, &robotsHits)
		const delay = 200 * time.Millisecond

		client := newTestClient(t, func(cfg *config.CrawlConfig) {
			cfg.Delay = delay
			cfg.NetworkRetries = 1
			cfg.RetryBackoff = 10 * time.Millisecond
		})
		start := time.Now()
		if _, err := client.GetText(context.Background(), server.URL+"/api"); err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if elapsed := time.Since(start); elapsed < delay {
			t.Errorf("expected the per-host delay %v to be kept, took %v", delay, elapsed)
		}
	})
}

func TestClientRobotsFetchRetries(t *testing.T) {
	t.Parallel()
	var apiHits, robotsHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		writer.Header().Set("Connection", "close")
		if req.URL.Path != "/robots.txt" {
			apiHits.Add(1)
			_, _ = writer.Write([]byte("ok"))
			return
		}
		if robotsHits.Add(1) == 1 {
			dropConn(t, writer)
			return
		}
		_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
	}))
	defer server.Close()

	client := newTestClient(t, func(cfg *config.CrawlConfig) {
		cfg.NetworkRetries = 1
		cfg.RetryBackoff = 0
	})
	if _, err := client.GetText(context.Background(), server.URL+"/api"); err != nil {
		t.Fatalf("expected the retried robots.txt fetch to succeed: %v", err)
	}
	if robotsHits.Load() != 2 {
		t.Errorf("expected 2 robots.txt attempts (1 dropped + 1 retried), got %d", robotsHits.Load())
	}
}

func TestRetryableNetworkError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "canceled", err: context.Canceled, want: false},
		{name: "deadline", err: context.DeadlineExceeded, want: false},
		{name: "eof", err: io.EOF, want: true},
		{name: "unexpected eof", err: io.ErrUnexpectedEOF, want: true},
		{name: "wrapped eof", err: fmt.Errorf("GET x: %w", io.EOF), want: true},
		{name: "conn refused", err: syscall.ECONNREFUSED, want: true},
		{name: "conn reset", err: fmt.Errorf("read: %w", syscall.ECONNRESET), want: true},
		{name: "broken pipe", err: syscall.EPIPE, want: true},
		{
			name: "temporary dns",
			err: &net.DNSError{
				Err:         "server misbehaving",
				Name:        "x.example",
				Server:      "",
				IsTimeout:   false,
				IsTemporary: true,
				IsNotFound:  false,
				UnwrapErr:   nil,
			},
			want: true,
		},
		{
			name: "nxdomain",
			err: &net.DNSError{
				Err:         "no such host",
				Name:        "x.example",
				Server:      "",
				IsTimeout:   false,
				IsTemporary: false,
				IsNotFound:  true,
				UnwrapErr:   nil,
			},
			want: false,
		},
		{
			name: "dns timeout",
			err: &net.DNSError{
				Err:         "i/o timeout",
				Name:        "x.example",
				Server:      "",
				IsTimeout:   true,
				IsTemporary: true,
				IsNotFound:  false,
				UnwrapErr:   nil,
			},
			want: false,
		},
		{name: "http status", err: &crawler.HTTPStatusError{URL: "x", Status: 500}, want: false},
		{name: "rate limited", err: &crawler.RateLimitedError{URL: "x"}, want: false},
		{name: "host rate limited", err: &crawler.HostRateLimitedError{Host: "x"}, want: false},
		{name: "budget", err: &crawler.BudgetExhaustedError{}, want: false},
		{name: "robots denied", err: &crawler.RobotsDeniedError{URL: "x"}, want: false},
		{name: "plain", err: errors.New("boom"), want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := crawler.RetryableNetworkErrorForTest(test.err); got != test.want {
				t.Errorf("retryableNetworkError(%v) = %t, want %t", test.err, got, test.want)
			}
		})
	}
}

func TestClientRateLimitSkipsHost(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		hits.Add(1)
		if req.URL.Path == "/robots.txt" {
			_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		writer.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	client := newTestClient(t, nil)
	_, firstErr := client.GetText(context.Background(), server.URL+"/api")
	var rateErr *crawler.RateLimitedError
	if !errors.As(firstErr, &rateErr) {
		t.Fatalf("expected RateLimitedError, got %v", firstErr)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 hits (robots + api), got %d", hits.Load())
	}
	budgetAfterFirst := client.BudgetLeft()

	// A second request to the same host fast-fails without contacting the
	// server and without consuming budget (per-run backoff).
	_, secondErr := client.GetText(context.Background(), server.URL+"/api/other")
	var hostErr *crawler.HostRateLimitedError
	if !errors.As(secondErr, &hostErr) {
		t.Fatalf("expected HostRateLimitedError, got %v", secondErr)
	}
	if hits.Load() != 2 {
		t.Errorf("expected the fast-fail to not hit the server, got %d hits", hits.Load())
	}
	if client.BudgetLeft() != budgetAfterFirst {
		t.Errorf("expected the fast-fail to not consume budget")
	}

	// A different host is unaffected.
	other := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/robots.txt" {
			_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		_, _ = writer.Write([]byte("ok"))
	}))
	defer other.Close()
	body, err := client.GetText(context.Background(), other.URL+"/api")
	if err != nil {
		t.Fatalf("expected the other host to still work: %v", err)
	}
	if body != "ok" {
		t.Errorf("unexpected body: %q", body)
	}
}

func TestRateLimitCooldown(t *testing.T) {
	t.Parallel()
	now := fixedNow()
	future := now.Add(2 * time.Hour).UTC().Format(http.TimeFormat)
	past := now.Add(-2 * time.Hour).UTC().Format(http.TimeFormat)
	tests := []struct {
		name       string
		retryAfter string
		want       time.Time
	}{
		{name: "empty", retryAfter: "", want: time.Time{}},
		{name: "garbage", retryAfter: "not-a-date", want: time.Time{}},
		{name: "zero seconds", retryAfter: "0", want: time.Time{}},
		{name: "negative seconds", retryAfter: "-5", want: time.Time{}},
		{name: "fractional", retryAfter: "1.5", want: time.Time{}},
		{name: "seconds", retryAfter: "60", want: now.Add(60 * time.Second)},
		{name: "seconds whitespace", retryAfter: " 30 ", want: now.Add(30 * time.Second)},
		{name: "http date future", retryAfter: future, want: now.Add(2 * time.Hour)},
		{name: "http date past", retryAfter: past, want: time.Time{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := crawler.RateLimitCooldownForTest(now, test.retryAfter)
			if !got.Equal(test.want) {
				t.Errorf("rateLimitCooldown(%q) = %v, want %v", test.retryAfter, got, test.want)
			}
		})
	}
}

// rateLimitServer returns a test server that answers /api with HTTP 429 and
// the given Retry-After header while limited is set, then with "ok". The
// header value is fixed at construction so the handler never reads mutable
// test state (race-safe).
func rateLimitServer(t *testing.T, retryAfter string, hits *atomic.Int32, limited *atomic.Bool) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/robots.txt" {
			_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		hits.Add(1)
		if limited.Load() {
			if retryAfter != "" {
				writer.Header().Set("Retry-After", retryAfter)
			}
			writer.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = writer.Write([]byte("ok"))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestClientRateLimitRetryAfterSeconds(t *testing.T) {
	t.Parallel()
	now := fixedNow()
	clock := func() time.Time { return now }
	var hits atomic.Int32
	var limited atomic.Bool
	limited.Store(true)
	server := rateLimitServer(t, "60", &hits, &limited)

	cfg := testCrawlConfig()
	client := crawler.NewClientWithCache(cfg, testLogger(), "http", nil, clock)

	// First request: 429 with Retry-After: 60.
	_, err := client.GetText(context.Background(), server.URL+"/api")
	var rateErr *crawler.RateLimitedError
	if !errors.As(err, &rateErr) {
		t.Fatalf("expected RateLimitedError, got %v", err)
	}

	// Within the cooldown: fast-fail without hitting the server.
	now = now.Add(30 * time.Second)
	_, err = client.GetText(context.Background(), server.URL+"/api")
	var hostErr *crawler.HostRateLimitedError
	if !errors.As(err, &hostErr) {
		t.Fatalf("expected HostRateLimitedError during cooldown, got %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected no server hit during cooldown, got %d hits", hits.Load())
	}

	// After the cooldown expires the host may be contacted again.
	limited.Store(false)
	now = now.Add(31 * time.Second)
	body, err := client.GetText(context.Background(), server.URL+"/api")
	if err != nil {
		t.Fatalf("expected the request after cooldown to succeed: %v", err)
	}
	if body != "ok" {
		t.Errorf("unexpected body: %q", body)
	}
	if hits.Load() != 2 {
		t.Errorf("expected 2 api hits total, got %d", hits.Load())
	}
}

func TestClientRateLimitRetryAfterHTTPDate(t *testing.T) {
	t.Parallel()
	now := fixedNow()
	clock := func() time.Time { return now }
	retryAt := now.Add(120 * time.Second).UTC().Format(http.TimeFormat)
	var hits atomic.Int32
	var limited atomic.Bool
	limited.Store(true)
	server := rateLimitServer(t, retryAt, &hits, &limited)

	cfg := testCrawlConfig()
	client := crawler.NewClientWithCache(cfg, testLogger(), "http", nil, clock)

	_, err := client.GetText(context.Background(), server.URL+"/api")
	var rateErr *crawler.RateLimitedError
	if !errors.As(err, &rateErr) {
		t.Fatalf("expected RateLimitedError, got %v", err)
	}

	// Before the retry-at date: fast-fail.
	now = now.Add(60 * time.Second)
	_, err = client.GetText(context.Background(), server.URL+"/api")
	var hostErr *crawler.HostRateLimitedError
	if !errors.As(err, &hostErr) {
		t.Fatalf("expected HostRateLimitedError before retry-at, got %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected no server hit before retry-at, got %d hits", hits.Load())
	}

	// After the retry-at date: the host may be contacted again.
	limited.Store(false)
	now = now.Add(61 * time.Second)
	if _, err = client.GetText(context.Background(), server.URL+"/api"); err != nil {
		t.Fatalf("expected the request after retry-at to succeed: %v", err)
	}
	if hits.Load() != 2 {
		t.Errorf("expected 2 api hits total, got %d", hits.Load())
	}
}

func TestClientRateLimitInvalidRetryAfterSkipsRun(t *testing.T) {
	t.Parallel()
	now := fixedNow()
	clock := func() time.Time { return now }
	var hits atomic.Int32
	var limited atomic.Bool
	limited.Store(true)
	server := rateLimitServer(t, "not-a-date", &hits, &limited)

	cfg := testCrawlConfig()
	client := crawler.NewClientWithCache(cfg, testLogger(), "http", nil, clock)

	_, err := client.GetText(context.Background(), server.URL+"/api")
	var rateErr *crawler.RateLimitedError
	if !errors.As(err, &rateErr) {
		t.Fatalf("expected RateLimitedError, got %v", err)
	}

	// Without a usable Retry-After hint the host stays skipped for the rest
	// of the run, no matter how far the clock advances.
	now = now.Add(10 * time.Hour)
	limited.Store(false)
	_, err = client.GetText(context.Background(), server.URL+"/api")
	var hostErr *crawler.HostRateLimitedError
	if !errors.As(err, &hostErr) {
		t.Fatalf("expected HostRateLimitedError for the rest of the run, got %v", err)
	}
	if hits.Load() != 1 {
		t.Errorf("expected no further server hits, got %d", hits.Load())
	}
}
