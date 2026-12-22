package crawler

import "time"

// This file exposes internals to the external test package only.

// ParseRobotsForTest exposes parseRobots for external tests.
func ParseRobotsForTest(body, uaToken string) robotsRules {
	return parseRobots(body, uaToken)
}

// RobotsNotFoundForTest returns rules as if robots.txt was missing.
func RobotsNotFoundForTest() robotsRules {
	return robotsRules{found: false, rules: nil, crawlDelay: 0}
}

// AllowedForTest exposes robotsRules.allowed for external tests.
func (r robotsRules) AllowedForTest(path string) bool {
	return r.allowed(path)
}

// CrawlDelayForTest exposes the parsed crawl delay for external tests.
func (r robotsRules) CrawlDelayForTest() time.Duration {
	return r.crawlDelay
}

// BuildQueueForTest exposes the crawl queue domains in priority order.
func BuildQueueForTest(r *Runner) ([]string, error) {
	queue, err := r.buildQueue()
	if err != nil {
		return nil, err
	}
	domains := make([]string, 0, len(queue))
	for _, entry := range queue {
		domains = append(domains, entry.domain)
	}
	return domains, nil
}

// AvatarExtensionForTest exposes avatarExtension for external tests.
func AvatarExtensionForTest(contentType string) string {
	return avatarExtension(contentType)
}

// RetryableNetworkErrorForTest exposes retryableNetworkError for external
// tests.
func RetryableNetworkErrorForTest(err error) bool {
	return retryableNetworkError(err)
}

// RateLimitCooldownForTest exposes rateLimitCooldown for external tests.
func RateLimitCooldownForTest(now time.Time, retryAfter string) time.Time {
	return rateLimitCooldown(now, retryAfter)
}

// MaxCrawlDelayForTest exposes the crawl-delay cap for external tests.
func MaxCrawlDelayForTest() time.Duration {
	return maxCrawlDelaySeconds * time.Second
}

// MaxHTMLDepthForTest exposes the HTML depth limit for external tests.
func MaxHTMLDepthForTest() int {
	return maxHTMLDepth
}
