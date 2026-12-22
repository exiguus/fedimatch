package crawler_test

import (
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/crawler"
)

const testCrawlDelay = 5 * time.Second

func TestParseRobotsDisallowAll(t *testing.T) {
	t.Parallel()
	rules := crawler.ParseRobotsForTest("User-agent: *\nDisallow: /\n", "fedimatch")
	if rules.AllowedForTest("/api/v1/instance") {
		t.Errorf("expected /api to be disallowed")
	}
}

func TestParseRobotsSpecificAgentWins(t *testing.T) {
	t.Parallel()
	body := "User-agent: *\nDisallow: /\n\nUser-agent: fedimatch\nAllow: /api/\nDisallow: /admin\n"
	rules := crawler.ParseRobotsForTest(body, "fedimatch")
	if !rules.AllowedForTest("/api/v1/instance") {
		t.Errorf("expected /api to be allowed for fedimatch")
	}
	if rules.AllowedForTest("/admin") {
		t.Errorf("expected /admin to be disallowed")
	}
	// Only the most specific group applies (RFC 9309): paths outside its
	// rules are allowed, the wildcard group is not merged in.
	if !rules.AllowedForTest("/other") {
		t.Errorf("expected unmatched paths to be allowed for the specific group")
	}

	// A different bot only matches the wildcard group: everything disallowed.
	other := crawler.ParseRobotsForTest(body, "otherbot")
	if other.AllowedForTest("/api/v1/instance") {
		t.Errorf("expected wildcard disallow to apply to other bots")
	}
}

func TestParseRobotsLongestMatchAndTie(t *testing.T) {
	t.Parallel()
	body := "User-agent: *\nDisallow: /api\nAllow: /api/v1\nDisallow: /x\nAllow: /x\n"
	rules := crawler.ParseRobotsForTest(body, "fedimatch")
	if !rules.AllowedForTest("/api/v1/instance") {
		t.Errorf("expected longest allow match to win")
	}
	if rules.AllowedForTest("/api/v2/instance") {
		t.Errorf("expected /api/v2 to be disallowed")
	}
	if !rules.AllowedForTest("/x") {
		t.Errorf("expected allow to win ties")
	}
}

func TestParseRobotsCrawlDelay(t *testing.T) {
	t.Parallel()
	body := "User-agent: *\nCrawl-delay: 5\nAllow: /\n"
	rules := crawler.ParseRobotsForTest(body, "fedimatch")
	if rules.CrawlDelayForTest() != testCrawlDelay {
		t.Errorf("expected crawl delay 5s, got %v", rules.CrawlDelayForTest())
	}
}

func TestParseRobotsCrawlDelayLimit(t *testing.T) {
	t.Parallel()
	maxDelay := crawler.MaxCrawlDelayForTest()
	tests := []struct {
		name  string
		value string
		want  time.Duration
	}{
		{name: "normal value honored", value: "5", want: testCrawlDelay},
		{name: "huge value clamped", value: "9999999999", want: maxDelay},
		{name: "very huge value clamped", value: "1e19", want: maxDelay},
		{name: "positive infinity clamped", value: "inf", want: maxDelay},
		{name: "NaN ignored", value: "nan", want: 0},
		{name: "negative ignored", value: "-3", want: 0},
		{name: "out of range ignored", value: "1e999", want: 0},
		{name: "unparseable ignored", value: "abc", want: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			body := "User-agent: *\nCrawl-delay: " + test.value + "\n"
			rules := crawler.ParseRobotsForTest(body, "fedimatch")
			if got := rules.CrawlDelayForTest(); got != test.want {
				t.Errorf("crawl-delay %q: expected %v, got %v", test.value, test.want, got)
			}
		})
	}
}

func TestParseRobotsNotFound(t *testing.T) {
	t.Parallel()
	rules := crawler.RobotsNotFoundForTest()
	if !rules.AllowedForTest("/anything") {
		t.Errorf("expected everything allowed without robots.txt")
	}
}

func TestParseRobotsCommentsAndEmpty(t *testing.T) {
	t.Parallel()
	body := "# comment\nUser-agent: * # trailing\nDisallow:\nAllow: /public\n"
	rules := crawler.ParseRobotsForTest(body, "fedimatch")
	if !rules.AllowedForTest("/public/x") {
		t.Errorf("expected /public allowed")
	}
	if !rules.AllowedForTest("/other") {
		t.Errorf("expected empty disallow to allow everything else")
	}
}
