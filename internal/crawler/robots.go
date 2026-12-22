// Package crawler implements the polite fediverse crawler: robots.txt
// handling, a rate-limited HTTP client and the Mastodon-compatible API
// client used to discover instances and users.
package crawler

import (
	"strconv"
	"strings"
	"time"
)

// specificGroupCapacity is the initial capacity of the specific groups slice.
const specificGroupCapacity = 2

// maxCrawlDelaySeconds caps a parsed robots.txt crawl-delay. Real delays are
// seconds to minutes; huge values (9999999999, 1e19, +Inf) would overflow the
// time.Duration conversion into negative durations or stall a run for absurd
// lengths, so they are clamped. A clamped delay still far exceeds any
// realistic run length, which keeps the polite interpretation.
const maxCrawlDelaySeconds = 86400

// robotsRule is a single Allow/Disallow rule.
type robotsRule struct {
	path  string
	allow bool
}

// robotsGroup is a group of rules belonging to one or more user agents.
type robotsGroup struct {
	agents     []string
	rules      []robotsRule
	crawlDelay time.Duration
}

// robotsRules holds the parsed rules applying to our user agent.
type robotsRules struct {
	found      bool
	rules      []robotsRule
	crawlDelay time.Duration
}

// parseRobots parses a robots.txt body and returns the rules applying to
// the given user agent token (RFC 9309 subset: groups, longest-match
// Allow/Disallow, Crawl-delay).
func parseRobots(body, uaToken string) robotsRules {
	groups := parseGroups(body)
	selected := selectGroups(groups, uaToken)
	parsed := robotsRules{found: true, rules: nil, crawlDelay: 0}
	for _, group := range selected {
		parsed.rules = append(parsed.rules, group.rules...)
		if group.crawlDelay > parsed.crawlDelay {
			parsed.crawlDelay = group.crawlDelay
		}
	}
	return parsed
}

// groupParser accumulates robots.txt groups while parsing line by line.
type groupParser struct {
	groups     []robotsGroup
	currentIdx int
	seenRule   bool
}

// parseGroups splits a robots.txt body into user-agent groups.
func parseGroups(body string) []robotsGroup {
	parser := &groupParser{groups: nil, currentIdx: -1, seenRule: false}
	for _, rawLine := range strings.Split(body, "\n") {
		key, value, ok := splitRobotsLine(rawLine)
		if !ok {
			continue
		}
		parser.line(key, value)
	}
	return parser.groups
}

// splitRobotsLine splits a robots.txt line into lowercase key and value.
func splitRobotsLine(rawLine string) (string, string, bool) {
	line := strings.TrimSpace(stripComment(rawLine))
	if line == "" {
		return "", "", false
	}
	key, value, found := strings.Cut(line, ":")
	if !found {
		return "", "", false
	}
	return strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(value), true
}

// line dispatches one parsed robots.txt line to the matching handler.
func (p *groupParser) line(key, value string) {
	switch key {
	case "user-agent":
		p.addAgent(value)
	case "allow", "disallow":
		p.addRule(key, value)
	case "crawl-delay":
		p.addCrawlDelay(value)
	}
}

// addAgent handles a user-agent line, starting a new group when needed.
func (p *groupParser) addAgent(agent string) {
	if p.currentIdx < 0 || p.seenRule {
		p.groups = append(p.groups, robotsGroup{agents: nil, rules: nil, crawlDelay: 0})
		p.currentIdx = len(p.groups) - 1
		p.seenRule = false
	}
	p.groups[p.currentIdx].agents = append(p.groups[p.currentIdx].agents, strings.ToLower(agent))
}

// addRule handles an allow/disallow line.
func (p *groupParser) addRule(key, value string) {
	if p.currentIdx < 0 || value == "" {
		return
	}
	p.seenRule = true
	p.groups[p.currentIdx].rules = append(p.groups[p.currentIdx].rules, robotsRule{
		path: value, allow: key == "allow",
	})
}

// addCrawlDelay handles a crawl-delay line. NaN and non-positive values fail
// the seconds > 0 check and are ignored; values above the cap are clamped so
// the time.Duration conversion can never overflow.
func (p *groupParser) addCrawlDelay(value string) {
	if p.currentIdx < 0 {
		return
	}
	p.seenRule = true
	if seconds, err := strconv.ParseFloat(value, 64); err == nil && seconds > 0 {
		if seconds > maxCrawlDelaySeconds {
			seconds = maxCrawlDelaySeconds
		}
		p.groups[p.currentIdx].crawlDelay = time.Duration(seconds * float64(time.Second))
	}
}

// stripComment removes a trailing comment from a robots.txt line.
func stripComment(line string) string {
	if idx := strings.Index(line, "#"); idx >= 0 {
		return line[:idx]
	}
	return line
}

// selectGroups returns the groups applying to the token: the groups with the
// most specific matching user-agent, or the wildcard groups when no specific
// agent matches.
func selectGroups(groups []robotsGroup, uaToken string) []robotsGroup {
	token := strings.ToLower(uaToken)
	bestLen := -1
	specific := make([]robotsGroup, 0, specificGroupCapacity)
	var wildcard []robotsGroup
	for _, group := range groups {
		groupBest := -1
		isWildcard := false
		for _, agent := range group.agents {
			if agent == "*" {
				isWildcard = true
				continue
			}
			if strings.HasPrefix(token, agent) && len(agent) > groupBest {
				groupBest = len(agent)
			}
		}
		switch {
		case groupBest > bestLen:
			bestLen = groupBest
			specific = append(specific[:0], group)
		case groupBest == bestLen && groupBest >= 0:
			specific = append(specific, group)
		}
		if isWildcard && groupBest < 0 {
			wildcard = append(wildcard, group)
		}
	}
	if bestLen >= 0 {
		return specific
	}
	return wildcard
}

// allowed reports whether the given path may be crawled. The longest
// matching rule wins; on ties Allow wins. Without rules everything is
// allowed.
func (r robotsRules) allowed(path string) bool {
	if !r.found {
		return true
	}
	bestLen := -1
	permitted := true
	for _, rule := range r.rules {
		if !strings.HasPrefix(path, rule.path) {
			continue
		}
		switch {
		case len(rule.path) > bestLen:
			bestLen = len(rule.path)
			permitted = rule.allow
		case len(rule.path) == bestLen && rule.allow:
			permitted = true
		}
	}
	return permitted
}
