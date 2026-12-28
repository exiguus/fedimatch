package crawler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/crawler"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
)

// directoryFailServer returns a fake Mastodon instance whose profile
// directory endpoint answers with the given HTTP status code. Robots.txt,
// instance info and peers work, so the crawl reaches the directory step.
func directoryFailServer(t *testing.T, directoryCode int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/robots.txt", func(writer http.ResponseWriter, req *http.Request) {
		_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
	})
	mux.HandleFunc("/api/v2/instance", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode(map[string]string{
			"domain": "test", "title": "Test Instance", "version": "4.3.0",
			"description": "A test instance",
		})
	})
	mux.HandleFunc("/api/v1/instance/peers", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode([]string{})
	})
	mux.HandleFunc("/api/v1/directory", func(writer http.ResponseWriter, req *http.Request) {
		writer.WriteHeader(directoryCode)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// crawlAgainst runs one crawl run against the given fake server and returns
// the report, the store and the crawled domain.
func crawlAgainst(
	t *testing.T,
	server *httptest.Server,
	mutate func(*config.Config),
) (crawler.Report, *storage.Store, string) {
	t.Helper()
	domain := strings.TrimPrefix(server.URL, "http://")
	store := setupCrawlStore(t, domain)
	cfg := testFullConfig()
	if mutate != nil {
		mutate(&cfg)
	}
	client := crawler.NewClientWithScheme(cfg.Crawl, testLogger(), "http")
	runner := crawler.NewRunnerWithClient(cfg, store, testLogger(), client, fixedNow)
	report, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	return report, store, domain
}

func TestCrawlDirectoryToleratedError(t *testing.T) {
	t.Parallel()
	// A plain server error on the directory endpoint is tolerated: the
	// instance stays mapped and only the directory is marked unavailable.
	server := directoryFailServer(t, http.StatusInternalServerError)
	report, store, domain := crawlAgainst(t, server, nil)
	if report.InstancesVisited != 1 {
		t.Errorf("expected the instance to stay mapped, got %+v", report)
	}
	inst, _, lerr := store.LoadInstance(domain)
	if lerr != nil || inst == nil {
		t.Fatalf("LoadInstance failed: %v", lerr)
	}
	if inst.DirectoryEnabled {
		t.Errorf("expected the directory to be marked unavailable")
	}
	if inst.CrawlStatus != model.StatusOK {
		t.Errorf("expected status ok, got %q", inst.CrawlStatus)
	}
	if !strings.Contains(inst.Notes, "directory unavailable") {
		t.Errorf("expected a directory unavailable note, got %q", inst.Notes)
	}
}

func TestCrawlDirectoryRateLimited(t *testing.T) {
	t.Parallel()
	// A 429 on the directory endpoint propagates: the instance crawl stops
	// early and the instance is skipped for this run.
	server := directoryFailServer(t, http.StatusTooManyRequests)
	report, _, _ := crawlAgainst(t, server, nil)
	if report.InstancesSkipped != 1 || report.InstancesVisited != 0 {
		t.Errorf("expected the instance to be skipped, got %+v", report)
	}
}

func TestCrawlDirectoryDenied(t *testing.T) {
	t.Parallel()
	// Access-denied answers on the directory endpoint reach the per-host
	// threshold: the instance crawl stops early with an error status.
	server := directoryFailServer(t, http.StatusForbidden)
	report, store, domain := crawlAgainst(t, server, func(cfg *config.Config) {
		cfg.Crawl.MaxDeniedPerHost = 1
	})
	if report.InstancesSkipped != 1 || report.InstancesVisited != 0 {
		t.Errorf("expected the instance to be skipped, got %+v", report)
	}
	inst, _, lerr := store.LoadInstance(domain)
	if lerr != nil || inst == nil {
		t.Fatalf("LoadInstance failed: %v", lerr)
	}
	if inst.CrawlStatus != model.StatusError {
		t.Errorf("expected status error, got %q", inst.CrawlStatus)
	}
	if !strings.Contains(inst.Notes, "too many access denied") {
		t.Errorf("expected an access denied note, got %q", inst.Notes)
	}
}
