package crawler

import (
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// Microformats support: fediverse software (snac, Mastodon, WordPress,
// Friendica, ...) marks up profile data with h-card classes (p-name, p-note,
// u-url, u-photo) and toot content with e-content; hashtags are anchor links
// carrying rel="tag" (the microformats category relation) and/or a
// "hashtag" class. The Mastodon-compatible API returns these HTML fragments
// inside account notes, profile fields and status contents, so parsing them
// here costs no extra requests. Microdata (itemscope/itemtype) is not
// emitted by the software seen so far and is intentionally not parsed.

// tagURLPatternSource extracts a tag name from a hashtag URL: snac uses
// ?t=<name>, Mastodon /tags/<name>, WordPress /tag/<name>. Compiled per
// call to avoid package-level state.
const tagURLPatternSource = `(?:[?&]t=|/tags?/)([A-Za-z0-9_.-]+)`

// parseFragment parses an HTML fragment into a document node.
func parseFragment(rawHTML string) (*html.Node, error) {
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return nil, fmt.Errorf("parse html fragment: %w", err)
	}
	return doc, nil
}

// walk visits every element node depth-first.
func walk(node *html.Node, visit func(*html.Node)) {
	if node.Type == html.ElementNode {
		visit(node)
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		walk(child, visit)
	}
}

// attr returns the value of one attribute of an element node, or "".
func attr(node *html.Node, key string) string {
	for _, attribute := range node.Attr {
		if attribute.Key == key {
			return attribute.Val
		}
	}
	return ""
}

// hasAttrWord reports whether a whitespace-separated attribute (class, rel)
// contains the given word, case-insensitively.
func hasAttrWord(node *html.Node, key, word string) bool {
	for _, field := range strings.Fields(strings.ToLower(attr(node, key))) {
		if field == word {
			return true
		}
	}
	return false
}

// innerHTML renders the children of an element node back to HTML.
func innerHTML(node *html.Node) string {
	var buf strings.Builder
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		_ = html.Render(&buf, child)
	}
	return buf.String()
}

// textContent returns the concatenated text of an element and its
// descendants (entities already decoded by the parser).
func textContent(node *html.Node) string {
	var buf strings.Builder
	var collect func(*html.Node)
	collect = func(current *html.Node) {
		if current.Type == html.TextNode {
			buf.WriteString(current.Data)
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			collect(child)
		}
	}
	collect(node)
	return buf.String()
}

// ExtractTags returns the hashtag names marked up in raw HTML, lowercased
// and deduplicated, keeping first-seen order. Hashtag links are recognized
// by their microformats semantics: rel="tag" (the category relation), a
// "hashtag"/"u-tag"/"u-category" class, or a tag URL (?t=<name> on snac,
// /tags/<name> on Mastodon, /tag/<name> on WordPress). The name comes from
// the link text (e.g. #<span>Zola</span>), with the URL as fallback.
func ExtractTags(rawHTML string) []string {
	doc, err := parseFragment(rawHTML)
	if err != nil {
		return nil
	}
	tagURLPattern := regexp.MustCompile(tagURLPatternSource)
	seen := make(map[string]bool)
	var tags []string
	walk(doc, func(node *html.Node) {
		if node.Data != "a" {
			return
		}
		name := tagName(node, tagURLPattern)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		tags = append(tags, name)
	})
	return tags
}

// tagName extracts the hashtag name of one anchor element, or "" when the
// anchor is not a hashtag link.
func tagName(anchor *html.Node, tagURLPattern *regexp.Regexp) string {
	href := attr(anchor, "href")
	isTagLink := hasAttrWord(anchor, "rel", "tag") ||
		hasAttrWord(anchor, "class", "hashtag") ||
		hasAttrWord(anchor, "class", "u-tag") ||
		hasAttrWord(anchor, "class", "u-category") ||
		tagURLPattern.MatchString(href)
	if !isTagLink {
		return ""
	}
	text := strings.TrimSpace(textContent(anchor))
	name := strings.TrimSpace(strings.TrimPrefix(text, "#"))
	if name == "" {
		if match := tagURLPattern.FindStringSubmatch(href); match != nil {
			name = match[1]
		}
	}
	return strings.ToLower(strings.TrimSpace(name))
}

// ProfileNote returns the profile bio HTML of a fragment. When the fragment
// contains an h-card microformat (full profile pages mark up the profile
// that way), the inner HTML of its p-note (or e-note) element is returned so
// display names, avatars and other h-card properties do not leak into the
// bio text. Fragments without an h-card note are returned unchanged.
func ProfileNote(rawHTML string) string {
	doc, err := parseFragment(rawHTML)
	if err != nil {
		return rawHTML
	}
	note := ""
	walk(doc, func(node *html.Node) {
		if note != "" || !hasAttrWord(node, "class", "h-card") {
			return
		}
		walk(node, func(descendant *html.Node) {
			if note == "" && (hasAttrWord(descendant, "class", "p-note") ||
				hasAttrWord(descendant, "class", "e-note")) {
				note = innerHTML(descendant)
			}
		})
	})
	if note == "" {
		return rawHTML
	}
	return note
}

// StatusContent returns the toot content HTML of a fragment. When the
// fragment contains e-content microformat elements (full toot pages mark up
// the content that way, possibly with nested markup), their inner HTML is
// returned; fragments without e-content are returned unchanged.
func StatusContent(rawHTML string) string {
	doc, err := parseFragment(rawHTML)
	if err != nil {
		return rawHTML
	}
	var contents []string
	walk(doc, func(node *html.Node) {
		if hasAttrWord(node, "class", "e-content") {
			contents = append(contents, innerHTML(node))
		}
	})
	if len(contents) == 0 {
		return rawHTML
	}
	return strings.Join(contents, "\n")
}
