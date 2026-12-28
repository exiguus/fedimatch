package crawler_test

import (
	"testing"

	"github.com/exiguus/fedimatch/internal/crawler"
)

func TestNewClient(t *testing.T) {
	t.Parallel()
	cfg := testCrawlConfig()
	client := crawler.NewClient(cfg, testLogger())
	if client == nil {
		t.Fatal("NewClient returned nil")
	}
	// NewClient delegates to NewClientWithScheme with the default scheme.
	if scheme := client.Scheme(); scheme != "https" {
		t.Errorf("expected the default https scheme, got %q", scheme)
	}
	if left := client.BudgetLeft(); left != cfg.RequestBudget {
		t.Errorf("expected the full request budget %d, got %d", cfg.RequestBudget, left)
	}
}
