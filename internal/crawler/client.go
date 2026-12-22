package crawler

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/storage"
)

// maxResponseBytes caps the size of a single response body.
const maxResponseBytes = 4 << 20

// schemeHTTPS is the default URL scheme for instance requests.
// uaSplitParts is the number of parts a User-Agent is split into.
// jitterBytes is the number of random bytes used for the jitter fraction.
// fallbackFraction is used when the random source fails.
const (
	schemeHTTPS      = "https"
	uaSplitParts     = 2
	jitterBytes      = 8
	fallbackFraction = 0.5
	// retryBackoffFactor is the multiplier applied to the retry backoff
	// after every failed attempt (exponential backoff).
	retryBackoffFactor = 2
)

// RobotsDeniedError is returned when robots.txt disallows a URL.
type RobotsDeniedError struct {
	URL string
}

func (e *RobotsDeniedError) Error() string {
	return "robots.txt disallows " + e.URL
}

// RateLimitedError is returned when an instance answers with HTTP 429.
type RateLimitedError struct {
	URL string
}

func (e *RateLimitedError) Error() string {
	return "rate limited (HTTP 429) by " + e.URL
}

// BudgetExhaustedError is returned when the per-run request budget is used up.
type BudgetExhaustedError struct{}

func (e *BudgetExhaustedError) Error() string {
	return "crawl request budget exhausted"
}

// HTTPStatusError is returned for unexpected HTTP status codes.
type HTTPStatusError struct {
	URL    string
	Status int
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("GET %s: HTTP %d", e.URL, e.Status)
}

// HostDeniedError is returned when a host answered too many requests with
// HTTP 401/403 (access denied) and is skipped for the rest of the run.
type HostDeniedError struct {
	Host string
}

func (e *HostDeniedError) Error() string {
	return "too many access denied (HTTP 401/403) by " + e.Host + ", skipped for this run"
}

// HostRateLimitedError is returned when a host's rate-limit cooldown (from
// an earlier HTTP 429 response) is still active: the request fast-fails
// without contacting the server. Once the cooldown expires (Retry-After
// honored) or the run ends, the host may be contacted again.
type HostRateLimitedError struct {
	Host string
}

func (e *HostRateLimitedError) Error() string {
	return "rate limited (HTTP 429) by " + e.Host + ", skipped for this run"
}

// Client is a polite HTTP client for crawling fediverse instances. It
// respects robots.txt, waits between requests to the same host (delay +
// jitter), honors Crawl-delay and enforces a per-run request budget. The
// single exception: when configured, robots.txt is ignored for the owner's
// own instance.
type Client struct {
	cfg           config.CrawlConfig
	userAgent     string
	scheme        string
	httpClient    *http.Client
	logger        *slog.Logger
	mu            sync.Mutex
	budgetLeft    int
	robotsCache   map[string]robotsRules
	robotsFailed  map[string]error
	robotsIgnored map[string]bool
	deniedCount   map[string]int
	deniedHosts   map[string]bool
	// rateLimitedUntil maps a host to the end of its rate-limit cooldown
	// after an HTTP 429. A zero time means the host is skipped for the rest
	// of the run (no usable Retry-After hint); an expired entry is deleted
	// on the next request and the host may be contacted again.
	rateLimitedUntil map[string]time.Time
	lastRequest      map[string]time.Time
	hostLocks        map[string]*sync.Mutex
	robotsStore      *storage.Store
	now              func() time.Time
}

// NewClient returns a polite Client using HTTPS.
func NewClient(cfg config.CrawlConfig, logger *slog.Logger) *Client {
	return NewClientWithScheme(cfg, logger, schemeHTTPS)
}

// NewClientWithScheme returns a polite Client with a custom URL scheme
// (used in tests with httptest servers).
func NewClientWithScheme(cfg config.CrawlConfig, logger *slog.Logger, scheme string) *Client {
	return &Client{
		cfg:              cfg,
		userAgent:        cfg.UserAgent,
		scheme:           scheme,
		httpClient:       &http.Client{Timeout: cfg.Timeout},
		logger:           logger,
		mu:               sync.Mutex{},
		budgetLeft:       cfg.RequestBudget,
		robotsCache:      make(map[string]robotsRules),
		robotsFailed:     make(map[string]error),
		robotsIgnored:    make(map[string]bool),
		deniedCount:      make(map[string]int),
		deniedHosts:      make(map[string]bool),
		rateLimitedUntil: make(map[string]time.Time),
		lastRequest:      make(map[string]time.Time),
		hostLocks:        make(map[string]*sync.Mutex),
		robotsStore:      nil,
		now:              time.Now,
	}
}

// NewClientWithCache returns a polite Client with a persistent robots.txt
// cache backed by store. Fresh entries (younger than cfg.CacheTTL) are used
// without refetching; each run tries a refresh at most once per host, a
// failed refresh keeps and uses the previous entry, and without any entry a
// failure is returned so the caller skips the host gently. A CacheTTL of 0
// disables the persistent cache. Used by the crawl runner and in tests.
func NewClientWithCache(
	cfg config.CrawlConfig,
	logger *slog.Logger,
	scheme string,
	store *storage.Store,
	now func() time.Time,
) *Client {
	client := NewClientWithScheme(cfg, logger, scheme)
	client.robotsStore = store
	client.now = now
	return client
}

// Scheme returns the URL scheme the client uses.
func (c *Client) Scheme() string {
	return c.scheme
}

// BudgetLeft returns the remaining request budget of this run.
func (c *Client) BudgetLeft() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.budgetLeft
}

// GetJSON performs a polite GET and decodes the JSON response into target.
func (c *Client) GetJSON(ctx context.Context, rawURL string, target any) error {
	body, err := c.get(ctx, rawURL)
	if err != nil {
		return err
	}
	if decodeErr := json.Unmarshal(body, target); decodeErr != nil {
		return fmt.Errorf("decode %s: %w", rawURL, decodeErr)
	}
	return nil
}

// GetText performs a polite GET and returns the response body as string.
func (c *Client) GetText(ctx context.Context, rawURL string) (string, error) {
	body, err := c.get(ctx, rawURL)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// GetImage performs a polite GET for an image resource and returns the body
// together with the response Content-Type, so callers can validate the media
// type and pick a file extension. Robots.txt, delay and budget rules apply
// like for any other request.
func (c *Client) GetImage(ctx context.Context, rawURL string) ([]byte, string, error) {
	return c.getAccept(ctx, rawURL, "image/*")
}

// get performs a polite GET: robots.txt check, delay, request. The request
// budget is enforced in doRequest.
func (c *Client) get(ctx context.Context, rawURL string) ([]byte, error) {
	body, _, err := c.getAccept(ctx, rawURL, "application/json")
	return body, err
}

// getAccept performs a polite GET with the given Accept header and returns
// the response body and Content-Type.
func (c *Client) getAccept(ctx context.Context, rawURL, accept string) ([]byte, string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, "", fmt.Errorf("parse url %s: %w", rawURL, err)
	}
	if deniedErr := c.hostDenied(parsed.Host); deniedErr != nil {
		return nil, "", deniedErr
	}
	if limitedErr := c.hostRateLimited(parsed.Host); limitedErr != nil {
		return nil, "", limitedErr
	}
	if c.skipsRobots(parsed.Hostname()) {
		c.warnRobotsIgnored(ctx, parsed.Hostname())
		unlock := c.lockHost(parsed.Host)
		defer unlock()
		if waitErr := c.waitHost(ctx, parsed.Host, c.cfg.Delay); waitErr != nil {
			return nil, "", waitErr
		}
		return c.doRequest(ctx, rawURL, accept, parsed.Host, c.cfg.Delay)
	}
	rules, err := c.robotsFor(ctx, parsed.Host)
	if err != nil {
		return nil, "", err
	}
	if !rules.allowed(parsed.Path) {
		return nil, "", &RobotsDeniedError{URL: rawURL}
	}
	delay := c.cfg.Delay
	if rules.crawlDelay > delay {
		delay = rules.crawlDelay
	}
	unlock := c.lockHost(parsed.Host)
	defer unlock()
	if waitErr := c.waitHost(ctx, parsed.Host, delay); waitErr != nil {
		return nil, "", waitErr
	}
	return c.doRequest(ctx, rawURL, accept, parsed.Host, delay)
}

// skipsRobots reports whether the robots.txt check is skipped for the given
// hostname: only for the owner's own instance, and only when the
// configuration allows it. Every other instance is always checked.
func (c *Client) skipsRobots(hostname string) bool {
	return c.cfg.IgnoreRobotsOwnInstance &&
		c.cfg.OwnDomain != "" &&
		strings.EqualFold(hostname, c.cfg.OwnDomain)
}

// EnforcesRobots reports whether robots.txt rules are enforced for the given
// host (with or without port). It returns false only for the owner's own
// instance when the configuration ignores robots.txt there; every other host
// is always enforced. Callers that fetch robots.txt themselves (to record the
// true verdict) use this to decide whether to act on it.
func (c *Client) EnforcesRobots(host string) bool {
	hostname := host
	if splitHost, _, err := net.SplitHostPort(host); err == nil {
		hostname = splitHost
	}
	return !c.skipsRobots(hostname)
}

// warnRobotsIgnored logs the robots.txt exception once per host so the
// deviation from the gentleness rules stays visible without log spam.
func (c *Client) warnRobotsIgnored(ctx context.Context, hostname string) {
	c.mu.Lock()
	alreadyWarned := c.robotsIgnored[hostname]
	c.robotsIgnored[hostname] = true
	c.mu.Unlock()
	if !alreadyWarned {
		c.logger.WarnContext(ctx, "robots.txt ignored for own instance",
			slog.String("host", hostname))
	}
}

// getRaw performs a GET without a robots.txt check (used for robots.txt
// itself). Delay and budget still apply.
func (c *Client) getRaw(ctx context.Context, rawURL string) ([]byte, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse url %s: %w", rawURL, err)
	}
	if deniedErr := c.hostDenied(parsed.Host); deniedErr != nil {
		return nil, deniedErr
	}
	if limitedErr := c.hostRateLimited(parsed.Host); limitedErr != nil {
		return nil, limitedErr
	}
	if waitErr := c.waitHost(ctx, parsed.Host, c.cfg.Delay); waitErr != nil {
		return nil, waitErr
	}
	body, _, err := c.doRequest(ctx, rawURL, "application/json", parsed.Host, c.cfg.Delay)
	return body, err
}

// doRequest executes the HTTP request with retries for transient network
// errors, enforces the budget and handles status codes. It returns the
// response body and Content-Type. host is the URL's host (with port), used
// for the access-denied circuit breaker; delay is the per-host politeness
// delay (robots crawl-delay included) and stays the minimum spacing between
// any two attempts. A request that failed with a transient network error is
// retried up to cfg.NetworkRetries times with exponentially growing backoff
// (cfg.RetryBackoff as base); every attempt consumes budget and keeps the
// per-host delay, so retries never make the crawler less polite.
func (c *Client) doRequest(
	ctx context.Context,
	rawURL, accept, host string,
	delay time.Duration,
) ([]byte, string, error) {
	backoff := c.cfg.RetryBackoff
	for attempt := 1; ; attempt++ {
		if attempt > 1 {
			// The backoff grows exponentially; waitHost enforces the larger
			// of backoff and per-host delay since the last contact.
			if waitErr := c.waitHost(ctx, host, max(delay, backoff)); waitErr != nil {
				return nil, "", waitErr
			}
		}
		body, contentType, err := c.requestOnce(ctx, rawURL, accept, host)
		if err == nil {
			return body, contentType, nil
		}
		if !retryableNetworkError(err) || attempt > c.cfg.NetworkRetries {
			return nil, "", err
		}
		c.logger.DebugContext(ctx, "transient network error, retrying",
			slog.String("url", rawURL),
			slog.Int("attempt", attempt),
			slog.Duration("backoff", max(delay, backoff)),
			slog.Any("error", err))
		backoff *= retryBackoffFactor
	}
}

// retryableNetworkError reports whether err is a transient network failure
// worth retrying: connection refused/reset, broken pipe, truncated reads and
// temporary name-server (DNS) failures. HTTP status errors, robots denials,
// budget exhaustion, timeouts, context cancellation and permanent failures
// (e.g. certificate errors, NXDOMAIN) are not retried — slow or
// misconfigured servers must not be hammered.
func retryableNetworkError(err error) bool {
	if err == nil ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	if errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		// A temporary name-server failure may resolve on retry; NXDOMAIN
		// (IsNotFound) and timeouts are permanent for our purposes.
		return dnsErr.IsTemporary && !dnsErr.IsTimeout
	}
	return false
}

// requestOnce performs a single HTTP attempt: budget reservation, request
// execution and status-code handling.
func (c *Client) requestOnce(ctx context.Context, rawURL, accept, host string) ([]byte, string, error) {
	if budgetErr := c.takeBudget(); budgetErr != nil {
		return nil, "", budgetErr
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("build request %s: %w", rawURL, err)
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", accept)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("GET %s: %w", rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		if deniedErr := c.recordDenied(ctx, host); deniedErr != nil {
			return nil, "", deniedErr
		}
	}
	contentType := resp.Header.Get("Content-Type")
	switch resp.StatusCode {
	case http.StatusOK:
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		if readErr != nil {
			return nil, "", fmt.Errorf("read %s: %w", rawURL, readErr)
		}
		return body, contentType, nil
	case http.StatusTooManyRequests:
		c.recordRateLimited(ctx, host, resp.Header.Get("Retry-After"))
		return nil, "", &RateLimitedError{URL: rawURL}
	default:
		return nil, "", &HTTPStatusError{URL: rawURL, Status: resp.StatusCode}
	}
}

// hostDenied returns a HostDeniedError when host has been skipped for this
// run after too many access-denied responses.
func (c *Client) hostDenied(host string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.deniedHosts[host] {
		return &HostDeniedError{Host: host}
	}
	return nil
}

// recordRateLimited stores the rate-limit cooldown for host after an HTTP
// 429 response and logs the backoff once per active cooldown. The Retry-After
// header (delta-seconds or HTTP date) sets the cooldown length; without a
// usable hint the host is skipped for the rest of the run. Further requests
// fast-fail without contacting the server while the cooldown is active.
func (c *Client) recordRateLimited(ctx context.Context, host, retryAfter string) {
	until := rateLimitCooldown(c.now(), retryAfter)
	c.mu.Lock()
	previous, seen := c.rateLimitedUntil[host]
	wasActive := seen && (previous.IsZero() || c.now().Before(previous))
	c.rateLimitedUntil[host] = until
	c.mu.Unlock()
	if wasActive {
		return
	}
	if until.IsZero() {
		c.logger.WarnContext(ctx, "rate limited, skipping host for this run",
			slog.String("host", host))
		return
	}
	c.logger.WarnContext(ctx, "rate limited, backing off host until retry-after",
		slog.String("host", host),
		slog.Duration("cooldown", until.Sub(c.now())))
}

// hostRateLimited returns a HostRateLimitedError while host's rate-limit
// cooldown is active. Expired entries are deleted so the host may be
// contacted again within the same run.
func (c *Client) hostRateLimited(host string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	until, ok := c.rateLimitedUntil[host]
	if !ok {
		return nil
	}
	if until.IsZero() || c.now().Before(until) {
		return &HostRateLimitedError{Host: host}
	}
	delete(c.rateLimitedUntil, host)
	return nil
}

// rateLimitCooldown parses a Retry-After header value into a cooldown end
// time. Delta-seconds (positive integer) and HTTP dates are accepted per
// RFC 9110; missing, unparseable or non-positive values yield the zero time,
// which means "skip the host for the rest of the run".
func rateLimitCooldown(now time.Time, retryAfter string) time.Time {
	value := strings.TrimSpace(retryAfter)
	if value == "" {
		return time.Time{}
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return time.Time{}
		}
		return now.Add(time.Duration(seconds) * time.Second)
	}
	if date, err := http.ParseTime(value); err == nil && date.After(now) {
		return date
	}
	return time.Time{}
}

// lockHost acquires the per-host request lock and returns its unlock
// function. Requests to the same host are serialized (wait plus request);
// different hosts proceed in parallel. Never hold it while calling robotsFor:
// robotsFor takes the same lock itself, and the two acquisitions are always
// sequential, never nested.
func (c *Client) lockHost(host string) func() {
	c.mu.Lock()
	lock, ok := c.hostLocks[host]
	if !ok {
		lock = &sync.Mutex{}
		c.hostLocks[host] = lock
	}
	c.mu.Unlock()
	lock.Lock()
	return lock.Unlock
}

// recordDenied counts one access-denied response for host. Once
// cfg.MaxDeniedPerHost is reached the host is marked as denied for the rest
// of the run and a HostDeniedError is returned; the warn is logged once.
func (c *Client) recordDenied(ctx context.Context, host string) error {
	if c.cfg.MaxDeniedPerHost <= 0 {
		return nil
	}
	c.mu.Lock()
	c.deniedCount[host]++
	count := c.deniedCount[host]
	if count < c.cfg.MaxDeniedPerHost {
		c.mu.Unlock()
		return nil
	}
	first := !c.deniedHosts[host]
	c.deniedHosts[host] = true
	c.mu.Unlock()
	if first {
		c.logger.WarnContext(ctx, "too many access denied, skipping host for this run",
			slog.String("host", host), slog.Int("denied", count))
	}
	return &HostDeniedError{Host: host}
}

// robotsFor returns the robots.txt rules for a host. Each run fetches a host
// at most once: results and failures are remembered in memory. When the
// persistent cache is enabled, fresh entries (younger than CacheTTL) are used
// without fetching; a failed refresh keeps and uses the stale entry; without
// any entry a failure is returned so the caller skips the host gently. A
// missing robots.txt (any 4xx except 429) means everything is allowed and is
// not persisted.
func (c *Client) robotsFor(ctx context.Context, host string) (robotsRules, error) {
	// The per-host lock covers the whole check-fetch-remember sequence so a
	// concurrent run never fetches the same robots.txt twice.
	unlock := c.lockHost(host)
	defer unlock()
	c.mu.Lock()
	rules, ok := c.robotsCache[host]
	failedErr, failed := c.robotsFailed[host]
	c.mu.Unlock()
	if ok {
		return rules, nil
	}
	if failed {
		return robotsRules{}, failedErr
	}
	entry := c.loadRobotsEntry(host)
	if entry != nil && c.entryFresh(entry) {
		return c.rememberRobots(ctx, host, parseRobots(entry.body, robotToken(c.userAgent))), nil
	}
	rules, body, err := c.fetchRobots(ctx, host)
	if err != nil {
		if entry != nil {
			// The refresh failed: keep and use the stale cache entry.
			c.logger.WarnContext(ctx, "robots.txt refresh failed, using cached copy",
				slog.String("host", host), slog.Any("error", err))
			return c.rememberRobots(ctx, host, parseRobots(entry.body, robotToken(c.userAgent))), nil
		}
		return robotsRules{}, err
	}
	if body != "" {
		c.saveRobotsEntry(ctx, host, body)
	}
	return c.rememberRobots(ctx, host, rules), nil
}

// robotsCacheDoc is the frontmatter of a persistent robots.txt cache entry;
// the markdown body holds the raw robots.txt content.
type robotsCacheDoc struct {
	Type      string `json:"type"       yaml:"type"`
	Host      string `json:"host"       yaml:"host"`
	FetchedAt string `json:"fetched_at" yaml:"fetched_at"`
}

// robotsCacheType is the frontmatter type of robots.txt cache entries.
const robotsCacheType = "robots_cache"

// robotsEntry is one loaded persistent robots.txt cache entry.
type robotsEntry struct {
	body      string
	fetchedAt time.Time
}

// cacheEnabled reports whether the persistent robots.txt cache is active.
func (c *Client) cacheEnabled() bool {
	return c.robotsStore != nil && c.cfg.CacheTTL > 0
}

// loadRobotsEntry loads the persistent cache entry for a host, or nil when
// the cache is disabled, the entry is missing or unreadable.
func (c *Client) loadRobotsEntry(host string) *robotsEntry {
	if !c.cacheEnabled() {
		return nil
	}
	var doc robotsCacheDoc
	body, err := c.robotsStore.ReadMarkdown(c.robotsStore.RobotsCachePath(host), &doc)
	if err != nil {
		return nil
	}
	fetchedAt, err := time.Parse(time.RFC3339, doc.FetchedAt)
	if err != nil {
		return nil
	}
	return &robotsEntry{body: body, fetchedAt: fetchedAt}
}

// entryFresh reports whether a cache entry is younger than CacheTTL.
func (c *Client) entryFresh(entry *robotsEntry) bool {
	return c.now().Sub(entry.fetchedAt) < c.cfg.CacheTTL
}

// saveRobotsEntry writes or replaces the persistent cache entry for a host.
// Write failures are logged and otherwise ignored: the cache is an
// optimization, never a hard requirement.
func (c *Client) saveRobotsEntry(ctx context.Context, host, body string) {
	if !c.cacheEnabled() {
		return
	}
	doc := robotsCacheDoc{
		Type:      robotsCacheType,
		Host:      host,
		FetchedAt: c.now().UTC().Format(time.RFC3339),
	}
	if err := c.robotsStore.WriteMarkdown(c.robotsStore.RobotsCachePath(host), doc, body); err != nil {
		c.logger.WarnContext(ctx, "robots cache write failed",
			slog.String("host", host), slog.Any("error", err))
	}
}

// fetchRobots fetches and parses robots.txt for a host. Any 4xx (except 429,
// which is a RateLimitedError and stays a failure) yields found:false rules
// and no error: the host serves no robots.txt for us, so everything is
// allowed. Other failures (5xx, network errors) are recorded as this run's
// single attempt for the host and returned.
func (c *Client) fetchRobots(ctx context.Context, host string) (robotsRules, string, error) {
	robotsURL := c.scheme + "://" + host + "/robots.txt"
	body, err := c.getRaw(ctx, robotsURL)
	if err != nil {
		var statusErr *HTTPStatusError
		if errors.As(err, &statusErr) &&
			statusErr.Status >= http.StatusBadRequest &&
			statusErr.Status < http.StatusInternalServerError {
			return robotsRules{found: false, rules: nil, crawlDelay: 0}, "", nil
		}
		wrapped := fmt.Errorf("fetch robots.txt for %s: %w", host, err)
		c.mu.Lock()
		c.robotsFailed[host] = wrapped
		c.mu.Unlock()
		return robotsRules{}, "", wrapped
	}
	return parseRobots(string(body), robotToken(c.userAgent)), string(body), nil
}

// rememberRobots stores rules in the per-run memory cache and logs the load.
func (c *Client) rememberRobots(ctx context.Context, host string, rules robotsRules) robotsRules {
	c.mu.Lock()
	c.robotsCache[host] = rules
	c.mu.Unlock()
	c.logger.DebugContext(ctx, "robots.txt loaded",
		slog.String("host", host), slog.Bool("found", rules.found))
	return rules
}

// robotToken extracts the product token from a User-Agent string
// ("fedimatch/0.1 (...)" -> "fedimatch").
func robotToken(userAgent string) string {
	token := strings.SplitN(userAgent, "/", uaSplitParts)[0]
	return strings.ToLower(strings.TrimSpace(token))
}

// waitHost enforces the per-host politeness delay: it sleeps only when host
// was contacted less than delay ago, then stamps the contact. Requests to
// different hosts may follow each other immediately; two requests to the same
// host are always at least delay apart (plus jitter when sleeping). The stamp
// is written even when the following request fails fast (e.g. budget), which
// only ever adds extra caution.
func (c *Client) waitHost(ctx context.Context, host string, delay time.Duration) error {
	if wait := c.hostWait(host, delay); wait > 0 {
		if err := c.wait(ctx, wait); err != nil {
			return err
		}
	}
	c.mu.Lock()
	c.lastRequest[host] = c.now()
	c.mu.Unlock()
	return nil
}

// hostWait returns how long to wait before contacting host again, given the
// last contact stamp and the required per-host delay.
func (c *Client) hostWait(host string, delay time.Duration) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	last, ok := c.lastRequest[host]
	if !ok {
		return 0
	}
	remaining := delay - c.now().Sub(last)
	if remaining < 0 {
		return 0
	}
	return remaining
}

// wait sleeps for base plus a random jitter, honoring context cancellation.
func (c *Client) wait(ctx context.Context, base time.Duration) error {
	jitter := time.Duration(randomFraction() * float64(c.cfg.Jitter))
	return sleepCtx(ctx, base+jitter)
}

// randomFraction returns a cryptographically random float in [0, 1).
// crypto/rand is used because weak randomness is flagged even for jitter.
func randomFraction() float64 {
	var buf [jitterBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fallbackFraction
	}
	return float64(binary.LittleEndian.Uint64(buf[:])) / float64(math.MaxUint64)
}

// sleepCtx sleeps for d or until the context is canceled.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("sleep interrupted: %w", ctx.Err())
	case <-timer.C:
		return nil
	}
}

// takeBudget atomically reserves one request from the per-run budget, so
// concurrent workers can never overspend it.
func (c *Client) takeBudget() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.budgetLeft <= 0 {
		return &BudgetExhaustedError{}
	}
	c.budgetLeft--
	return nil
}
