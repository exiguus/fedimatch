package profile_test

import (
	"context"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/profile"
	"github.com/exiguus/fedimatch/internal/storage"
)

// TestNewBuilderRejectsInvalidHandle covers NewBuilder, which builds the
// default polite crawler client and the real clock. Run parses the
// configured handle before any network access, so an invalid handle fails
// hermetically and proves the constructor stored the configuration.
func TestNewBuilderRejectsInvalidHandle(t *testing.T) {
	t.Parallel()
	cfg := testConfig("not-a-handle")
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	builder := profile.NewBuilder(cfg, store, testLogger())
	if builder == nil {
		t.Fatal("NewBuilder returned nil")
	}

	runErr := builder.Run(context.Background())
	if runErr == nil || !strings.Contains(runErr.Error(), "parse handle") {
		t.Errorf("expected handle parse error, got %v", runErr)
	}
}
