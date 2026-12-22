package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/version"
)

// Hard caps for crawling gentleness (see AGENT.md). Configuration may lower
// these limits, never raise them; Load() clamps the values accordingly.
const (
	HardCapInstancesPerRun     = 10
	HardCapUsersPerInstance    = 10
	HardCapConcurrentInstances = 5
	HardCapNetworkRetries      = 5
)

// Default values for all configuration keys. Empty, invalid or negative
// environment values fall back to these defaults.
const (
	defaultPort                = "8080"
	defaultRateLimitRPS        = 10.0
	defaultRateLimitBurst      = 20
	defaultDataDir             = "./data"
	defaultWebBaseURL          = "http://localhost:8080"
	defaultCrawlInstances      = HardCapInstancesPerRun
	defaultCrawlUsers          = HardCapUsersPerInstance
	defaultCrawlDelay          = 3 * time.Second
	defaultCrawlJitter         = 2 * time.Second
	defaultCrawlBetween        = 5 * time.Second
	defaultCrawlBudget         = 100
	defaultCrawlRecrawl        = 168 * time.Hour
	defaultCrawlCacheTTL       = 672 * time.Hour // 4 weeks
	defaultCrawlMaxDenied      = 3
	defaultCrawlStubTTL        = 30 * 24 * time.Hour // 30 days
	defaultCrawlConcurrent     = 3
	defaultCrawlNetRetries     = 2
	defaultCrawlRetryBackoff   = 5 * time.Second
	defaultCrawlStatuses       = 5
	defaultCrawlConnections    = 5
	defaultCrawlMaxPeers       = 50
	defaultCrawlTimeout        = 15 * time.Second
	defaultCrawlUserAgent      = version.UserAgent
	defaultIgnoreRobotsOwn     = true
	defaultProfileStatuses     = 40
	defaultProfileConnections  = 80
	defaultProfileInterests    = 50
	defaultMatchMinScore       = 0.10
	defaultMatchTopN           = 20
	defaultMatchLanguages      = "en,de"
	defaultMatchHighlightScore = 0.8
	defaultTelegramAlert       = true
)

// Config holds the whole application configuration, loaded from the
// environment (see .env.example for the full reference).
type Config struct {
	Handle   string
	DataDir  string
	Web      WebConfig
	Crawl    CrawlConfig
	Profile  ProfileConfig
	Match    MatchConfig
	Text     TextConfig
	Telegram TelegramConfig
}

// TextConfig configures tokenization: additional user-provided stopwords
// that carry no interest signal (merged into the built-in lists) and an
// optional override directory with further word lists (TEXT_DICT_DIR).
type TextConfig struct {
	ExtraStopwords []string
	DictDir        string
}

// WebConfig configures the HTTP server.
type WebConfig struct {
	Port           string
	RateLimitRPS   float64
	RateLimitBurst int
	BaseURL        string
	TrustedProxies []*net.IPNet
}

// CrawlConfig configures the polite fediverse crawler. All limits are hard
// capped by HardCapInstancesPerRun / HardCapUsersPerInstance.
type CrawlConfig struct {
	MaxInstancesPerRun  int
	MaxUsersPerInstance int
	Delay               time.Duration
	Jitter              time.Duration
	BetweenInstances    time.Duration
	RequestBudget       int
	RecrawlInterval     time.Duration
	CacheTTL            time.Duration
	// MaxDeniedPerHost skips a host for the rest of the run after this many
	// HTTP 401/403 responses (access denied). Values <= 0 disable the check.
	MaxDeniedPerHost int
	// StubTTL is the age after which never-crawled stub profiles (users and
	// instances) are deleted at the start of a crawl run. Zero disables
	// pruning.
	StubTTL time.Duration
	// MaxConcurrentInstances is the number of instances crawled in parallel.
	// Requests to the same host stay serial regardless of this value; it only
	// controls how many different hosts are contacted at once. Capped by
	// HardCapConcurrentInstances.
	MaxConcurrentInstances int
	// NetworkRetries is the number of times a request that failed with a
	// transient network error (connection refused/reset, truncated read,
	// temporary DNS failure) is retried with exponential backoff before
	// giving up. HTTP status errors, timeouts and context cancellation are
	// never retried. Zero disables retries. Capped by HardCapNetworkRetries.
	NetworkRetries int
	// RetryBackoff is the base wait before the first retry; it doubles with
	// every further attempt. The per-host delay remains the minimum spacing
	// between any two requests, so a backoff smaller than the delay changes
	// nothing.
	RetryBackoff            time.Duration
	StatusesPerUser         int
	ConnectionsPerUser      int
	MaxStoredPeers          int
	SkipBots                bool
	FetchConnections        bool
	Timeout                 time.Duration
	UserAgent               string
	OwnDomain               string
	IgnoreRobotsOwnInstance bool
	// InstanceBlacklist holds domain suffixes that must never be crawled,
	// profiled or matched. An entry matches the domain itself and all its
	// subdomains (see Blacklisted).
	InstanceBlacklist []string
}

// ProfileConfig configures the owner profile refresh.
type ProfileConfig struct {
	StatusesLimit    int
	ConnectionsLimit int
	MaxInterests     int
	CreateStubs      bool
}

// MatchConfig configures the matching algorithm.
type MatchConfig struct {
	Languages         []string
	MinScore          float64
	TopN              int
	HighlightMinScore float64
}

// TelegramConfig holds the Telegram bot credentials (sensitive, .env only).
type TelegramConfig struct {
	Token  string
	ChatID string
	// AlertOnFailure sends a Telegram message to the owner when a command
	// fails (TELEGRAM_ALERT_ON_FAILURE, default true).
	AlertOnFailure bool
}

// Load reads the configuration from the environment. Empty, invalid or
// negative values fall back to the defaults (see the getters below). Problems
// that must not stay silent are reported separately: Validate returns hard
// errors for the values a command relies on, and FallbackWarnings returns
// warnings for silent fallbacks and invalid-but-unused settings.
func Load() Config {
	cfg := Config{
		Handle:  os.Getenv("FEDIMATCH_HANDLE"),
		DataDir: getEnv("FEDIMATCH_DATA_DIR", defaultDataDir),
		Web:     loadWeb(),
		Crawl:   loadCrawl(),
		Profile: loadProfile(),
		Match:   loadMatch(),
		Text: TextConfig{
			ExtraStopwords: getList("TEXT_EXTRA_STOPWORDS", ""),
			DictDir:        getEnv("TEXT_DICT_DIR", ""),
		},
		Telegram: TelegramConfig{
			Token:          os.Getenv("TELEGRAM_TOKEN"),
			ChatID:         os.Getenv("TELEGRAM_CHAT_ID"),
			AlertOnFailure: getBool("TELEGRAM_ALERT_ON_FAILURE", defaultTelegramAlert),
		},
	}
	// Hard caps: configuration may lower the gentleness limits, never raise them.
	cfg.Crawl.MaxInstancesPerRun = min(cfg.Crawl.MaxInstancesPerRun, HardCapInstancesPerRun)
	cfg.Crawl.MaxUsersPerInstance = min(cfg.Crawl.MaxUsersPerInstance, HardCapUsersPerInstance)
	cfg.Crawl.MaxConcurrentInstances = min(cfg.Crawl.MaxConcurrentInstances, HardCapConcurrentInstances)
	cfg.Crawl.NetworkRetries = min(cfg.Crawl.NetworkRetries, HardCapNetworkRetries)

	// Proxy parse problems are reported by Validate (serve) and
	// FallbackWarnings (all other commands), not here.
	proxies, _ := LoadTrustedProxies()
	cfg.Web.TrustedProxies = proxies
	cfg.Crawl.OwnDomain = ownDomain(cfg.Handle)
	return cfg
}

// validateDictDir checks that the optional word-list override directory
// (TEXT_DICT_DIR) is usable; an empty dir is valid (no overrides). Validate
// reports the error as a hard failure for the commands that build text
// vectors; FallbackWarnings warns about it for the others.
func validateDictDir(dir string) error {
	if dir == "" {
		return nil
	}
	//nolint:gosec // G703: TEXT_DICT_DIR is an operator-configured path from .env, not untrusted input.
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("TEXT_DICT_DIR: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("TEXT_DICT_DIR %q is not a directory", dir)
	}
	return nil
}

// ownDomain extracts the home instance domain from the owner handle. An
// empty or invalid handle yields an empty domain, which disables the
// own-instance robots.txt exception.
func ownDomain(handle string) string {
	_, domain, err := model.ParseHandle(handle)
	if err != nil {
		return ""
	}
	return domain
}

// loadWeb reads the HTTP server configuration.
func loadWeb() WebConfig {
	return WebConfig{
		Port:           getEnv("PORT", defaultPort),
		RateLimitRPS:   getFloat("RATE_LIMIT_RPS", defaultRateLimitRPS),
		RateLimitBurst: getInt("RATE_LIMIT_BURST", defaultRateLimitBurst),
		BaseURL:        getEnv("WEB_BASE_URL", defaultWebBaseURL),
		TrustedProxies: nil,
	}
}

// loadCrawl reads the crawler configuration.
func loadCrawl() CrawlConfig {
	return CrawlConfig{
		MaxInstancesPerRun:      getInt("CRAWL_MAX_INSTANCES_PER_RUN", defaultCrawlInstances),
		MaxUsersPerInstance:     getInt("CRAWL_MAX_USERS_PER_INSTANCE", defaultCrawlUsers),
		Delay:                   getSeconds("CRAWL_DELAY_SECONDS", defaultCrawlDelay),
		Jitter:                  getSeconds("CRAWL_JITTER_SECONDS", defaultCrawlJitter),
		BetweenInstances:        getSeconds("CRAWL_BETWEEN_INSTANCES_SECONDS", defaultCrawlBetween),
		RequestBudget:           getInt("CRAWL_REQUEST_BUDGET", defaultCrawlBudget),
		RecrawlInterval:         getHours("CRAWL_RECRAWL_HOURS", defaultCrawlRecrawl),
		CacheTTL:                getHours("CRAWL_CACHE_TTL_HOURS", defaultCrawlCacheTTL),
		MaxDeniedPerHost:        getInt("CRAWL_MAX_DENIED_PER_HOST", defaultCrawlMaxDenied),
		StubTTL:                 getDays("CRAWL_STUB_TTL_DAYS", defaultCrawlStubTTL),
		MaxConcurrentInstances:  getInt("CRAWL_MAX_CONCURRENT_INSTANCES", defaultCrawlConcurrent),
		NetworkRetries:          getNonNegativeInt("CRAWL_NETWORK_RETRIES", defaultCrawlNetRetries),
		RetryBackoff:            getSeconds("CRAWL_RETRY_BACKOFF_SECONDS", defaultCrawlRetryBackoff),
		StatusesPerUser:         getInt("CRAWL_STATUSES_PER_USER", defaultCrawlStatuses),
		ConnectionsPerUser:      getInt("CRAWL_CONNECTIONS_PER_USER", defaultCrawlConnections),
		MaxStoredPeers:          getInt("CRAWL_MAX_STORED_PEERS", defaultCrawlMaxPeers),
		SkipBots:                getBool("CRAWL_SKIP_BOTS", true),
		FetchConnections:        getBool("CRAWL_FETCH_CONNECTIONS", true),
		Timeout:                 getSeconds("CRAWL_TIMEOUT_SECONDS", defaultCrawlTimeout),
		UserAgent:               getEnv("CRAWL_USER_AGENT", defaultCrawlUserAgent),
		OwnDomain:               "",
		IgnoreRobotsOwnInstance: getBool("CRAWL_IGNORE_ROBOTS_OWN_INSTANCE", defaultIgnoreRobotsOwn),
		InstanceBlacklist:       getList("CRAWL_INSTANCE_BLACKLIST", ""),
	}
}

// loadProfile reads the owner profile configuration.
func loadProfile() ProfileConfig {
	return ProfileConfig{
		StatusesLimit:    getInt("PROFILE_STATUSES_LIMIT", defaultProfileStatuses),
		ConnectionsLimit: getInt("PROFILE_CONNECTIONS_LIMIT", defaultProfileConnections),
		MaxInterests:     getInt("PROFILE_MAX_INTERESTS", defaultProfileInterests),
		CreateStubs:      getBool("PROFILE_CREATE_STUBS", true),
	}
}

// loadMatch reads the matching configuration.
func loadMatch() MatchConfig {
	return MatchConfig{
		Languages:         getList("MATCH_LANGUAGES", defaultMatchLanguages),
		MinScore:          getFloat("MATCH_MIN_SCORE", defaultMatchMinScore),
		TopN:              getInt("MATCH_TOP_N", defaultMatchTopN),
		HighlightMinScore: getFloat("MATCH_HIGHLIGHT_SCORE", defaultMatchHighlightScore),
	}
}

// Blacklisted reports whether domain matches a blacklist entry, either
// exactly or as a subdomain: the entry "trolls.example" matches
// "trolls.example" itself and any "*.trolls.example" host such
// as "32903.trolls.example". Matching is case-insensitive; an empty
// blacklist matches nothing.
func (c CrawlConfig) Blacklisted(domain string) bool {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return false
	}
	for _, entry := range c.InstanceBlacklist {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if domain == entry || strings.HasSuffix(domain, "."+entry) {
			return true
		}
	}
	return false
}

// parsePositiveInt parses a positive integer; ok is false when the value is
// unparseable or not positive (the getters fall back to the default then).
func parsePositiveInt(raw string) (int, bool) {
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed <= 0 {
		return 0, false
	}
	return parsed, true
}

// parseNonNegativeInt parses a non-negative integer; ok is false when the
// value is unparseable or negative. Zero is valid — it disables the limit.
func parseNonNegativeInt(raw string) (int, bool) {
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed < 0 {
		return 0, false
	}
	return parsed, true
}

// parseNonNegativeFloat parses a non-negative float; ok is false when the
// value is unparseable or negative. NaN and infinities parse successfully and
// are accepted here — Validate rejects them where they matter.
func parseNonNegativeFloat(raw string) (float64, bool) {
	parsed, err := strconv.ParseFloat(raw, 64)
	if err != nil || parsed < 0 {
		return 0, false
	}
	return parsed, true
}

// parseBoolValue parses a boolean; ok is false when the value is unparseable.
func parseBoolValue(raw string) (bool, bool) {
	parsed, err := strconv.ParseBool(raw)
	if err != nil {
		return false, false
	}
	return parsed, true
}

// getEnv returns the environment value or the fallback when unset or empty.
func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// getInt returns a positive integer environment value or the fallback.
func getInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	if parsed, ok := parsePositiveInt(v); ok {
		return parsed
	}
	return fallback
}

// getNonNegativeInt returns a non-negative integer environment value or the
// fallback. Zero is valid and disables the limit (used for
// CRAWL_NETWORK_RETRIES, where the docs promise "0 disables").
func getNonNegativeInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	if parsed, ok := parseNonNegativeInt(v); ok {
		return parsed
	}
	return fallback
}

// getFloat returns a non-negative float environment value or the fallback.
func getFloat(key string, fallback float64) float64 {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	if parsed, ok := parseNonNegativeFloat(v); ok {
		return parsed
	}
	return fallback
}

// getBool returns a boolean environment value or the fallback.
//
//nolint:unparam // the fallback parameter is kept for future keys that default to false.
func getBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	if parsed, ok := parseBoolValue(v); ok {
		return parsed
	}
	return fallback
}

// getSeconds parses a duration given in seconds (fractional values allowed).
func getSeconds(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	if parsed, ok := parseNonNegativeFloat(v); ok {
		return time.Duration(parsed * float64(time.Second))
	}
	return fallback
}

// getHours parses a duration given in hours (fractional values allowed).
func getHours(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	if parsed, ok := parseNonNegativeFloat(v); ok {
		return time.Duration(parsed * float64(time.Hour))
	}
	return fallback
}

// hoursPerDay is the number of hours in a day, used by getDays.
const hoursPerDay = 24

// getDays parses a duration given in days (fractional values allowed).
func getDays(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	if parsed, ok := parseNonNegativeFloat(v); ok {
		return time.Duration(parsed * float64(hoursPerDay*time.Hour))
	}
	return fallback
}

// getList parses a comma-separated list environment value or the fallback.
func getList(key, fallback string) []string {
	raw := getEnv(key, fallback)
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
