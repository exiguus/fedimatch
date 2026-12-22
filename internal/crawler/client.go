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
	"strings"
	"sync"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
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

// Client is a polite HTTP client for crawling fediverse instances. It
// respects robots.txt, waits between requests (delay + jitter), honors
// Crawl-delay and enforces a per-run request budget. The single exception:
// when configured, robots.txt is ignored for the owner's own instance.
type Client struct {
	cfg           config.CrawlConfig
	userAgent     string
	scheme        string
	httpClient    *http.Client
	logger        *slog.Logger
	mu            sync.Mutex
	budgetLeft    int
	robotsCache   map[string]robotsRules
	robotsIgnored map[string]bool
}

// NewClient returns a polite Client using HTTPS.
func NewClient(cfg config.CrawlConfig, logger *slog.Logger) *Client {
	return NewClientWithScheme(cfg, logger, schemeHTTPS)
}

// NewClientWithScheme returns a polite Client with a custom URL scheme
// (used in tests with httptest servers).
func NewClientWithScheme(cfg config.CrawlConfig, logger *slog.Logger, scheme string) *Client {
	return &Client{
		cfg:           cfg,
		userAgent:     cfg.UserAgent,
		scheme:        scheme,
		httpClient:    &http.Client{Timeout: cfg.Timeout},
		logger:        logger,
		mu:            sync.Mutex{},
		budgetLeft:    cfg.RequestBudget,
		robotsCache:   make(map[string]robotsRules),
		robotsIgnored: make(map[string]bool),
	}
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
	if c.skipsRobots(parsed.Hostname()) {
		c.warnRobotsIgnored(ctx, parsed.Hostname())
		if waitErr := c.wait(ctx, c.cfg.Delay); waitErr != nil {
			return nil, "", waitErr
		}
		return c.doRequest(ctx, rawURL, accept)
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
	if waitErr := c.wait(ctx, delay); waitErr != nil {
		return nil, "", waitErr
	}
	return c.doRequest(ctx, rawURL, accept)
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
	if waitErr := c.wait(ctx, c.cfg.Delay); waitErr != nil {
		return nil, waitErr
	}
	body, _, err := c.doRequest(ctx, rawURL, "application/json")
	return body, err
}

// doRequest executes the HTTP request, enforces the budget and handles
// status codes. It returns the response body and Content-Type.
func (c *Client) doRequest(ctx context.Context, rawURL, accept string) ([]byte, string, error) {
	if budgetErr := c.checkBudget(); budgetErr != nil {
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
	c.consumeBudget()
	contentType := resp.Header.Get("Content-Type")
	switch resp.StatusCode {
	case http.StatusOK:
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		if readErr != nil {
			return nil, "", fmt.Errorf("read %s: %w", rawURL, readErr)
		}
		return body, contentType, nil
	case http.StatusTooManyRequests:
		return nil, "", &RateLimitedError{URL: rawURL}
	default:
		return nil, "", &HTTPStatusError{URL: rawURL, Status: resp.StatusCode}
	}
}

// robotsFor returns the cached robots.txt rules for a host, fetching and
// parsing robots.txt on first use. A missing robots.txt (HTTP 404) means
// everything is allowed; network errors are returned so the caller can skip
// the instance gently.
func (c *Client) robotsFor(ctx context.Context, host string) (robotsRules, error) {
	c.mu.Lock()
	rules, ok := c.robotsCache[host]
	c.mu.Unlock()
	if ok {
		return rules, nil
	}
	robotsURL := c.scheme + "://" + host + "/robots.txt"
	body, err := c.getRaw(ctx, robotsURL)
	if err != nil {
		var statusErr *HTTPStatusError
		if errors.As(err, &statusErr) && statusErr.Status == http.StatusNotFound {
			rules = robotsRules{found: false, rules: nil, crawlDelay: 0}
		} else {
			return robotsRules{}, fmt.Errorf("fetch robots.txt for %s: %w", host, err)
		}
	} else {
		rules = parseRobots(string(body), robotToken(c.userAgent))
	}
	c.mu.Lock()
	c.robotsCache[host] = rules
	c.mu.Unlock()
	c.logger.DebugContext(ctx, "robots.txt loaded", slog.String("host", host), slog.Bool("found", rules.found))
	return rules, nil
}

// robotToken extracts the product token from a User-Agent string
// ("fedimatch/0.1 (...)" -> "fedimatch").
func robotToken(userAgent string) string {
	token := strings.SplitN(userAgent, "/", uaSplitParts)[0]
	return strings.ToLower(strings.TrimSpace(token))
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

// checkBudget returns a BudgetExhaustedError when no requests are left.
func (c *Client) checkBudget() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.budgetLeft <= 0 {
		return &BudgetExhaustedError{}
	}
	return nil
}

// consumeBudget decrements the request budget by one.
func (c *Client) consumeBudget() {
	c.mu.Lock()
	c.budgetLeft--
	c.mu.Unlock()
}
