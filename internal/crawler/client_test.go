package crawler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/crawler"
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
