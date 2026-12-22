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

// stopwordsEN and stopwordsDE are space-separated common words that carry no
// interest signal and are removed during tokenization.
const stopwordsEN = "a about above after again against all am an and any are as at be because been " +
	"before being below between both but by can could did do does doing down during each few for " +
	"from further had has have having he her here hers herself him himself his how i if in into is " +
	"it its itself just me more most my myself no nor not now of off on once only or other our ours " +
	"ourselves out over own same she should so some such than that the their theirs them themselves " +
	"then there these they this those through to too under until up very was we were what when where " +
	"which while who whom why will with you your yours yourself yourselves"

const stopwordsDE = "aber alle allem allen aller alles als also alt alten alter andere anderem " +
	"anderen anderer anderes auch auf aus bei bin bis bist da damit dann das dass dein deine dem den " +
	"denn der des die dies diese diesem diesen dieser dieses dir du durch ein eine einem einen einer " +
	"eines er es für gegen habt haben hat hier ich ihr ihre im in ist ja kann kein keine können " +
	"könnte machen man mehr mein meine mich mir mit muss nach nicht noch nur oder ohne sehr sie sind " +
	"so über um und uns unser unter vom von vor war waren was weg weil weiter welche welcher welches " +
	"wenn wer werde werden wie wird wir zu zum zur zwischen"

// verbWordsEN and verbWordsDE are common English and German verbs (base
// forms and frequent inflections). Interest matching keeps nouns and names
// (Sachwörter) and drops verbs (Tunwörter); these lists approximate that
// without a full POS tagger. Ambiguous words that can be both noun and verb
// lean verb, except high-value content words with dominant non-verb usage in
// fediverse text (e.g. "open" in #OpenSource), which are deliberately kept.
// Users can extend the filter via TEXT_EXTRA_STOPWORDS.
const verbWordsEN = "go goes went gone going come comes came coming make makes made making " +
	"take takes took taken taking get gets got getting give gives gave given giving " +
	"know knows knew known knowing think thinks thought thinking see sees saw seen seeing " +
	"look looks looked looking want wants wanted wanting need needs needed needing " +
	"use uses used using try tries tried trying call calls called calling " +
	"keep keeps kept keeping let lets letting begin begins began begun beginning " +
	"seem seems seemed seeming help helps helped helping talk talks talked talking " +
	"turn turns turned turning start starts started starting show shows showed shown showing " +
	"hear hears heard hearing play plays played playing run runs ran running " +
	"move moves moved moving live lives lived living believe believes believed believing " +
	"hold holds held holding bring brings brought bringing happen happens happened happening " +
	"write writes wrote written writing sit sits sat sitting stand stands stood standing " +
	"lose loses lost losing pay pays paid paying meet meets met meeting " +
	"include includes included including continue continues continued continuing " +
	"set sets setting learn learns learned learning change changes changed changing " +
	"lead leads led leading understand understands understood understanding " +
	"watch watches watched watching follow follows followed following " +
	"stop stops stopped stopping create creates created creating " +
	"speak speaks spoke spoken speaking read reads reading allow allows allowed allowing " +
	"add adds added adding spend spends spent spending grow grows grew grown growing " +
	"walk walks walked walking win wins won winning " +
	"offer offers offered offering remember remembers remembered remembering " +
	"love loves loved loving consider considers considered considering " +
	"appear appears appeared appearing buy buys bought buying wait waits waited waiting " +
	"serve serves served serving die dies died dying send sends sent sending " +
	"expect expects expected expecting build builds built building " +
	"say says said saying tell tells told telling work works worked working " +
	"like likes liked liking feel feels felt feeling merge merges merged merging " +
	"post posts posted posting boost boosts boosted boosting share shares shared sharing " +
	"may might must shall should would could"

const verbWordsDE = "sein ist bin bist sind seid war waren gewesen " +
	"werden wird wirst werdet wurde wurden geworden " +
	"haben hat hast habt hatte hatten " +
	"können kann kannst könnt konnte konnten " +
	"müssen muss musst müsst musste mussten " +
	"dürfen darf darfst dürft durfte durften " +
	"sollen soll sollst sollt sollte sollten " +
	"wollen will willst wollt wollte wollten " +
	"mögen mag magst mögt mochte mochten " +
	"gehen geht gehst ging gegangen kommen kommt kommst kam gekommen " +
	"machen macht machst machte gemacht tun tut tust tat getan " +
	"sagen sagt sagst sagte gesagt sehen sieht siehst sah gesehen " +
	"wissen weiß wisst wusste gewusst geben gibt gibst gab gegeben " +
	"nehmen nimmt nimmst nahm genommen finden findet fandst gefunden " +
	"bleiben bleibt bliebst geblieben liegen liegt lagst gelegen " +
	"stehen steht standst gestanden halten hält hieltst gehalten " +
	"setzen setzt setztest gesetzt stellen stellt stelltest gestellt " +
	"legen legt legtest gelegt fahren fährt fährst fuhr gefahren " +
	"laufen läuft läufst lief gelaufen essen isst aß gegessen " +
	"trinken trinkt trinkst trank getrunken schlafen schläft schlief geschlafen " +
	"arbeiten arbeitet gearbeitet spielen spielt spielte gespielt " +
	"lesen liest las gelesen schreiben schreibt schreibst schrieb geschrieben " +
	"hören hört hörte gehört fühlen fühlt fühlte gefühlt " +
	"denken denkt dachte gedacht glauben glaubt glaubte geglaubt " +
	"lassen lässt ließt gelassen helfen hilft half geholfen " +
	"bringen bringt brachte gebracht fragen fragt fragte gefragt " +
	"antworten antwortet antwortete geantwortet beginnen beginnt begann begonnen " +
	"anfangen fängt fing angefangen aufhören aufgehört " +
	"versuchen versucht versuchte versucht brauchen braucht brauchte gebraucht " +
	"meinen meint meinte gemeint gefallen gefällt gefiel gefallen " +
	"scheinen scheint schien geschienen postet postete gepostet"

// Vector maps a term to its accumulated weight.
type Vector map[string]float64

// Builder tokenizes text and accumulates weighted terms into vectors.
type Builder struct {
	stopwords map[string]struct{}
}

// NewBuilder returns a Builder with the built-in English and German
// stopword, noise and verb lists.
func NewBuilder() *Builder {
	return NewBuilderWithExtra(nil)
}

// NewBuilderWithExtra returns a Builder with the built-in lists plus
// additional user-provided stopwords (e.g. from TEXT_EXTRA_STOPWORDS).
func NewBuilderWithExtra(extra []string) *Builder {
	stop := make(map[string]struct{})
	builtIn := stopwordsEN + " " + stopwordsDE + " " + noiseWords + " " + verbWordsEN + " " + verbWordsDE
	for _, word := range strings.Fields(builtIn) {
		stop[word] = struct{}{}
	}
	for _, word := range extra {
		stop[strings.ToLower(strings.TrimSpace(word))] = struct{}{}
	}
	return &Builder{stopwords: stop}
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

// AddTag adds a hashtag to the vector. CamelCase and separator boundaries
// are split so that #OpenSource yields the terms "open" and "source".
func (b *Builder) AddTag(vec Vector, tag string, weight float64) {
	for _, part := range splitCamel(tag) {
		b.AddText(vec, part, weight)
	}
}

// splitCamel splits a hashtag-like string at camelCase boundaries and at
// separators, returning lowercase parts.
func splitCamel(tag string) []string {
	var parts []string
	var current strings.Builder
	runes := []rune(tag)
	for idx, char := range runes {
		if char == '_' || char == '-' {
			if current.Len() > 0 {
				parts = append(parts, current.String())
				current.Reset()
			}
			continue
		}
		if unicode.IsUpper(char) && idx > 0 && current.Len() > 0 {
			prevChar := runes[idx-1]
			if unicode.IsLower(prevChar) || unicode.IsDigit(prevChar) {
				parts = append(parts, current.String())
				current.Reset()
			}
		}
		current.WriteRune(unicode.ToLower(char))
	}
	if current.Len() > 0 {
		parts = append(parts, current.String())
	}
	return parts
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
