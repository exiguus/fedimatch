package crawler_test

import (
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/crawler"
)

// FuzzParseRobots feeds arbitrary robots.txt bodies to the parser. Invariants:
// the parser never panics, the crawl delay never goes negative (a huge or
// NaN delay must not overflow the time.Duration conversion), and path
// matching terminates for arbitrary paths.
func FuzzParseRobots(f *testing.F) {
	f.Add("User-agent: *\nAllow: /\n")
	f.Add("User-agent: fedimatch\nDisallow: /api\nCrawl-delay: 5\n")
	f.Add("User-agent: *\nDisallow:\nAllow: /api/\nCrawl-delay: 0.5\n")
	f.Add("# comment only\n\n")
	f.Add("")
	f.Add("User-agent: *\nCrawl-delay: 9999999999\n")
	f.Add("User-agent: *\nCrawl-delay: nan\n")
	f.Add("User-agent: *\nCrawl-delay: inf\n")
	f.Add("User-agent: *\nCrawl-delay: 1e999\n")
	f.Add("User-agent: *\nCrawl-delay: -3\n")
	f.Add("user-agent: Fedimatch\ncrawl-delay: 2 # comment\ndisallow: /private\n")
	f.Fuzz(func(t *testing.T, body string) {
		rules := crawler.ParseRobotsForTest(body, "fedimatch")
		if delay := rules.CrawlDelayForTest(); delay < 0 {
			t.Errorf("negative crawl delay %v for body %q", delay, body)
		}
		_ = rules.AllowedForTest(body)
		_ = rules.AllowedForTest("/api/v1/instance")
		_ = rules.AllowedForTest("")
	})
}

// FuzzExtractTags feeds arbitrary HTML fragments to the hashtag extractor.
// Invariants: no panic, and every extracted tag is non-empty, lowercased and
// unique (the extractor promises all three).
func FuzzExtractTags(f *testing.F) {
	f.Add(`<a href="https://mas.example/tags/Go" rel="tag">#<span>Go</span></a>`)
	f.Add(`<a href="https://snac.example/?t=OpenSource" class="hashtag">#OpenSource</a>`)
	f.Add(`<p>plain text without links</p>`)
	f.Add(`<a href="/about">about</a>`)
	f.Add("")
	f.Add(`<a rel="tag" href="/tags/x">#</a>`)
	f.Add(`<div><a class="u-category" href="/tag/Privacy">#Privacy</a></div>`)
	f.Fuzz(func(t *testing.T, rawHTML string) {
		tags := crawler.ExtractTags(rawHTML)
		seen := make(map[string]bool, len(tags))
		for _, tag := range tags {
			if tag == "" {
				t.Errorf("empty tag extracted from %q", rawHTML)
			}
			if tag != strings.ToLower(tag) {
				t.Errorf("tag not lowercased: %q from %q", tag, rawHTML)
			}
			if seen[tag] {
				t.Errorf("duplicate tag %q from %q", tag, rawHTML)
			}
			seen[tag] = true
		}
	})
}

// FuzzProfileNote feeds arbitrary HTML fragments to the h-card bio
// extractor. Invariant: no panic (passthrough fragments are returned
// unchanged, microformats fragments yield the note's inner HTML).
func FuzzProfileNote(f *testing.F) {
	f.Add(`<div class="h-card"><p class="p-note">Bio <b>text</b></p><img class="u-photo" src="a.png"></div>`)
	f.Add(`<p>plain bio</p>`)
	f.Add("")
	f.Add(`<div class="h-card"><span class="p-name">Name</span></div>`)
	f.Fuzz(func(t *testing.T, rawHTML string) {
		_ = crawler.ProfileNote(rawHTML)
	})
}

// FuzzStatusContent feeds arbitrary HTML fragments to the e-content
// extractor. Invariant: no panic.
func FuzzStatusContent(f *testing.F) {
	f.Add(`<div class="e-content"><p>Hello <a href="/tags/go" rel="tag">#go</a></p></div>`)
	f.Add(`<p>plain status</p>`)
	f.Add("")
	f.Add(`<div class="e-content">one</div><div class="e-content">two</div>`)
	f.Fuzz(func(t *testing.T, rawHTML string) {
		_ = crawler.StatusContent(rawHTML)
	})
}
