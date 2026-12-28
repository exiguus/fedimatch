// Package matching scores crawled user profiles against the owner's interest
// profile and picks the best candidates for the daily notification.
package matching

import (
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
	"github.com/exiguus/fedimatch/internal/textvec"
)

// Score weights and thresholds of the matching algorithm.
const (
	weightContent         = 0.55
	weightNetwork         = 0.25
	weightQuality         = 0.20
	followerBonus         = 0.10
	languagePenalty       = 0.3
	maxScore              = 1.0
	activeFullDays        = 90
	activePartialDays     = 180
	activeUnknownScore    = 0.3
	establishedDays       = 30
	minFollowersQuality   = 5
	qualityUnknownCreated = 0.5
	qualityLowFollowers   = 0.5
	qualityPartialActive  = 0.5
	reasonsTopTerms       = 3
	reasonsTopHashtags    = 2
	recentActiveDays      = 30
	hoursPerDay           = 24
	qualitySubscores      = 4
	reasonsExtraSlots     = 2

	// The similarity mixes two categories (words, hashtags) and two sections
	// (profile = self-description, content = toots). Categories are mixed
	// 0.6/0.4 (words win), sections 0.6/0.4 within each category (profile
	// wins), giving the four component weights below.
	wordsShare   = 0.6
	tagsShare    = 0.4
	profileShare = 0.6
	contentShare = 0.4

	weightWordsProfile = wordsShare * profileShare // 0.36
	weightWordsContent = wordsShare * contentShare // 0.24
	weightTagsProfile  = tagsShare * profileShare  // 0.24
	weightTagsContent  = tagsShare * contentShare  // 0.16
)

// Result is a scored match candidate with human-readable reasons and the
// per-component similarity breakdown.
type Result struct {
	User      *model.User
	Score     float64
	Reasons   []string
	Breakdown model.Breakdown
}

// ownerVectors bundles the four owner interest vectors of the 2x2 model
// (categories words/hashtags x sections profile/content).
type ownerVectors struct {
	wordsProfile textvec.Vector
	wordsContent textvec.Vector
	tagsProfile  textvec.Vector
	tagsContent  textvec.Vector
}

// ownerContext bundles the owner-side data used to score and explain
// matches: the interest vectors, the flattened term/tag lookup sets and the
// network sets.
type ownerContext struct {
	vectors   ownerVectors
	wordSet   map[string]bool
	tagSet    map[string]bool
	network   map[string]bool
	followers map[string]bool
	acct      string
	following map[string]bool
}

// latestDoc is the frontmatter of the matches/latest.md file.
type latestDoc struct {
	Type      string `json:"type"      yaml:"type"`
	Generated string `json:"generated" yaml:"generated"`
	Count     int    `json:"count"     yaml:"count"`
}

// Scorer computes match scores between the owner profile and crawled users.
type Scorer struct {
	match       config.MatchConfig
	store       *storage.Store
	logger      *slog.Logger
	now         func() time.Time
	builder     *textvec.Builder
	blacklisted func(string) bool
}

// NewScorer returns a Scorer using the match configuration.
func NewScorer(cfg config.Config, store *storage.Store, logger *slog.Logger) *Scorer {
	return &Scorer{
		match:       cfg.Match,
		store:       store,
		logger:      logger,
		now:         time.Now,
		builder:     textvec.NewBuilderWithExtraDir(cfg.Text.ExtraStopwords, cfg.Text.DictDir),
		blacklisted: cfg.Crawl.Blacklisted,
	}
}

// NewScorerWithClock returns a Scorer with a custom clock (used in tests).
func NewScorerWithClock(cfg config.Config, store *storage.Store, logger *slog.Logger, now func() time.Time) *Scorer {
	scorer := NewScorer(cfg, store, logger)
	scorer.now = now
	return scorer
}

// ScoreAll loads the owner profile and all crawled users and returns the
// eligible candidates sorted by score descending. Candidates without a
// first-matched date yet are stamped with the current time and persisted
// to their user profile (frontmatter only, body preserved), so the match
// tables can show when each candidate was first made a match.
func (s *Scorer) ScoreAll() ([]Result, error) {
	owner, _, err := s.store.LoadMe()
	if err != nil {
		return nil, fmt.Errorf("load owner profile: %w", err)
	}
	if owner == nil {
		return nil, errors.New("me.md not found, run the profile command first")
	}
	users, err := s.store.ListUsers()
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}

	ownerCtx := ownerContext{
		vectors: ownerVectors{
			wordsProfile: textvec.VectorOf(owner.Keywords),
			wordsContent: textvec.VectorOf(owner.ContentKeywords),
			tagsProfile:  s.tagVector(owner.ProfileTags),
			tagsContent:  s.tagVector(owner.Hashtags),
		},
		wordSet:   stringSet(termNames(owner.Keywords, owner.ContentKeywords)),
		tagSet:    stringSet(lowerAll(append(append([]string{}, owner.ProfileTags...), owner.Hashtags...))),
		network:   stringSet(append(append([]string{}, owner.Following...), owner.Followers...)),
		followers: stringSet(owner.Followers),
		acct:      strings.TrimPrefix(owner.Handle, "@"),
		following: stringSet(owner.Following),
	}
	if len(ownerCtx.vectors.wordsProfile) == 0 && len(ownerCtx.vectors.wordsContent) == 0 &&
		len(ownerCtx.vectors.tagsProfile) == 0 && len(ownerCtx.vectors.tagsContent) == 0 {
		return nil, errors.New("owner profile has no interest vectors, run the profile command first")
	}

	results := make([]Result, 0, len(users))
	for _, user := range users {
		if !s.eligible(user, ownerCtx) {
			continue
		}
		results = append(results, s.scoreUser(user, ownerCtx))
	}
	if stampErr := s.stampFirstMatched(results); stampErr != nil {
		return nil, stampErr
	}
	sort.Slice(results, func(first, second int) bool {
		if results[first].Score == results[second].Score {
			return results[first].User.Acct < results[second].User.Acct
		}
		return results[first].Score > results[second].Score
	})
	return results, nil
}

// stampFirstMatched records the first-matched date on every candidate that
// does not have one yet and persists it to the user profile. The date is
// stamped once and never overwritten. The profile body is preserved
// byte-for-byte: only the frontmatter gains the new field.
func (s *Scorer) stampFirstMatched(results []Result) error {
	stamp := s.now().UTC().Format(time.RFC3339)
	for idx := range results {
		user := results[idx].User
		if user.FirstMatched != "" {
			continue
		}
		loaded, body, err := s.store.LoadUser(user.Acct)
		if err != nil {
			return fmt.Errorf("load user %s for first-matched stamp: %w", user.Acct, err)
		}
		if loaded == nil {
			return fmt.Errorf("load user %s for first-matched stamp: file disappeared", user.Acct)
		}
		loaded.FirstMatched = stamp
		user.FirstMatched = stamp
		if serr := s.store.SaveUser(loaded, body); serr != nil {
			return fmt.Errorf("save user %s first-matched stamp: %w", user.Acct, serr)
		}
	}
	return nil
}

// eligible reports whether a user may be matched at all.
func (s *Scorer) eligible(user *model.User, ownerCtx ownerContext) bool {
	if user.Stub || user.Bot {
		return false
	}
	if s.blacklisted != nil && s.blacklisted(user.Instance) {
		return false
	}
	if user.Acct == ownerCtx.acct {
		return false
	}
	if ownerCtx.following[user.Acct] {
		return false
	}
	if len(user.Keywords) == 0 && len(user.ContentKeywords) == 0 &&
		len(user.ProfileTags) == 0 && len(user.Hashtags) == 0 && user.Bio == "" {
		return false
	}
	return true
}

// scoreUser computes the weighted score, the four-component similarity
// breakdown and the reasons for one user.
func (s *Scorer) scoreUser(user *model.User, ownerCtx ownerContext) Result {
	components := []model.Component{
		{
			Category: model.CategoryWords,
			Section:  model.SectionProfile,
			Cosine:   s.builder.Cosine(ownerCtx.vectors.wordsProfile, textvec.VectorOf(user.Keywords)),
			Weight:   weightWordsProfile,
		},
		{
			Category: model.CategoryWords,
			Section:  model.SectionContent,
			Cosine:   s.builder.Cosine(ownerCtx.vectors.wordsContent, textvec.VectorOf(user.ContentKeywords)),
			Weight:   weightWordsContent,
		},
		{
			Category: model.CategoryHashtags,
			Section:  model.SectionProfile,
			Cosine:   textvec.Cosine(ownerCtx.vectors.tagsProfile, s.tagVector(user.ProfileTags)),
			Weight:   weightTagsProfile,
		},
		{
			Category: model.CategoryHashtags,
			Section:  model.SectionContent,
			Cosine:   textvec.Cosine(ownerCtx.vectors.tagsContent, s.tagVector(user.Hashtags)),
			Weight:   weightTagsContent,
		},
	}
	similarity := 0.0
	for _, component := range components {
		similarity += component.Contribution()
	}
	network := jaccard(ownerCtx.network,
		stringSet(append(append([]string{}, user.Following...), user.Followers...)))
	quality := s.qualityScore(user)

	score := weightContent*similarity + weightNetwork*network + weightQuality*quality
	if ownerCtx.followers[user.Acct] {
		score += followerBonus
	}
	if !s.languageMatches(user) {
		score *= languagePenalty
	}
	if score > maxScore {
		score = maxScore
	}
	return Result{
		User:      user,
		Score:     score,
		Reasons:   s.reasonsFor(user, ownerCtx, similarity),
		Breakdown: model.Breakdown{Components: components, Similarity: similarity},
	}
}

// tagVector builds a normalized vector from hashtags; each tag contributes
// its whole lowercased form with equal weight. Tags are used as-is, without
// the word filters (stopwords, verbs) that apply to content words.
func (s *Scorer) tagVector(hashtags []string) textvec.Vector {
	vec := textvec.Vector{}
	for _, tag := range hashtags {
		s.builder.AddTag(vec, tag, 1.0)
	}
	textvec.Normalize(vec)
	return vec
}

// lowerAll lowercases a slice of strings.
func lowerAll(items []string) []string {
	lowered := make([]string, 0, len(items))
	for _, item := range items {
		lowered = append(lowered, strings.ToLower(item))
	}
	return lowered
}

// languageMatches reports whether the user's content languages overlap with
// the configured preferred languages. Users without language information
// pass.
func (s *Scorer) languageMatches(user *model.User) bool {
	if len(user.Languages) == 0 || len(s.match.Languages) == 0 {
		return true
	}
	preferred := stringSet(s.match.Languages)
	for _, lang := range user.Languages {
		if preferred[lang] {
			return true
		}
	}
	return false
}

// qualityScore rates account quality (activity, age, profile completeness,
// followers) as the average of four sub-scores in 0..1.
func (s *Scorer) qualityScore(user *model.User) float64 {
	activity := s.activityScore(user)
	established := qualityUnknownCreated
	if created, ok := parseTime(user.CreatedAt); ok {
		if s.now().Sub(created).Hours() >= establishedDays*hoursPerDay {
			established = 1.0
		}
	}
	complete := 0.0
	if user.Bio != "" || len(user.Hashtags) > 0 {
		complete = 1.0
	}
	followers := qualityLowFollowers
	if user.FollowersCount >= minFollowersQuality {
		followers = 1.0
	}
	return (activity + established + complete + followers) / qualitySubscores
}

// activityScore rates how recently the user posted.
func (s *Scorer) activityScore(user *model.User) float64 {
	last, ok := parseTime(user.LastStatusAt)
	if !ok {
		return activeUnknownScore
	}
	days := s.now().Sub(last).Hours() / hoursPerDay
	switch {
	case days <= activeFullDays:
		return 1.0
	case days <= activePartialDays:
		return qualityPartialActive
	default:
		return 0
	}
}

// reasonsFor builds the human-readable explanation of a match. Shared
// interests and hashtags are looked up in both sections (profile and
// content) of the owner and the user.
func (s *Scorer) reasonsFor(user *model.User, ownerCtx ownerContext, similarity float64) []string {
	reasons := make([]string, 0, reasonsTopTerms+reasonsTopHashtags+reasonsExtraSlots)
	words := make([]model.Keyword, 0, len(user.Keywords)+len(user.ContentKeywords))
	words = append(words, user.Keywords...)
	words = append(words, user.ContentKeywords...)
	shared := 0
	seen := make(map[string]bool, len(words))
	for _, keyword := range words {
		if shared >= reasonsTopTerms {
			break
		}
		if seen[keyword.Term] {
			continue
		}
		if ownerCtx.wordSet[keyword.Term] {
			reasons = append(reasons, "shared interest: "+keyword.Term)
			seen[keyword.Term] = true
			shared++
		}
	}
	tags := make([]string, 0, len(user.ProfileTags)+len(user.Hashtags))
	tags = append(tags, user.ProfileTags...)
	tags = append(tags, user.Hashtags...)
	sharedTags := 0
	for _, tag := range tags {
		if sharedTags >= reasonsTopHashtags {
			break
		}
		if seen["#"+tag] {
			continue
		}
		if ownerCtx.tagSet[strings.ToLower(tag)] {
			reasons = append(reasons, "shared hashtag: #"+tag)
			seen["#"+tag] = true
			sharedTags++
		}
	}
	mutual := mutualCount(ownerCtx.network, user)
	if mutual > 0 {
		reasons = append(reasons, fmt.Sprintf("%d mutual connections", mutual))
	}
	if ownerCtx.followers[user.Acct] {
		reasons = append(reasons, "follows you")
	}
	if last, ok := parseTime(user.LastStatusAt); ok && s.now().Sub(last).Hours() <= recentActiveDays*hoursPerDay {
		reasons = append(reasons, "active recently")
	}
	if len(reasons) == 0 && similarity > 0 {
		reasons = append(reasons, "overlapping interests")
	}
	return reasons
}

// termNames returns the terms of one or more keyword lists.
func termNames(lists ...[]model.Keyword) []string {
	var names []string
	for _, list := range lists {
		for _, keyword := range list {
			names = append(names, keyword.Term)
		}
	}
	return names
}

// mutualCount counts connections the user shares with the owner's network.
func mutualCount(myNetwork map[string]bool, user *model.User) int {
	count := 0
	for _, acct := range append(append([]string{}, user.Following...), user.Followers...) {
		if myNetwork[acct] {
			count++
		}
	}
	return count
}

// WriteLatest writes the top-N results to matches/latest.md: a summary
// table with the per-category subtotals (words, hashtags) and, per user, a
// detail table of the four similarity components (category x section) with
// cosine, weight and contribution.
func (s *Scorer) WriteLatest(results []Result) error {
	topN := s.match.TopN
	if topN > len(results) {
		topN = len(results)
	}
	doc := latestDoc{
		Type:      model.TypeMatches,
		Generated: s.now().UTC().Format(time.RFC3339),
		Count:     topN,
	}
	var body strings.Builder
	body.WriteString("# Latest matches\n\n")
	writeSummaryTable(&body, results[:topN])
	for idx := range topN {
		writeDetailTable(&body, results[idx])
	}
	if err := s.store.WriteMarkdown(s.store.LatestMatchesPath(), doc, body.String()); err != nil {
		return fmt.Errorf("write latest matches: %w", err)
	}
	return nil
}

// writeSummaryTable appends the main table: one row per candidate with
// score, total similarity and the words/hashtags category subtotals.
func writeSummaryTable(body *strings.Builder, results []Result) {
	body.WriteString("| # | User | Score | Similarity | Words | Hashtags | Reasons | Profile |\n")
	body.WriteString("|---|------|-------|------------|-------|----------|---------|---------|\n")
	for idx, result := range results {
		fmt.Fprintf(body, "| %d | [%s](../users/%s.md) | %.3f | %.3f | %.3f | %.3f | %s | %s |\n",
			idx+1, result.User.Acct, storage.SanitizeName(result.User.Acct), result.Score,
			result.Breakdown.Similarity,
			result.Breakdown.CategorySubtotal(model.CategoryWords),
			result.Breakdown.CategorySubtotal(model.CategoryHashtags),
			strings.Join(result.Reasons, "; "), result.User.URL)
	}
}

// writeDetailTable appends the per-component similarity breakdown of one
// candidate: the four category/section components with cosine, weight and
// contribution, then the category subtotals and the total similarity.
func writeDetailTable(body *strings.Builder, result Result) {
	fmt.Fprintf(body, "\n## %s\n\n", result.User.Acct)
	body.WriteString("| Category | Section | Cosine | Weight | Contribution |\n")
	body.WriteString("|----------|---------|--------|--------|--------------|\n")
	for _, component := range result.Breakdown.Components {
		fmt.Fprintf(body, "| %s | %s | %.3f | %.2f | %.3f |\n",
			component.Category, component.Section, component.Cosine, component.Weight, component.Contribution())
	}
	fmt.Fprintf(body, "| **words total** | | | | **%.3f** |\n",
		result.Breakdown.CategorySubtotal(model.CategoryWords))
	fmt.Fprintf(body, "| **hashtags total** | | | | **%.3f** |\n",
		result.Breakdown.CategorySubtotal(model.CategoryHashtags))
	fmt.Fprintf(body, "| **similarity total** | | | | **%.3f** |\n", result.Breakdown.Similarity)
}

// NextUnsent returns the best-scored result that was not sent before. The
// boolean reports whether such a result exists.
func (s *Scorer) NextUnsent(results []Result) (Result, bool, error) {
	history, err := s.store.ListMatchHistory()
	if err != nil {
		return Result{User: nil, Score: 0, Reasons: nil, Breakdown: model.Breakdown{Components: nil, Similarity: 0}},
			false, fmt.Errorf("list match history: %w", err)
	}
	sent := make(map[string]bool, len(history))
	for _, match := range history {
		if match.Sent {
			sent[match.Acct] = true
		}
	}
	for idx := range results {
		if !sent[results[idx].User.Acct] {
			return results[idx], true, nil
		}
	}
	return Result{
		User: nil, Score: 0, Reasons: nil,
		Breakdown: model.Breakdown{Components: nil, Similarity: 0},
	}, false, nil
}

// stringSet builds a lookup set from a slice of strings.
func stringSet(items []string) map[string]bool {
	set := make(map[string]bool, len(items))
	for _, item := range items {
		set[item] = true
	}
	return set
}

// jaccard returns the Jaccard similarity of two sets (0 when both empty).
func jaccard(left, right map[string]bool) float64 {
	intersection := 0
	for item := range left {
		if right[item] {
			intersection++
		}
	}
	union := len(left) + len(right) - intersection
	if union == 0 {
		return 0
	}
	return float64(intersection) / float64(union)
}

// parseTime parses an RFC3339 timestamp, accepting fractional seconds.
func parseTime(value string) (time.Time, bool) {
	if value == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}
