package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/config"
)

// validateWith loads a valid base configuration (handle and Telegram
// credentials set, everything else at defaults), applies the env overrides
// and returns the validation error for the command.
func validateWith(t *testing.T, command string, overrides map[string]string) error {
	t.Helper()
	clearEnv(t)
	t.Setenv("FEDIMATCH_HANDLE", "@owner@home.example")
	t.Setenv("TELEGRAM_TOKEN", "test-token")
	t.Setenv("TELEGRAM_CHAT_ID", "test-chat")
	for key, value := range overrides {
		t.Setenv(key, value)
	}
	cfg := config.Load()
	return cfg.Validate(command)
}

func TestValidateValidConfigAllCommands(t *testing.T) {
	commands := []string{"serve", "profile", "crawl", "maps", "match", "notify", "sitegen", "run", "bogus"}
	for _, command := range commands {
		if err := validateWith(t, command, nil); err != nil {
			t.Errorf("Validate(%q) = %v, want nil", command, err)
		}
	}
}

func TestValidateHandleRequired(t *testing.T) {
	for _, command := range []string{"profile", "crawl", "run"} {
		err := validateWith(t, command, map[string]string{"FEDIMATCH_HANDLE": ""})
		if err == nil || !strings.Contains(err.Error(), "FEDIMATCH_HANDLE") {
			t.Errorf("Validate(%q) with empty handle = %v, want FEDIMATCH_HANDLE error", command, err)
		}
	}
	// Empty handle is not an error for the other commands (FallbackWarnings
	// warns about it instead).
	for _, command := range []string{"serve", "maps", "match", "notify", "sitegen"} {
		if err := validateWith(t, command, map[string]string{"FEDIMATCH_HANDLE": ""}); err != nil {
			t.Errorf("Validate(%q) with empty handle = %v, want nil", command, err)
		}
	}
}

func TestValidateHandleInvalid(t *testing.T) {
	// A malformed handle is an error for every known command: it would
	// silently disable the own-instance robots.txt exception.
	commands := []string{"serve", "profile", "crawl", "maps", "match", "notify", "sitegen", "run"}
	for _, command := range commands {
		err := validateWith(t, command, map[string]string{"FEDIMATCH_HANDLE": "not-a-handle"})
		if err == nil || !strings.Contains(err.Error(), "FEDIMATCH_HANDLE") {
			t.Errorf("Validate(%q) with invalid handle = %v, want FEDIMATCH_HANDLE error", command, err)
		}
	}
	// Unknown commands still skip validation (usage error takes precedence).
	if err := validateWith(t, "bogus", map[string]string{"FEDIMATCH_HANDLE": "not-a-handle"}); err != nil {
		t.Errorf("Validate(bogus) with invalid handle = %v, want nil", err)
	}
}

func TestValidateDictDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "words.txt")
	if err := os.WriteFile(file, []byte("word\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	// Hard error for every command that builds text vectors.
	for _, command := range []string{"profile", "crawl", "match", "notify", "sitegen", "run"} {
		err := validateWith(t, command, map[string]string{"TEXT_DICT_DIR": file})
		if err == nil || !strings.Contains(err.Error(), "TEXT_DICT_DIR") {
			t.Errorf("Validate(%q) with TEXT_DICT_DIR as file = %v, want error", command, err)
		}
	}
	// Not an error where the directory is unused (FallbackWarnings warns).
	for _, command := range []string{"serve", "maps"} {
		if err := validateWith(t, command, map[string]string{"TEXT_DICT_DIR": file}); err != nil {
			t.Errorf("Validate(%q) with unused bad TEXT_DICT_DIR = %v, want nil", command, err)
		}
	}
	// A missing directory also errors where the directory is used.
	missing := filepath.Join(file, "missing")
	err := validateWith(t, "crawl", map[string]string{"TEXT_DICT_DIR": missing})
	if err == nil || !strings.Contains(err.Error(), "TEXT_DICT_DIR") {
		t.Errorf("Validate(crawl) with missing TEXT_DICT_DIR = %v, want error", err)
	}
}

func TestValidateProxies(t *testing.T) {
	// Hard error for serve, the only consumer of the trusted proxies.
	err := validateWith(t, "serve", map[string]string{"TRUSTED_PROXIES": "not-a-cidr"})
	if err == nil || !strings.Contains(err.Error(), "TRUSTED_PROXIES") {
		t.Errorf("Validate(serve) with invalid TRUSTED_PROXIES = %v, want error", err)
	}
	// Not an error for the other commands (FallbackWarnings warns instead).
	for _, command := range []string{"profile", "crawl", "maps", "match", "notify", "sitegen", "run"} {
		if verr := validateWith(t, command, map[string]string{"TRUSTED_PROXIES": "not-a-cidr"}); verr != nil {
			t.Errorf("Validate(%q) with unused bad TRUSTED_PROXIES = %v, want nil", command, verr)
		}
	}
	// A valid CIDR passes for serve.
	if verr := validateWith(t, "serve", map[string]string{"TRUSTED_PROXIES": "10.0.0.0/8"}); verr != nil {
		t.Errorf("Validate(serve) with valid TRUSTED_PROXIES = %v, want nil", verr)
	}
}

func TestValidateTelegramCredentials(t *testing.T) {
	err := validateWith(t, "notify", map[string]string{"TELEGRAM_TOKEN": "", "TELEGRAM_CHAT_ID": ""})
	if err == nil {
		t.Fatal("expected error for notify without Telegram credentials")
	}
	for _, want := range []string{"TELEGRAM_TOKEN", "TELEGRAM_CHAT_ID"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %s, got %v", want, err)
		}
	}
	// Only the chat ID missing.
	err = validateWith(t, "notify", map[string]string{"TELEGRAM_CHAT_ID": ""})
	if err == nil || strings.Contains(err.Error(), "TELEGRAM_TOKEN") ||
		!strings.Contains(err.Error(), "TELEGRAM_CHAT_ID") {
		t.Errorf("expected only a TELEGRAM_CHAT_ID error, got %v", err)
	}
	// Other commands do not require credentials (failure alerts are best effort).
	for _, command := range []string{"serve", "profile", "crawl", "maps", "match", "sitegen", "run"} {
		overrides := map[string]string{"TELEGRAM_TOKEN": "", "TELEGRAM_CHAT_ID": ""}
		if verr := validateWith(t, command, overrides); verr != nil {
			t.Errorf("Validate(%q) without Telegram credentials = %v, want nil", command, verr)
		}
	}
}

func TestValidatePort(t *testing.T) {
	tests := []struct {
		name    string
		port    string
		wantErr bool
	}{
		{name: "valid", port: "8080", wantErr: false},
		{name: "max port", port: "65535", wantErr: false},
		{name: "empty uses default", port: "", wantErr: false},
		{name: "not a number", port: "abc", wantErr: true},
		{name: "zero", port: "0", wantErr: true},
		{name: "negative", port: "-1", wantErr: true},
		{name: "too large", port: "65536", wantErr: true},
		{name: "float", port: "80.5", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateWith(t, "serve", map[string]string{"PORT": test.port})
			if (err != nil) != test.wantErr {
				t.Errorf("Validate(serve) with PORT=%q error = %v, wantErr %t", test.port, err, test.wantErr)
			}
			if test.wantErr && err != nil && !strings.Contains(err.Error(), "PORT") {
				t.Errorf("error should name PORT, got %v", err)
			}
		})
	}
	// PORT is only validated for serve.
	if err := validateWith(t, "maps", map[string]string{"PORT": "abc"}); err != nil {
		t.Errorf("Validate(maps) with invalid PORT = %v, want nil", err)
	}
}

func TestValidateBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		wantErr bool
	}{
		{name: "default", baseURL: "", wantErr: false},
		{name: "https", baseURL: "https://fedimatch.example", wantErr: false},
		{name: "with port", baseURL: "http://localhost:8080", wantErr: false},
		{name: "missing scheme", baseURL: "localhost:8080", wantErr: true},
		{name: "wrong scheme", baseURL: "ftp://example.com", wantErr: true},
		{name: "no host", baseURL: "http://", wantErr: true},
		{name: "unparseable", baseURL: "http://[::1", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, command := range []string{"serve", "notify", "sitegen", "run"} {
				err := validateWith(t, command, map[string]string{"WEB_BASE_URL": test.baseURL})
				if (err != nil) != test.wantErr {
					t.Errorf("Validate(%q) with WEB_BASE_URL=%q error = %v, wantErr %t",
						command, test.baseURL, err, test.wantErr)
				}
			}
		})
	}
	// WEB_BASE_URL is not validated for commands that do not build URLs.
	for _, command := range []string{"profile", "crawl", "maps", "match"} {
		if err := validateWith(t, command, map[string]string{"WEB_BASE_URL": "ftp://example.com"}); err != nil {
			t.Errorf("Validate(%q) with unused bad WEB_BASE_URL = %v, want nil", command, err)
		}
	}
}

func TestValidateMinScore(t *testing.T) {
	tests := []struct {
		name     string
		minScore string
		wantErr  bool
	}{
		{name: "default", minScore: "", wantErr: false},
		{name: "valid", minScore: "0.5", wantErr: false},
		{name: "zero", minScore: "0", wantErr: false},
		{name: "one", minScore: "1", wantErr: false},
		{name: "above one", minScore: "2", wantErr: true},
		{name: "NaN", minScore: "NaN", wantErr: true},
		{name: "positive infinity", minScore: "+Inf", wantErr: true},
		{name: "negative falls back to default", minScore: "-1", wantErr: false},
		{name: "unparseable falls back to default", minScore: "abc", wantErr: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateWith(t, "notify", map[string]string{"MATCH_MIN_SCORE": test.minScore})
			if (err != nil) != test.wantErr {
				t.Errorf("Validate(notify) with MATCH_MIN_SCORE=%q error = %v, wantErr %t",
					test.minScore, err, test.wantErr)
			}
			if test.wantErr && err != nil && !strings.Contains(err.Error(), "MATCH_MIN_SCORE") {
				t.Errorf("error should name MATCH_MIN_SCORE, got %v", err)
			}
		})
	}
	// MATCH_MIN_SCORE is validated for notify, match and run.
	for _, command := range []string{"match", "run"} {
		err := validateWith(t, command, map[string]string{"MATCH_MIN_SCORE": "2"})
		if err == nil || !strings.Contains(err.Error(), "MATCH_MIN_SCORE") {
			t.Errorf("Validate(%q) with out-of-range MATCH_MIN_SCORE = %v, want error", command, err)
		}
	}
	// Not validated where the score is unused (FallbackWarnings covers
	// silent fallbacks there).
	for _, command := range []string{"serve", "profile", "crawl", "maps", "sitegen"} {
		if err := validateWith(t, command, map[string]string{"MATCH_MIN_SCORE": "2"}); err != nil {
			t.Errorf("Validate(%q) with unused out-of-range MATCH_MIN_SCORE = %v, want nil", command, err)
		}
	}
}

func TestValidateHighlightScore(t *testing.T) {
	// Validated for notify, sitegen and run.
	for _, command := range []string{"notify", "sitegen", "run"} {
		err := validateWith(t, command, map[string]string{"MATCH_HIGHLIGHT_SCORE": "1.5"})
		if err == nil || !strings.Contains(err.Error(), "MATCH_HIGHLIGHT_SCORE") {
			t.Errorf("Validate(%q) with out-of-range highlight score = %v, want error", command, err)
		}
		if verr := validateWith(t, command, map[string]string{"MATCH_HIGHLIGHT_SCORE": "0.8"}); verr != nil {
			t.Errorf("Validate(%q) with valid highlight score = %v, want nil", command, verr)
		}
	}
	// Not validated where the threshold is unused.
	for _, command := range []string{"serve", "profile", "crawl", "maps", "match"} {
		if err := validateWith(t, command, map[string]string{"MATCH_HIGHLIGHT_SCORE": "1.5"}); err != nil {
			t.Errorf("Validate(%q) with unused out-of-range highlight score = %v, want nil", command, err)
		}
	}
}

func TestValidateCollectsAllProblems(t *testing.T) {
	err := validateWith(t, "run", map[string]string{
		"FEDIMATCH_HANDLE":      "",
		"WEB_BASE_URL":          "ftp://example.com",
		"MATCH_HIGHLIGHT_SCORE": "2",
	})
	if err == nil {
		t.Fatal("expected joined validation error")
	}
	for _, want := range []string{"FEDIMATCH_HANDLE", "WEB_BASE_URL", "MATCH_HIGHLIGHT_SCORE"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("joined error should mention %s, got %v", want, err)
		}
	}
}
