package crawler_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/crawler"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
)

// runnerQueueCap keeps multiple instances in the crawl queue.
const runnerQueueCap = 10

// betweenInstancesDelay is a long politeness delay that only an interrupted
// (canceled) context can cut short.
const betweenInstancesDelay = time.Hour

func TestNewRunner(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	cfg := testFullConfig()
	runner := crawler.NewRunner(cfg, store, testLogger())
	if runner == nil {
		t.Fatal("NewRunner returned nil")
	}
	// The runner is fully wired: an empty store yields an empty queue.
	domains, err := crawler.BuildQueueForTest(runner)
	if err != nil {
		t.Fatalf("BuildQueueForTest failed: %v", err)
	}
	if len(domains) != 0 {
		t.Errorf("expected an empty crawl queue for an empty store, got %v", domains)
	}
}

// allowAllServer returns a test server that allows everything in robots.txt
// and answers 404 on every other path.
func allowAllServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/robots.txt" {
			_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		writer.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestCrawlInterruptedWaitFailsRun(t *testing.T) {
	t.Parallel()
	// Two queued instances and a long between-instances delay: canceling the
	// context interrupts the wait before the second instance, so the run must
	// fail (crawlJobs.fail records the error and aborts the workers) instead
	// of continuing silently.
	first := allowAllServer(t)
	second := allowAllServer(t)
	firstDomain := strings.TrimPrefix(first.URL, "http://")
	secondDomain := strings.TrimPrefix(second.URL, "http://")

	store := setupCrawlStore(t, firstDomain)
	if _, _, serr := store.EnsureInstanceStub(secondDomain, model.ViaPeers); serr != nil {
		t.Fatalf("EnsureInstanceStub failed: %v", serr)
	}

	cfg := testFullConfig()
	cfg.Crawl.MaxInstancesPerRun = runnerQueueCap
	cfg.Crawl.BetweenInstances = betweenInstancesDelay
	client := crawler.NewClientWithScheme(cfg.Crawl, testLogger(), "http")
	runner := crawler.NewRunnerWithClient(cfg, store, testLogger(), client, fixedNow)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := runner.Run(ctx)
	if err == nil {
		t.Fatal("expected the interrupted wait to fail the run")
	}
	if !strings.Contains(err.Error(), "wait between instances") {
		t.Errorf("expected a wait-between-instances error, got %v", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected the context cancellation to be wrapped, got %v", err)
	}
}
