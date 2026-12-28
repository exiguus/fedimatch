package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/cli"
	"github.com/exiguus/fedimatch/internal/storage"
)

const (
	exitCodeOK    = 0
	exitCodeError = 1
	exitCodeUsage = 2
)

// isolateMainEnv points every configuration input of Main at empty or
// temporary values, so a Main test never reads the real .env file, the real
// data directory or real Telegram credentials (a failure alert must never
// be sent). It returns the temporary data directory.
//
// It uses t.Setenv, so tests calling it must not use t.Parallel.
func isolateMainEnv(t *testing.T) string {
	t.Helper()
	keys := []string{
		"ENV_FILE", "LOG_LEVEL",
		"FEDIMATCH_HANDLE", "FEDIMATCH_DATA_DIR",
		"PORT", "RATE_LIMIT_RPS", "RATE_LIMIT_BURST", "WEB_BASE_URL", "TRUSTED_PROXIES",
		"CRAWL_MAX_INSTANCES_PER_RUN", "CRAWL_MAX_USERS_PER_INSTANCE",
		"CRAWL_DELAY_SECONDS", "CRAWL_JITTER_SECONDS", "CRAWL_BETWEEN_INSTANCES_SECONDS",
		"CRAWL_REQUEST_BUDGET", "CRAWL_RECRAWL_HOURS", "CRAWL_CACHE_TTL_HOURS", "CRAWL_STATUSES_PER_USER",
		"CRAWL_MAX_DENIED_PER_HOST", "CRAWL_CONNECTIONS_PER_USER", "CRAWL_MAX_STORED_PEERS", "CRAWL_SKIP_BOTS",
		"CRAWL_FETCH_CONNECTIONS", "CRAWL_TIMEOUT_SECONDS", "CRAWL_USER_AGENT", "CRAWL_STUB_TTL_DAYS",
		"CRAWL_MAX_CONCURRENT_INSTANCES", "CRAWL_NETWORK_RETRIES", "CRAWL_RETRY_BACKOFF_SECONDS",
		"CRAWL_IGNORE_ROBOTS_OWN_INSTANCE", "CRAWL_INSTANCE_BLACKLIST",
		"PROFILE_STATUSES_LIMIT", "PROFILE_CONNECTIONS_LIMIT", "PROFILE_MAX_INTERESTS",
		"PROFILE_CREATE_STUBS",
		"MATCH_LANGUAGES", "MATCH_MIN_SCORE", "MATCH_TOP_N", "MATCH_HIGHLIGHT_SCORE",
		"TEXT_EXTRA_STOPWORDS", "TEXT_DICT_DIR",
		"TELEGRAM_TOKEN", "TELEGRAM_CHAT_ID", "TELEGRAM_ALERT_ON_FAILURE",
	}
	for _, key := range keys {
		t.Setenv(key, "")
	}
	dataDir := t.TempDir()
	t.Setenv("FEDIMATCH_DATA_DIR", dataDir)
	// Point ENV_FILE at a guaranteed-missing file so the real .env is never read.
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "absent.env"))
	// Defense in depth: failure alerts stay disabled even if credentials leak in.
	t.Setenv("TELEGRAM_ALERT_ON_FAILURE", "false")
	return dataDir
}

// TestMainHelp checks that the help command and its flag variants print the
// usage text and return the OK exit code.
//
// No t.Parallel: isolateMainEnv sets environment variables.
func TestMainHelp(t *testing.T) {
	isolateMainEnv(t)
	tests := []struct {
		name string
		args []string
	}{
		{name: "help command", args: []string{"help"}},
		{name: "short flag", args: []string{"-h"}},
		{name: "long flag", args: []string{"--help"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// No t.Parallel: the parent test set environment variables.
			if code := cli.Main(test.args); code != exitCodeOK {
				t.Errorf("expected exit code %d, got %d", exitCodeOK, code)
			}
		})
	}
}

// TestMainUnknownCommand checks that an unknown command returns the usage
// exit code and writes no run status file.
//
// No t.Parallel: isolateMainEnv sets environment variables.
func TestMainUnknownCommand(t *testing.T) {
	dataDir := isolateMainEnv(t)

	if code := cli.Main([]string{"bogus"}); code != exitCodeUsage {
		t.Errorf("expected exit code %d, got %d", exitCodeUsage, code)
	}
	store := storage.New(dataDir)
	if status, _, lerr := store.LoadRunStatus(); lerr != nil || status != nil {
		t.Errorf("expected no status file for a usage error, got %+v err %v", status, lerr)
	}
}

// TestMainMapsSuccess checks a full successful Main run: the maps command
// writes both map files and a OK run status, and Main returns the OK exit
// code. Everything happens in the temporary data directory.
//
// No t.Parallel: isolateMainEnv sets environment variables.
func TestMainMapsSuccess(t *testing.T) {
	dataDir := isolateMainEnv(t)

	if code := cli.Main([]string{"maps"}); code != exitCodeOK {
		t.Errorf("expected exit code %d, got %d", exitCodeOK, code)
	}
	store := storage.New(dataDir)
	for _, path := range []string{store.MapInstancesPath(), store.MapUsersPath(), store.StatusPath()} {
		if _, serr := os.Stat(path); serr != nil {
			t.Errorf("expected %s to exist: %v", path, serr)
		}
	}
	status, _, lerr := store.LoadRunStatus()
	if lerr != nil || status == nil {
		t.Fatalf("expected a run status file, got %+v err %v", status, lerr)
	}
	if !status.OK || status.Command != "maps" || status.Error != "" {
		t.Errorf("unexpected status: %+v", status)
	}
}

// TestMainMatchFailure checks the failure path of Main: without me.md the
// match command fails, Main records the failure in the run status file and
// returns the error exit code. Telegram alerting is disabled by
// isolateMainEnv, so no message is sent.
//
// No t.Parallel: isolateMainEnv sets environment variables.
func TestMainMatchFailure(t *testing.T) {
	dataDir := isolateMainEnv(t)

	if code := cli.Main([]string{"match"}); code != exitCodeError {
		t.Errorf("expected exit code %d, got %d", exitCodeError, code)
	}
	store := storage.New(dataDir)
	status, _, lerr := store.LoadRunStatus()
	if lerr != nil || status == nil {
		t.Fatalf("expected a run status file, got %+v err %v", status, lerr)
	}
	if status.OK {
		t.Errorf("expected a failed status, got %+v", status)
	}
	if !strings.Contains(status.Error, "me.md not found") {
		t.Errorf("expected the me.md error in the status, got %+v", status)
	}
}

// TestMainProfileValidationFailure checks that a configuration validation
// failure (missing FEDIMATCH_HANDLE for the profile command) fails before
// any network access: Main records the failure and returns the error exit
// code.
//
// No t.Parallel: isolateMainEnv sets environment variables.
func TestMainProfileValidationFailure(t *testing.T) {
	dataDir := isolateMainEnv(t)

	if code := cli.Main([]string{"profile"}); code != exitCodeError {
		t.Errorf("expected exit code %d, got %d", exitCodeError, code)
	}
	store := storage.New(dataDir)
	status, _, lerr := store.LoadRunStatus()
	if lerr != nil || status == nil {
		t.Fatalf("expected a run status file, got %+v err %v", status, lerr)
	}
	if status.OK {
		t.Errorf("expected a failed status, got %+v", status)
	}
	if !strings.Contains(status.Error, "FEDIMATCH_HANDLE") {
		t.Errorf("expected the handle validation error in the status, got %+v", status)
	}
}
