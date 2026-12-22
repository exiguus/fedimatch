package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/config"
)

// warningsWith applies the env overrides on top of a valid base configuration
// (handle and Telegram credentials set, everything else at defaults) and
// returns the fallback warnings for the command.
func warningsWith(t *testing.T, command string, overrides map[string]string) []error {
	t.Helper()
	clearEnv(t)
	t.Setenv("FEDIMATCH_HANDLE", "@owner@home.example")
	t.Setenv("TELEGRAM_TOKEN", "test-token")
	t.Setenv("TELEGRAM_CHAT_ID", "test-chat")
	for key, value := range overrides {
		t.Setenv(key, value)
	}
	return config.FallbackWarnings(command)
}

// hasWarning reports whether any warning mentions the given key.
func hasWarning(warnings []error, key string) bool {
	for _, warning := range warnings {
		if strings.Contains(warning.Error(), key) {
			return true
		}
	}
	return false
}

func TestFallbackWarningsValidConfig(t *testing.T) {
	commands := []string{"serve", "profile", "crawl", "maps", "match", "notify", "sitegen", "run"}
	for _, command := range commands {
		if warnings := warningsWith(t, command, nil); len(warnings) != 0 {
			t.Errorf("FallbackWarnings(%q) = %v, want none", command, warnings)
		}
	}
	// Unknown commands yield nil (usage error takes precedence).
	if warnings := warningsWith(t, "bogus", map[string]string{"CRAWL_DELAY_SECONDS": "abc"}); warnings != nil {
		t.Errorf("FallbackWarnings(bogus) = %v, want nil", warnings)
	}
}

func TestFallbackWarningsLimitFallbacks(t *testing.T) {
	tests := []struct {
		name        string
		key         string
		value       string
		wantWarning bool
	}{
		{name: "unparseable seconds", key: "CRAWL_DELAY_SECONDS", value: "abc", wantWarning: true},
		{name: "negative seconds", key: "CRAWL_DELAY_SECONDS", value: "-1", wantWarning: true},
		{name: "valid seconds", key: "CRAWL_DELAY_SECONDS", value: "3", wantWarning: false},
		{name: "empty means default", key: "CRAWL_DELAY_SECONDS", value: "", wantWarning: false},
		{name: "zero int falls back", key: "CRAWL_REQUEST_BUDGET", value: "0", wantWarning: true},
		{name: "zero retries is valid", key: "CRAWL_NETWORK_RETRIES", value: "0", wantWarning: false},
		{name: "negative retries falls back", key: "CRAWL_NETWORK_RETRIES", value: "-1", wantWarning: true},
		{name: "zero hours is valid", key: "CRAWL_CACHE_TTL_HOURS", value: "0", wantWarning: false},
		{name: "unparseable bool", key: "CRAWL_SKIP_BOTS", value: "notabool", wantWarning: true},
		{name: "valid bool", key: "CRAWL_SKIP_BOTS", value: "false", wantWarning: false},
		{name: "negative float", key: "RATE_LIMIT_RPS", value: "-1", wantWarning: true},
		{name: "unparseable top n", key: "MATCH_TOP_N", value: "xyz", wantWarning: true},
		{name: "unparseable min score", key: "MATCH_MIN_SCORE", value: "abc", wantWarning: true},
		{name: "NaN does not fall back", key: "MATCH_MIN_SCORE", value: "NaN", wantWarning: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			warnings := warningsWith(t, "crawl", map[string]string{test.key: test.value})
			if got := hasWarning(warnings, test.key); got != test.wantWarning {
				t.Errorf("FallbackWarnings(crawl) with %s=%q: warning = %t, want %t (warnings: %v)",
					test.key, test.value, got, test.wantWarning, warnings)
			}
		})
	}
}

// TestFallbackWarningsProxies checks that bad TRUSTED_PROXIES is a hard error
// for serve (no warning) and a warning for the commands that do not use it.
func TestFallbackWarningsProxies(t *testing.T) {
	overrides := map[string]string{"TRUSTED_PROXIES": "not-a-cidr"}
	if warnings := warningsWith(t, "serve", overrides); hasWarning(warnings, "TRUSTED_PROXIES") {
		t.Errorf("serve must not warn about proxies (Validate errors instead): %v", warnings)
	}
	for _, command := range []string{"crawl", "maps", "match"} {
		if warnings := warningsWith(t, command, overrides); !hasWarning(warnings, "TRUSTED_PROXIES") {
			t.Errorf("FallbackWarnings(%q) should warn about unused bad proxies", command)
		}
	}
}

// TestFallbackWarningsDictDir checks that a bad TEXT_DICT_DIR is a hard error
// where vectors are built (no warning) and a warning elsewhere.
func TestFallbackWarningsDictDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "words.txt")
	if err := os.WriteFile(file, []byte("word\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	overrides := map[string]string{"TEXT_DICT_DIR": file}
	if warnings := warningsWith(t, "profile", overrides); hasWarning(warnings, "TEXT_DICT_DIR") {
		t.Errorf("profile must not warn about dict dir (Validate errors instead): %v", warnings)
	}
	for _, command := range []string{"serve", "maps"} {
		if warnings := warningsWith(t, command, overrides); !hasWarning(warnings, "TEXT_DICT_DIR") {
			t.Errorf("FallbackWarnings(%q) should warn about unused bad dict dir", command)
		}
	}
}

// TestFallbackWarningsEmptyHandle checks that an unset handle is a hard error
// for profile/crawl/run (no warning) and a warning for the other commands.
func TestFallbackWarningsEmptyHandle(t *testing.T) {
	overrides := map[string]string{"FEDIMATCH_HANDLE": ""}
	for _, command := range []string{"profile", "crawl", "run"} {
		if warnings := warningsWith(t, command, overrides); hasWarning(warnings, "FEDIMATCH_HANDLE") {
			t.Errorf("%s must not warn about empty handle (Validate errors instead): %v", command, warnings)
		}
	}
	for _, command := range []string{"serve", "maps", "match", "notify", "sitegen"} {
		if warnings := warningsWith(t, command, overrides); !hasWarning(warnings, "FEDIMATCH_HANDLE") {
			t.Errorf("FallbackWarnings(%q) should warn about unset handle", command)
		}
	}
}
