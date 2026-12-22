package crawler_test

import (
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/crawler"
)

// snacStyleBio is a sanitized sample of a snac profile bio: hashtags are
// rel="tag" links with ?t=<name> URLs, as emitted inside h-card p-note.
const snacStyleBio = `I like dogs<br>and to build<br><br>` +
	`<a href="https://home.example?t=opensource" class="mention hashtag" rel="tag">#OpenSource</a> ` +
	`<a href="https://home.example?t=foss" class="mention hashtag" rel="tag">#FOSS</a><br>` +
	`<a href="https://home.example?t=selfhosting" class="mention hashtag" rel="tag">#SelfHosting</a>`

// mastodonStyleContent is a sanitized sample of remote (Mastodon) content:
// tags link to /tags/<name> and the link text wraps the name in a span.
const mastodonStyleContent = `Watched <a href="https://media.example/talk">"A talk"</a> ` +
	`<a href="https://remote.example/tags/Zola" class="mention hashtag" rel="tag">#<span>Zola</span></a> ` +
	`<a href="https://remote.example/tags/Linux" class="mention hashtag" rel="tag">#<span>Linux</span></a>`

// wordPressStyleContent is a sanitized sample of WordPress content:
// rel="tag" links with class "hashtag u-tag u-category" and /tag/<name> URLs.
const wordPressStyleContent = `<a rel="tag" class="hashtag u-tag u-category" href="https://blog.example/tag/ki/">#ki</a> ` +
	`<a rel="tag" class="hashtag u-tag u-category" href="https://blog.example/tag/selfhosting/">#selfhosting</a>`

func TestExtractTagsMicroformats(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{name: "snac ?t= urls", raw: snacStyleBio, want: []string{"opensource", "foss", "selfhosting"}},
		{name: "mastodon /tags/ with span text", raw: mastodonStyleContent, want: []string{"zola", "linux"}},
		{name: "wordpress /tag/ rel tag", raw: wordPressStyleContent, want: []string{"ki", "selfhosting"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := crawler.ExtractTags(test.raw)
			if strings.Join(got, ",") != strings.Join(test.want, ",") {
				t.Errorf("expected %v, got %v", test.want, got)
			}
		})
	}
}

func TestExtractTagsIgnoresPlainLinks(t *testing.T) {
	t.Parallel()
	raw := `<a href="https://webring.example/previous">←</a>` +
		`<a href="https://remote.example/@alice" rel="mention" class="u-url mention">@alice</a>` +
		`<a href="https://blog.example/tagline/">not a tag</a>` +
		`<a href="https://blog.example/about">about</a>`
	if got := crawler.ExtractTags(raw); len(got) != 0 {
		t.Errorf("expected no tags from plain links, got %v", got)
	}
}

func TestExtractTagsDedupeAndFallback(t *testing.T) {
	t.Parallel()
	raw := `<a href="https://home.example?t=golang" class="mention hashtag" rel="tag">#golang</a>` +
		`<a href="https://home.example?t=golang" class="mention hashtag" rel="tag">#golang</a>` +
		`<a href="https://remote.example/tags/Rust" class="mention hashtag" rel="tag"></a>`
	want := []string{"golang", "rust"}
	got := crawler.ExtractTags(raw)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("expected %v (deduped, URL fallback for empty text), got %v", want, got)
	}
}

// hCardPage is a sanitized full profile page fragment: the h-card holds the
// display name (p-name), the bio (p-note) and the avatar (u-photo).
const hCardPage = `<div class="h-card snac-top-user">` +
	`<p class="p-name snac-top-user-name">Me</p>` +
	`<img class="u-photo snac-avatar" src="https://home.example/avatar.png" alt=""/>` +
	`<div class="p-note snac-top-user-bio">I like <b>golang</b><br>` +
	`<a href="https://home.example?t=foss" class="mention hashtag" rel="tag">#FOSS</a></div>` +
	`</div>`

func TestProfileNoteHCard(t *testing.T) {
	t.Parallel()
	note := crawler.ProfileNote(hCardPage)
	if strings.Contains(note, "Me</p>") || strings.Contains(note, "u-photo") {
		t.Errorf("expected only the p-note inner HTML, got %q", note)
	}
	if !strings.Contains(note, "I like <b>golang</b>") || !strings.Contains(note, "#FOSS") {
		t.Errorf("expected the bio content, got %q", note)
	}
	// The bio's hashtags are still extractable from the scoped note.
	if got := crawler.ExtractTags(note); len(got) != 1 || got[0] != "foss" {
		t.Errorf("expected [foss] from the h-card note, got %v", got)
	}
}

func TestProfileNotePassthrough(t *testing.T) {
	t.Parallel()
	if got := crawler.ProfileNote(snacStyleBio); got != snacStyleBio {
		t.Errorf("expected unchanged fragment without h-card, got %q", got)
	}
	// An h-card without a p-note (e.g. a mini author card) stays unchanged.
	authorCard := `<a href="https://remote.example/@alice" class="p-author h-card">Alice</a>`
	if got := crawler.ProfileNote(authorCard); got != authorCard {
		t.Errorf("expected unchanged author card without p-note, got %q", got)
	}
}

// eContentPage is a sanitized toot page fragment: e-content wraps the toot
// text and contains nested markup (a div and a pre block).
const eContentPage = `<div class="h-entry">` +
	`<a href="https://home.example/@me" class="p-author h-card">Me</a>` +
	`<div class="e-content snac-content" lang="en">` +
	`<div>Watched <a href="https://media.example/talk">"A talk"</a> by someone.` +
	`<pre>some code</pre></div>` +
	`<a href="https://home.example?t=emf" class="mention hashtag" rel="tag">#EMF</a>` +
	`</div></div>`

func TestStatusContentEContent(t *testing.T) {
	t.Parallel()
	content := crawler.StatusContent(eContentPage)
	if strings.Contains(content, "p-author") {
		t.Errorf("expected only the e-content inner HTML, got %q", content)
	}
	for _, want := range []string{"Watched", "<pre>some code</pre>", "#EMF"} {
		if !strings.Contains(content, want) {
			t.Errorf("expected %q in e-content inner HTML, got %q", want, content)
		}
	}
	// Nested markup must survive: the inner div is fully included.
	if !strings.Contains(content, "<div>Watched") {
		t.Errorf("expected nested div preserved, got %q", content)
	}
}

func TestStatusContentPassthrough(t *testing.T) {
	t.Parallel()
	if got := crawler.StatusContent(mastodonStyleContent); got != mastodonStyleContent {
		t.Errorf("expected unchanged fragment without e-content, got %q", got)
	}
}

// deepNesting returns open and close tag strings nesting depth levels deep.
func deepNesting(depth int) (string, string) {
	return strings.Repeat("<div>", depth), strings.Repeat("</div>", depth)
}

func TestExtractTagsDepthLimit(t *testing.T) {
	t.Parallel()
	// A hashtag link nested beyond maxHTMLDepth is never visited. The nesting
	// stays below the parser's own 512-node open-stack cap, so it is our depth
	// limit (not a parse error) that keeps the tag out.
	openTags, closeTags := deepNesting(crawler.MaxHTMLDepthForTest() + 10)
	deep := openTags + `<a rel="tag" href="/tags/deep">#deep</a>` + closeTags
	if got := crawler.ExtractTags(deep); len(got) != 0 {
		t.Errorf("expected no tags beyond the depth limit, got %v", got)
	}
	// Shallow markup keeps working.
	shallow := `<div><a rel="tag" href="/tags/shallow">#shallow</a></div>`
	got := crawler.ExtractTags(shallow)
	if len(got) != 1 || got[0] != "shallow" {
		t.Errorf("expected [shallow], got %v", got)
	}
}

func TestProfileNoteDepthLimit(t *testing.T) {
	t.Parallel()
	// A p-note whose subtree exceeds maxHTMLDepth renders empty, so the
	// fragment passes through unchanged instead of exhausting the stack.
	openTags, closeTags := deepNesting(crawler.MaxHTMLDepthForTest() + 10)
	deep := `<div class="h-card"><p class="p-note">` + openTags + `bio` + closeTags + `</p></div>`
	if got := crawler.ProfileNote(deep); got != deep {
		t.Errorf("expected passthrough for over-deep p-note, got %q", got)
	}
}

func TestStatusContentDepthLimit(t *testing.T) {
	t.Parallel()
	// An e-content whose subtree exceeds maxHTMLDepth renders as an empty
	// segment: no stack exhaustion and no junk terms from attribute soup.
	openTags, closeTags := deepNesting(crawler.MaxHTMLDepthForTest() + 10)
	deep := `<div class="e-content">` + openTags + `text` + closeTags + `</div>`
	if got := crawler.StatusContent(deep); got != "" {
		t.Errorf("expected empty content for over-deep e-content, got %q", got)
	}
}

// TestExcessiveNestingParseError documents the parser's outer bound:
// x/net/html rejects open element stacks beyond 512 nodes, and all three
// extractors degrade gracefully on the parse error. It doubles as a canary:
// if an x/net upgrade ever changes that bound, this test fails and the depth
// limits above get re-reviewed.
func TestExcessiveNestingParseError(t *testing.T) {
	t.Parallel()
	openTags, closeTags := deepNesting(600)
	deep := openTags + `<a rel="tag" href="/tags/deep">#deep</a>` + closeTags
	if got := crawler.ExtractTags(deep); len(got) != 0 {
		t.Errorf("expected no tags from unparseable nesting, got %v", got)
	}
	if got := crawler.ProfileNote(deep); got != deep {
		t.Errorf("expected passthrough for unparseable nesting, got %q", got)
	}
	if got := crawler.StatusContent(deep); got != deep {
		t.Errorf("expected passthrough for unparseable nesting, got %q", got)
	}
}
