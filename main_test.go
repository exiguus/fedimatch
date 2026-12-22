package fedimatch_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch"
	"github.com/exiguus/fedimatch/internal/config"
)

// testConfig builds a complete configuration for the server wiring tests.
func testConfig(dataDir string) config.Config {
	return config.Config{
		Handle:  "@owner@home.example",
		DataDir: dataDir,
		Web: config.WebConfig{
			Port:           "18082",
			RateLimitRPS:   100.0,
			RateLimitBurst: 100,
			BaseURL:        "http://localhost:18082",
			TrustedProxies: nil,
		},
		Crawl: config.CrawlConfig{
			MaxInstancesPerRun:      1,
			MaxUsersPerInstance:     1,
			Delay:                   0,
			Jitter:                  0,
			BetweenInstances:        0,
			RequestBudget:           1,
			RecrawlInterval:         0,
			CacheTTL:                0,
			StatusesPerUser:         1,
			ConnectionsPerUser:      1,
			MaxStoredPeers:          1,
			SkipBots:                true,
			FetchConnections:        false,
			Timeout:                 0,
			UserAgent:               "fedimatch-test",
			OwnDomain:               "",
			IgnoreRobotsOwnInstance: false,
			InstanceBlacklist:       nil,
			MaxDeniedPerHost:        0,
			StubTTL:                 0,
			MaxConcurrentInstances:  0,
			NetworkRetries:          0,
			RetryBackoff:            0,
		},
		Profile: config.ProfileConfig{
			StatusesLimit:    1,
			ConnectionsLimit: 1,
			MaxInterests:     1,
			CreateStubs:      false,
		},
		Match: config.MatchConfig{
			Languages:         []string{"en"},
			MinScore:          0.0,
			TopN:              1,
			HighlightMinScore: 0,
		},
		Text: config.TextConfig{ExtraStopwords: nil, DictDir: ""},
		Telegram: config.TelegramConfig{
			Token:          "",
			ChatID:         "",
			AlertOnFailure: false,
		},
	}
}

// writeSiteFile writes a file below the site directory of the data dir.
func writeSiteFile(t *testing.T, dataDir, relPath, content string) {
	t.Helper()
	path := filepath.Join(dataDir, "site", relPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func serveRequest(mux *http.ServeMux, path string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	mux.ServeHTTP(recorder, req)
	return recorder
}

func TestServerWiringServesSiteAndAPI(t *testing.T) {
	dataDir := t.TempDir()
	writeSiteFile(t, dataDir, "index.html", "<html><body>fedimatch e2e index</body></html>")
	writeSiteFile(t, dataDir, "users/alice@example.com.html", "<html><body>alice page</body></html>")

	mux := fedimatch.NewMuxForTest(testConfig(dataDir), fedimatch.DiscardLoggerForTest())

	index := serveRequest(mux, "/")
	if index.Code != http.StatusOK {
		t.Fatalf("expected 200 for /, got %d", index.Code)
	}
	if !strings.Contains(index.Body.String(), "fedimatch e2e index") {
		t.Errorf("expected site index content, got: %s", index.Body.String())
	}

	userPage := serveRequest(mux, "/users/alice@example.com.html")
	if userPage.Code != http.StatusOK {
		t.Fatalf("expected 200 for user page, got %d", userPage.Code)
	}
	if !strings.Contains(userPage.Body.String(), "alice page") {
		t.Errorf("expected user page content, got: %s", userPage.Body.String())
	}

	health := serveRequest(mux, "/healthz")
	if health.Code != http.StatusOK {
		t.Fatalf("expected 200 for /healthz, got %d", health.Code)
	}
	if !strings.Contains(health.Body.String(), `"status":"ok"`) {
		t.Errorf("expected health JSON, got: %s", health.Body.String())
	}

	status := serveRequest(mux, "/api/v1/status")
	if status.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/v1/status, got %d", status.Code)
	}
	if !strings.Contains(status.Body.String(), "fedimatch") {
		t.Errorf("expected status JSON with service name, got: %s", status.Body.String())
	}

	missing := serveRequest(mux, "/users/nobody@example.com.html")
	if missing.Code != http.StatusNotFound {
		t.Errorf("expected 404 for missing page, got %d", missing.Code)
	}
}

func TestServerWiringPlaceholderWithoutSite(t *testing.T) {
	mux := fedimatch.NewMuxForTest(testConfig(t.TempDir()), fedimatch.DiscardLoggerForTest())
	recorder := serveRequest(mux, "/")
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200 for /, got %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "No static website has been generated yet") {
		t.Errorf("expected placeholder page, got: %s", recorder.Body.String())
	}
}
