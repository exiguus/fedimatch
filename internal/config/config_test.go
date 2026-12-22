package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/version"
)

// clearEnv sets all known keys to empty (which means "use default").
func clearEnv(t *testing.T) {
	t.Helper()
	keys := []string{
		"FEDIMATCH_HANDLE", "FEDIMATCH_DATA_DIR",
		"PORT", "RATE_LIMIT_RPS", "RATE_LIMIT_BURST", "WEB_BASE_URL", "TRUSTED_PROXIES",
		"CRAWL_MAX_INSTANCES_PER_RUN", "CRAWL_MAX_USERS_PER_INSTANCE",
		"CRAWL_DELAY_SECONDS", "CRAWL_JITTER_SECONDS", "CRAWL_BETWEEN_INSTANCES_SECONDS",
		"CRAWL_REQUEST_BUDGET", "CRAWL_RECRAWL_HOURS", "CRAWL_CACHE_TTL_HOURS", "CRAWL_STATUSES_PER_USER",
		"CRAWL_MAX_DENIED_PER_HOST", "CRAWL_CONNECTIONS_PER_USER", "CRAWL_MAX_STORED_PEERS", "CRAWL_SKIP_BOTS",
		"CRAWL_FETCH_CONNECTIONS", "CRAWL_TIMEOUT_SECONDS", "CRAWL_USER_AGENT", "CRAWL_STUB_TTL_DAYS",
		"CRAWL_MAX_CONCURRENT_INSTANCES",
		"CRAWL_NETWORK_RETRIES", "CRAWL_RETRY_BACKOFF_SECONDS",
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
}

func TestLoadDefaults(t *testing.T) {
	clearEnv(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.Web.Port != "8080" {
		t.Errorf("Port: expected 8080, got %q", cfg.Web.Port)
	}
	if cfg.Crawl.MaxInstancesPerRun != config.HardCapInstancesPerRun {
		t.Errorf("MaxInstancesPerRun: expected %d, got %d",
			config.HardCapInstancesPerRun, cfg.Crawl.MaxInstancesPerRun)
	}
	if cfg.Crawl.MaxUsersPerInstance != config.HardCapUsersPerInstance {
		t.Errorf("MaxUsersPerInstance: expected %d, got %d",
			config.HardCapUsersPerInstance, cfg.Crawl.MaxUsersPerInstance)
	}
	if cfg.Crawl.Delay != 3*time.Second {
		t.Errorf("Delay: expected 3s, got %v", cfg.Crawl.Delay)
	}
	if cfg.Crawl.RecrawlInterval != 168*time.Hour {
		t.Errorf("RecrawlInterval: expected 168h, got %v", cfg.Crawl.RecrawlInterval)
	}
	if cfg.Crawl.CacheTTL != 672*time.Hour {
		t.Errorf("CacheTTL: expected 672h (4 weeks), got %v", cfg.Crawl.CacheTTL)
	}
	if cfg.Crawl.MaxDeniedPerHost != 3 {
		t.Errorf("MaxDeniedPerHost: expected 3, got %d", cfg.Crawl.MaxDeniedPerHost)
	}
	if cfg.Crawl.UserAgent != version.UserAgent {
		t.Errorf("UserAgent: expected version default %q, got %q", version.UserAgent, cfg.Crawl.UserAgent)
	}
	if cfg.Crawl.StubTTL != 30*24*time.Hour {
		t.Errorf("StubTTL: expected 30 days, got %v", cfg.Crawl.StubTTL)
	}
	if cfg.Crawl.MaxConcurrentInstances != 3 {
		t.Errorf("MaxConcurrentInstances: expected 3, got %d", cfg.Crawl.MaxConcurrentInstances)
	}
	if cfg.Crawl.NetworkRetries != 2 {
		t.Errorf("NetworkRetries: expected 2, got %d", cfg.Crawl.NetworkRetries)
	}
	if cfg.Crawl.RetryBackoff != 5*time.Second {
		t.Errorf("RetryBackoff: expected 5s, got %v", cfg.Crawl.RetryBackoff)
	}
	if !cfg.Crawl.SkipBots || !cfg.Crawl.FetchConnections || !cfg.Profile.CreateStubs {
		t.Errorf("expected boolean defaults to be true: %+v", cfg.Crawl)
	}
	if len(cfg.Match.Languages) != 2 || cfg.Match.Languages[0] != "en" || cfg.Match.Languages[1] != "de" {
		t.Errorf("Languages: expected [en de], got %v", cfg.Match.Languages)
	}
	if cfg.Match.MinScore != 0.10 {
		t.Errorf("MinScore: expected 0.10, got %v", cfg.Match.MinScore)
	}
	if cfg.DataDir != "./data" {
		t.Errorf("DataDir: expected ./data, got %q", cfg.DataDir)
	}
	if !cfg.Telegram.AlertOnFailure {
		t.Errorf("AlertOnFailure: expected default true")
	}
}

func TestLoadOverrides(t *testing.T) {
	clearEnv(t)
	t.Setenv("PORT", "9090")
	t.Setenv("CRAWL_DELAY_SECONDS", "7.5")
	t.Setenv("CRAWL_SKIP_BOTS", "false")
	t.Setenv("CRAWL_MAX_INSTANCES_PER_RUN", "3")
	t.Setenv("MATCH_LANGUAGES", "en, fr ,de")
	t.Setenv("MATCH_MIN_SCORE", "0.25")
	t.Setenv("CRAWL_USER_AGENT", "test-agent/1.0")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.Web.Port != "9090" {
		t.Errorf("Port: expected 9090, got %q", cfg.Web.Port)
	}
	if cfg.Crawl.Delay != 7500*time.Millisecond {
		t.Errorf("Delay: expected 7.5s, got %v", cfg.Crawl.Delay)
	}
	if cfg.Crawl.UserAgent != "test-agent/1.0" {
		t.Errorf("UserAgent: expected env override, got %q", cfg.Crawl.UserAgent)
	}
	if cfg.Crawl.SkipBots {
		t.Errorf("SkipBots: expected false")
	}
	if cfg.Crawl.MaxInstancesPerRun != 3 {
		t.Errorf("MaxInstancesPerRun: expected 3 (lowered), got %d", cfg.Crawl.MaxInstancesPerRun)
	}
	if len(cfg.Match.Languages) != 3 || cfg.Match.Languages[1] != "fr" {
		t.Errorf("Languages: expected [en fr de], got %v", cfg.Match.Languages)
	}
	if cfg.Match.MinScore != 0.25 {
		t.Errorf("MinScore: expected 0.25, got %v", cfg.Match.MinScore)
	}
}

func TestLoadHardCaps(t *testing.T) {
	clearEnv(t)
	t.Setenv("CRAWL_MAX_INSTANCES_PER_RUN", "99")
	t.Setenv("CRAWL_MAX_USERS_PER_INSTANCE", "50")
	t.Setenv("CRAWL_MAX_CONCURRENT_INSTANCES", "99")
	t.Setenv("CRAWL_NETWORK_RETRIES", "99")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.Crawl.MaxInstancesPerRun != config.HardCapInstancesPerRun {
		t.Errorf("expected clamp to %d, got %d",
			config.HardCapInstancesPerRun, cfg.Crawl.MaxInstancesPerRun)
	}
	if cfg.Crawl.MaxUsersPerInstance != config.HardCapUsersPerInstance {
		t.Errorf("expected clamp to %d, got %d",
			config.HardCapUsersPerInstance, cfg.Crawl.MaxUsersPerInstance)
	}
	if cfg.Crawl.MaxConcurrentInstances != config.HardCapConcurrentInstances {
		t.Errorf("expected clamp to %d, got %d",
			config.HardCapConcurrentInstances, cfg.Crawl.MaxConcurrentInstances)
	}
	if cfg.Crawl.NetworkRetries != config.HardCapNetworkRetries {
		t.Errorf("expected clamp to %d, got %d",
			config.HardCapNetworkRetries, cfg.Crawl.NetworkRetries)
	}
}

func TestLoadOwnInstanceDomain(t *testing.T) {
	clearEnv(t)
	t.Setenv("FEDIMATCH_HANDLE", "@owner@home.example")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.Crawl.OwnDomain != "home.example" {
		t.Errorf("OwnDomain: expected home.example, got %q", cfg.Crawl.OwnDomain)
	}
	if !cfg.Crawl.IgnoreRobotsOwnInstance {
		t.Errorf("IgnoreRobotsOwnInstance: expected default true")
	}
}

func TestLoadOwnInstanceDomainInvalidHandle(t *testing.T) {
	clearEnv(t)
	t.Setenv("FEDIMATCH_HANDLE", "not-a-handle")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.Crawl.OwnDomain != "" {
		t.Errorf("OwnDomain: expected empty for invalid handle, got %q", cfg.Crawl.OwnDomain)
	}
}

func TestLoadInvalidValuesFallBack(t *testing.T) {
	clearEnv(t)
	t.Setenv("CRAWL_DELAY_SECONDS", "abc")
	t.Setenv("CRAWL_REQUEST_BUDGET", "-5")
	t.Setenv("RATE_LIMIT_RPS", "xyz")
	t.Setenv("CRAWL_SKIP_BOTS", "notabool")
	t.Setenv("CRAWL_RECRAWL_HOURS", "-1")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.Crawl.Delay != 3*time.Second {
		t.Errorf("Delay: expected default 3s, got %v", cfg.Crawl.Delay)
	}
	if cfg.Crawl.RequestBudget != 100 {
		t.Errorf("RequestBudget: expected default 100, got %d", cfg.Crawl.RequestBudget)
	}
	if cfg.Crawl.RecrawlInterval != 168*time.Hour {
		t.Errorf("RecrawlInterval: expected default 168h, got %v", cfg.Crawl.RecrawlInterval)
	}
	if cfg.Crawl.CacheTTL != 672*time.Hour {
		t.Errorf("CacheTTL: expected default 672h, got %v", cfg.Crawl.CacheTTL)
	}
	if cfg.Crawl.MaxDeniedPerHost != 3 {
		t.Errorf("MaxDeniedPerHost: expected default 3, got %d", cfg.Crawl.MaxDeniedPerHost)
	}
	if cfg.Web.RateLimitRPS != 10.0 {
		t.Errorf("RateLimitRPS: expected default 10, got %v", cfg.Web.RateLimitRPS)
	}
	if !cfg.Crawl.SkipBots {
		t.Errorf("SkipBots: expected default true")
	}
}

func TestBlacklisted(t *testing.T) {
	t.Parallel()
	cfg := config.CrawlConfig{
		MaxInstancesPerRun: 0, MaxUsersPerInstance: 0, Delay: 0, Jitter: 0,
		BetweenInstances: 0, RequestBudget: 0, RecrawlInterval: 0, CacheTTL: 0, MaxDeniedPerHost: 0, StatusesPerUser: 0,
		ConnectionsPerUser: 0, MaxStoredPeers: 0, SkipBots: false, FetchConnections: false,
		Timeout: 0, UserAgent: "", OwnDomain: "", IgnoreRobotsOwnInstance: false,
		InstanceBlacklist: []string{"trolls.example"}, StubTTL: 0, MaxConcurrentInstances: 0,
		NetworkRetries: 0, RetryBackoff: 0,
	}
	tests := []struct {
		name   string
		domain string
		want   bool
	}{
		{name: "exact match", domain: "trolls.example", want: true},
		{name: "subdomain", domain: "32903.trolls.example", want: true},
		{name: "deep subdomain", domain: "8nddo8r8j8e.trolls.example", want: true},
		{name: "case insensitive", domain: "ABC.Trolls.Example", want: true},
		{name: "other domain", domain: "example.com", want: false},
		{name: "no dot boundary", domain: "nottrolls.example", want: false},
		{name: "empty domain", domain: "", want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := cfg.Blacklisted(test.domain); got != test.want {
				t.Errorf("Blacklisted(%q) = %t, want %t", test.domain, got, test.want)
			}
		})
	}
	// An empty blacklist matches nothing.
	empty := config.CrawlConfig{
		MaxInstancesPerRun: 0, MaxUsersPerInstance: 0, Delay: 0, Jitter: 0,
		BetweenInstances: 0, RequestBudget: 0, RecrawlInterval: 0, CacheTTL: 0, MaxDeniedPerHost: 0, StatusesPerUser: 0,
		ConnectionsPerUser: 0, MaxStoredPeers: 0, SkipBots: false, FetchConnections: false,
		Timeout: 0, UserAgent: "", OwnDomain: "", IgnoreRobotsOwnInstance: false,
		InstanceBlacklist: nil, StubTTL: 0, MaxConcurrentInstances: 0,
		NetworkRetries: 0, RetryBackoff: 0,
	}
	if empty.Blacklisted("trolls.example") {
		t.Errorf("empty blacklist must not match")
	}
}

func TestLoadDictDir(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()
	t.Setenv("TEXT_DICT_DIR", dir)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.Text.DictDir != dir {
		t.Errorf("DictDir: expected %q, got %q", dir, cfg.Text.DictDir)
	}
}

func TestLoadDictDirInvalid(t *testing.T) {
	clearEnv(t)
	file := filepath.Join(t.TempDir(), "words.txt")
	if err := os.WriteFile(file, []byte("word\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	t.Setenv("TEXT_DICT_DIR", file)
	if _, err := config.Load(); err == nil {
		t.Errorf("expected error when TEXT_DICT_DIR is a file")
	}
	t.Setenv("TEXT_DICT_DIR", filepath.Join(file, "missing"))
	if _, err := config.Load(); err == nil {
		t.Errorf("expected error when TEXT_DICT_DIR does not exist")
	}
}
