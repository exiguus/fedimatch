// Package textvec builds weighted interest vectors from text and compares
// them. It is used for the owner interest profile and for user profiles so
// that matching can compare them with cosine similarity.
package textvec

import (
	"html"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/exiguus/fedimatch/internal/model"
)

// minTokenLen is the minimum length of a token to be kept.
const minTokenLen = 2

// noiseWords are tokens that carry no interest signal: URL scheme fragments,
// top-level domains and contraction fragments that appear when plain text is
// tokenized.
const noiseWords = "http https www com org net io ve ll re don"

// urlPatternSource matches plain-text URLs so they can be removed before
// tokenization (compiled per call to avoid package-level state). It covers
// full URLs with scheme, www-URLs, bare domains with a common top-level
// domain and mention/email handles, so no URL parts leak into vectors.
const urlPatternSource = `https?://\S+|www\.\S+|` + bareDomainPattern + `|` + handlePattern

// bareDomainPattern matches bare domains such as "example.com" or
// "example.social" (input is lowercased before matching) with a known
// top-level domain.
const bareDomainPattern = `[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*\.(?:` + urlTLDs + `)`

// urlTLDs is the alternation of top-level domains recognized in bare
// domains. It is intentionally limited to common domains: very
// sentence-like TLDs (now, top, one, work, run) are excluded so ordinary
// words at sentence boundaries are not mistaken for domains.
const urlTLDs = `com|org|net|io|dev|de|social|online|club|site|space|` +
	`life|today|chat|team|network|tech|zone|city|app|page|blog|cloud|` +
	`website|email|link|click|gg|sh|ly|gl|fm|tv|cc|ws|biz|mobi|name|` +
	`pro|eu|uk|us|ca|fr|ch|at|se|no|nl|be|es|it|pl|jp|au|xyz|info|` +
	`me|co|studio|design|digital|media|news|land|family|community|` +
	`group|center|company|solutions|services|support|tools|works|expert|` +
	`software|store|style|technology|place|town|computer|photo|` +
	`photos|pics|graphics|green|guide|health|hosting|house|legal|lgbt|` +
	`market|marketing|money|movie|partners|party|pet|` +
	`shop|shopping|show|singles|soccer|solar|sport|stream|` +
	`studio|study|systems|tax|taxi|tel|tickets|tips|` +
	`tours|trade|training|travel|trust|university|ventures|` +
	`video|vip|vision|watch|wiki|win|wine|world|yoga|zoo`

// handlePattern matches mention handles (@user@instance) and email
// addresses so account names inside toot text do not leak into vectors.
const handlePattern = `@?[a-z0-9._%+-]+@[a-z0-9-]+(?:\.[a-z0-9-]+)+`

// The stopword and verb word lists (English and German) live in dict/ and
// are embedded via go:embed (see dict.go); cmd/dict-gen refreshes
// the stopword lists from pinned external sources, and TEXT_DICT_DIR can
// append further words at startup.

// synonymWeight is the partial credit given when two terms are synonyms
// instead of exact matches during cosine similarity.
const synonymWeight = 0.5

// Vector maps a term to its accumulated weight.
type Vector map[string]float64

// Builder tokenizes text and accumulates weighted terms into vectors.
type Builder struct {
	stopwords map[string]struct{}
	synonyms  map[string][]string
}

// NewBuilder returns a Builder with the embedded English and German
// stopword, noise, verb and synonym lists.
func NewBuilder() *Builder {
	return NewBuilderWithExtra(nil)
}

// NewBuilderWithExtra returns a Builder with the embedded lists plus
// additional user-provided stopwords (e.g. from TEXT_EXTRA_STOPWORDS).
func NewBuilderWithExtra(extra []string) *Builder {
	return NewBuilderWithExtraDir(extra, "")
}

// NewBuilderWithExtraDir returns a Builder with the embedded lists, the
// additional user-provided stopwords and any further words from *.txt files
// inside dir (TEXT_DICT_DIR). Unreadable override entries are skipped.
func NewBuilderWithExtraDir(extra []string, dir string) *Builder {
	stop := embeddedWords()
	for _, word := range strings.Fields(noiseWords) {
		stop[word] = struct{}{}
	}
	for _, word := range extra {
		stop[strings.ToLower(strings.TrimSpace(word))] = struct{}{}
	}
	for word := range overrideWords(dir) {
		stop[word] = struct{}{}
	}
	synonyms := embeddedSynonyms()
	for word, syns := range overrideSynonyms(dir) {
		synonyms[word] = append(synonyms[word], syns...)
	}
	return &Builder{stopwords: stop, synonyms: synonyms}
}

// Tokens splits text into lowercase alphanumeric tokens. Before splitting,
// URLs (with scheme, www or bare domains) and mention/email handles are
// removed so their parts never become interest terms. Tokens that are very
// short, pure numbers, stopwords, noise words or verbs are dropped.
func (b *Builder) Tokens(text string) []string {
	urlPattern := regexp.MustCompile(urlPatternSource)
	lower := urlPattern.ReplaceAllString(strings.ToLower(text), " ")
	parts := strings.FieldsFunc(lower, func(char rune) bool {
		return !unicode.IsLetter(char) && !unicode.IsDigit(char)
	})
	tokens := make([]string, 0, len(parts))
	for _, part := range parts {
		if len(part) < minTokenLen || isNumeric(part) {
			continue
		}
		if _, stop := b.stopwords[part]; stop {
			continue
		}
		tokens = append(tokens, part)
	}
	return tokens
}

// isNumeric reports whether a token consists only of digits.
func isNumeric(token string) bool {
	for _, char := range token {
		if !unicode.IsDigit(char) {
			return false
		}
	}
	return len(token) > 0
}

// AddText adds all tokens of text to the vector with the given weight per
// occurrence.
func (b *Builder) AddText(vec Vector, text string, weight float64) {
	for _, token := range b.Tokens(text) {
		vec[token] += weight
	}
}

// AddTag adds a hashtag to the vector as-is: the whole tag (lowercased,
// trimmed, without a leading #) becomes one term. Hashtags are explicit
// labels chosen by the author, so the word filter rules (stopwords, verbs,
// short tokens, pure numbers) do NOT apply to them and no camel-case
// splitting happens: #OpenSource is the term "opensource", #go is "go".
func (b *Builder) AddTag(vec Vector, tag string, weight float64) {
	term := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(tag, "#")))
	if term == "" {
		return
	}
	vec[term] += weight
}

// Normalize scales the vector so its maximum weight is 1.
func Normalize(vec Vector) {
	maxWeight := 0.0
	for _, weight := range vec {
		if weight > maxWeight {
			maxWeight = weight
		}
	}
	if maxWeight <= 0 {
		return
	}
	for term := range vec {
		vec[term] /= maxWeight
	}
}

// Cosine returns the cosine similarity of two vectors (0..1). It returns 0
// when either vector is empty.
func Cosine(left, right Vector) float64 {
	if len(left) == 0 || len(right) == 0 {
		return 0
	}
	dot := 0.0
	normLeft := 0.0
	normRight := 0.0
	for term, weightLeft := range left {
		normLeft += weightLeft * weightLeft
		if weightRight, ok := right[term]; ok {
			dot += weightLeft * weightRight
		}
	}
	for _, weightRight := range right {
		normRight += weightRight * weightRight
	}
	if normLeft == 0 || normRight == 0 {
		return 0
	}
	return dot / (math.Sqrt(normLeft) * math.Sqrt(normRight))
}

// CosineWithSynonyms returns the cosine similarity of two vectors, giving
// partial credit (synonymWeight) when a term in one vector has a synonym
// present in the other vector. Exact matches always count full weight. The
// result is capped at 1.0. It returns 0 when either vector is empty or
// synonyms is nil (falling back to exact matching).
func CosineWithSynonyms(left, right Vector, synonyms map[string][]string) float64 {
	if len(left) == 0 || len(right) == 0 {
		return 0
	}
	if len(synonyms) == 0 {
		return Cosine(left, right)
	}
	dot := 0.0
	normLeft := 0.0
	normRight := 0.0
	for _, weightLeft := range left {
		normLeft += weightLeft * weightLeft
	}
	for _, weightRight := range right {
		normRight += weightRight * weightRight
	}
	if normLeft == 0 || normRight == 0 {
		return 0
	}
	for termLeft, weightLeft := range left {
		for termRight, weightRight := range right {
			switch {
			case termLeft == termRight:
				dot += weightLeft * weightRight
			case areSynonyms(synonyms, termLeft, termRight):
				dot += synonymWeight * weightLeft * weightRight
			}
		}
	}
	result := dot / (math.Sqrt(normLeft) * math.Sqrt(normRight))
	if result > 1.0 {
		return 1.0
	}
	return result
}

// areSynonyms reports whether termA and termB belong to the same synonym
// group. The synonyms map is bidirectional (every member lists all other
// members), so checking one direction is sufficient.
func areSynonyms(synonyms map[string][]string, termA, termB string) bool {
	for _, syn := range synonyms[termA] {
		if syn == termB {
			return true
		}
	}
	return false
}

// Cosine returns the cosine similarity of two vectors using the builder's
// synonym groups for partial-credit matching. Word vectors benefit from
// synonym expansion; hashtag vectors should use the package-level Cosine
// since tags are matched as-is.
func (b *Builder) Cosine(left, right Vector) float64 {
	return CosineWithSynonyms(left, right, b.synonyms)
}

// Top returns the n highest-weighted terms of the vector as keywords,
// sorted by weight descending (ties by term ascending).
func Top(vec Vector, limit int) []model.Keyword {
	keywords := make([]model.Keyword, 0, len(vec))
	for term, weight := range vec {
		keywords = append(keywords, model.Keyword{Term: term, Weight: weight})
	}
	sort.Slice(keywords, func(first, second int) bool {
		if keywords[first].Weight == keywords[second].Weight {
			return keywords[first].Term < keywords[second].Term
		}
		return keywords[first].Weight > keywords[second].Weight
	})
	if limit < len(keywords) {
		keywords = keywords[:limit]
	}
	return keywords
}

// VectorOf converts a keyword list (as stored in markdown frontmatter) back
// into a Vector.
func VectorOf(keywords []model.Keyword) Vector {
	vec := make(Vector, len(keywords))
	for _, keyword := range keywords {
		vec[keyword.Term] = keyword.Weight
	}
	return vec
}

// StripHTML removes HTML tags from input, unescapes entities and collapses
// whitespace. It is used to convert Mastodon HTML bios and statuses to text.
func StripHTML(input string) string {
	var buf strings.Builder
	inTag := false
	for _, char := range input {
		switch {
		case char == '<':
			inTag = true
			buf.WriteRune(' ')
		case char == '>':
			inTag = false
			buf.WriteRune(' ')
		case inTag:
			// Skip tag content.
		default:
			buf.WriteRune(char)
		}
	}
	return strings.Join(strings.Fields(html.UnescapeString(buf.String())), " ")
}
