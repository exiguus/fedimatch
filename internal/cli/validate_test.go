package cli_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/cli"
	"github.com/exiguus/fedimatch/internal/storage"
)

// TestRunCommandValidationPreemptsDispatch checks that an invalid
// configuration fails before the command runs: profile with an empty handle
// must report the configuration error, not a handle-parse or network error.
func TestRunCommandValidationPreemptsDispatch(t *testing.T) {
	t.Parallel()
	cfg := testConfig() // Empty handle, port and base URL.
	store := storage.New(t.TempDir())
	err := cli.RunCommandForTest(context.Background(), "profile", cfg, store, testLogger())
	if err == nil || !strings.Contains(err.Error(), "invalid configuration") {
		t.Fatalf("expected invalid configuration error, got %v", err)
	}
	if !strings.Contains(err.Error(), "FEDIMATCH_HANDLE") {
		t.Errorf("error should name FEDIMATCH_HANDLE, got %v", err)
	}
}

// TestRunCommandUnknownCommandKeepsUsageError checks that unknown commands
// still reach dispatch (and thus the usage error path) even when the
// configuration would fail validation for known commands.
func TestRunCommandUnknownCommandKeepsUsageError(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := storage.New(t.TempDir())
	err := cli.RunCommandForTest(context.Background(), "bogus", cfg, store, testLogger())
	if err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("expected unknown command error, got %v", err)
	}
	if strings.Contains(err.Error(), "invalid configuration") {
		t.Errorf("unknown command must not be blocked by validation, got %v", err)
	}
}

// TestLogConfigWarnings checks that silent configuration fallbacks are logged
// as warnings before the command runs.
func TestLogConfigWarnings(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	t.Setenv("FEDIMATCH_HANDLE", "@owner@home.example")
	t.Setenv("CRAWL_DELAY_SECONDS", "abc")
	cli.LogConfigWarningsForTest(context.Background(), "crawl", logger)
	if !strings.Contains(buf.String(), "CRAWL_DELAY_SECONDS") {
		t.Errorf("expected a warning naming CRAWL_DELAY_SECONDS, got %q", buf.String())
	}
}
