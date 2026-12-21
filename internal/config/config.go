package config

import (
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// Hard caps for crawling gentleness (see AGENT.md). Configuration may lower
// these limits, never raise them; Load() clamps the values accordingly.
const (
	HardCapInstancesPerRun  = 10
	HardCapUsersPerInstance = 10
)

// Default values for all configuration keys. Empty, invalid or negative
// environment values fall back to these defaults.
const (
	defaultPort               = "8080"
	defaultRateLimitRPS       = 10.0
	defaultRateLimitBurst     = 20
	defaultDataDir            = "./data"
	defaultWebBaseURL         = "http://localhost:8080"
	defaultCrawlInstances     = HardCapInstancesPerRun
	defaultCrawlUsers         = HardCapUsersPerInstance
	defaultCrawlDelay         = 3 * time.Second
	defaultCrawlJitter        = 2 * time.Second
	defaultCrawlBetween       = 5 * time.Second
	defaultCrawlBudget        = 100
	defaultCrawlRecrawl       = 168 * time.Hour
	defaultCrawlStatuses      = 5
	defaultCrawlConnections   = 5
	defaultCrawlMaxPeers      = 50
	defaultCrawlTimeout       = 15 * time.Second
	defaultCrawlUserAgent     = "fedimatch/0.1 (+https://github.com/exiguus/fedimatch)"
	defaultProfileStatuses    = 40
	defaultProfileConnections = 80
	defaultProfileInterests   = 50
	defaultMatchMinScore      = 0.10
	defaultMatchTopN          = 20
	defaultMatchLanguages     = "en,de"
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
	Telegram TelegramConfig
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
	StatusesPerUser     int
	ConnectionsPerUser  int
	MaxStoredPeers      int
	SkipBots            bool
	FetchConnections    bool
	Timeout             time.Duration
	UserAgent           string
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
	Languages []string
	MinScore  float64
	TopN      int
}

// TelegramConfig holds the Telegram bot credentials (sensitive, .env only).
type TelegramConfig struct {
	Token  string
	ChatID string
}

// Load reads the configuration from the environment. It returns the parsed
// config even when the trusted proxies could not be parsed (they are nil in
// that case) so callers can warn and continue.
func Load() (Config, error) {
	cfg := Config{
		Handle:  os.Getenv("FEDIMATCH_HANDLE"),
		DataDir: getEnv("FEDIMATCH_DATA_DIR", defaultDataDir),
		Web:     loadWeb(),
		Crawl:   loadCrawl(),
		Profile: loadProfile(),
		Match:   loadMatch(),
		Telegram: TelegramConfig{
			Token:  os.Getenv("TELEGRAM_TOKEN"),
			ChatID: os.Getenv("TELEGRAM_CHAT_ID"),
		},
	}
	// Hard caps: configuration may lower the gentleness limits, never raise them.
	cfg.Crawl.MaxInstancesPerRun = min(cfg.Crawl.MaxInstancesPerRun, HardCapInstancesPerRun)
	cfg.Crawl.MaxUsersPerInstance = min(cfg.Crawl.MaxUsersPerInstance, HardCapUsersPerInstance)

	proxies, err := LoadTrustedProxies()
	cfg.Web.TrustedProxies = proxies
	return cfg, err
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
		MaxInstancesPerRun:  getInt("CRAWL_MAX_INSTANCES_PER_RUN", defaultCrawlInstances),
		MaxUsersPerInstance: getInt("CRAWL_MAX_USERS_PER_INSTANCE", defaultCrawlUsers),
		Delay:               getSeconds("CRAWL_DELAY_SECONDS", defaultCrawlDelay),
		Jitter:              getSeconds("CRAWL_JITTER_SECONDS", defaultCrawlJitter),
		BetweenInstances:    getSeconds("CRAWL_BETWEEN_INSTANCES_SECONDS", defaultCrawlBetween),
		RequestBudget:       getInt("CRAWL_REQUEST_BUDGET", defaultCrawlBudget),
		RecrawlInterval:     getHours("CRAWL_RECRAWL_HOURS", defaultCrawlRecrawl),
		StatusesPerUser:     getInt("CRAWL_STATUSES_PER_USER", defaultCrawlStatuses),
		ConnectionsPerUser:  getInt("CRAWL_CONNECTIONS_PER_USER", defaultCrawlConnections),
		MaxStoredPeers:      getInt("CRAWL_MAX_STORED_PEERS", defaultCrawlMaxPeers),
		SkipBots:            getBool("CRAWL_SKIP_BOTS", true),
		FetchConnections:    getBool("CRAWL_FETCH_CONNECTIONS", true),
		Timeout:             getSeconds("CRAWL_TIMEOUT_SECONDS", defaultCrawlTimeout),
		UserAgent:           getEnv("CRAWL_USER_AGENT", defaultCrawlUserAgent),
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
		Languages: getList("MATCH_LANGUAGES", defaultMatchLanguages),
		MinScore:  getFloat("MATCH_MIN_SCORE", defaultMatchMinScore),
		TopN:      getInt("MATCH_TOP_N", defaultMatchTopN),
	}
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
	parsed, err := strconv.Atoi(v)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}

// getFloat returns a non-negative float environment value or the fallback.
func getFloat(key string, fallback float64) float64 {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(v, 64)
	if err != nil || parsed < 0 {
		return fallback
	}
	return parsed
}

// getBool returns a boolean environment value or the fallback.
func getBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return parsed
}

// getSeconds parses a duration given in seconds (fractional values allowed).
func getSeconds(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(v, 64)
	if err != nil || parsed < 0 {
		return fallback
	}
	return time.Duration(parsed * float64(time.Second))
}

// getHours parses a duration given in hours (fractional values allowed).
func getHours(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(v, 64)
	if err != nil || parsed < 0 {
		return fallback
	}
	return time.Duration(parsed * float64(time.Hour))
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
