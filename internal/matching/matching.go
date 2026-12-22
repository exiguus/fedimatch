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

	// contentShare and hashtagShare split the similarity component 50/50:
	// half content-keyword cosine, half hashtag cosine.
	contentShare = 0.5
	hashtagShare = 0.5
)

// Result is a scored match candidate with human-readable reasons.
type Result struct {
	User    *model.User
	Score   float64
	Reasons []string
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
		builder:     textvec.NewBuilderWithExtra(cfg.Text.ExtraStopwords),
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
// eligible candidates sorted by score descending.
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

	myAcct := strings.TrimPrefix(owner.Handle, "@")
	myFollowing := stringSet(owner.Following)
	myNetwork := stringSet(append(append([]string{}, owner.Following...), owner.Followers...))
	myFollowers := stringSet(owner.Followers)
	ownerVec := textvec.VectorOf(owner.Interests)
	ownerTagVec := s.tagVector(owner.Hashtags)
	ownerTagSet := stringSet(lowerAll(owner.Hashtags))

	results := make([]Result, 0, len(users))
	for _, user := range users {
		if !s.eligible(user, myAcct, myFollowing) {
			continue
		}
		results = append(results, s.scoreUser(user, ownerVec, ownerTagVec, ownerTagSet, myNetwork, myFollowers))
	}
	sort.Slice(results, func(first, second int) bool {
		if results[first].Score == results[second].Score {
			return results[first].User.Acct < results[second].User.Acct
		}
		return results[first].Score > results[second].Score
	})
	return results, nil
}

// eligible reports whether a user may be matched at all.
func (s *Scorer) eligible(user *model.User, myAcct string, myFollowing map[string]bool) bool {
	if user.Stub || user.Bot {
		return false
	}
	if s.blacklisted != nil && s.blacklisted(user.Instance) {
		return false
	}
	if user.Acct == myAcct {
		return false
	}
	if myFollowing[user.Acct] {
		return false
	}
	if len(user.Keywords) == 0 && user.Bio == "" && len(user.Hashtags) == 0 {
		return false
	}
	return true
}

// scoreUser computes the weighted score and reasons for one user. The
// similarity component is split 50/50 between content keywords and hashtags.
func (s *Scorer) scoreUser(
	user *model.User,
	ownerVec, ownerTagVec textvec.Vector,
	ownerTagSet, myNetwork, myFollowers map[string]bool,
) Result {
	userVec := textvec.VectorOf(user.Keywords)
	content := textvec.Cosine(ownerVec, userVec)
	hashtags := textvec.Cosine(ownerTagVec, s.tagVector(user.Hashtags))
	similarity := contentShare*content + hashtagShare*hashtags
	network := jaccard(myNetwork, stringSet(append(append([]string{}, user.Following...), user.Followers...)))
	quality := s.qualityScore(user)

	score := weightContent*similarity + weightNetwork*network + weightQuality*quality
	if myFollowers[user.Acct] {
		score += followerBonus
	}
	if !s.languageMatches(user) {
		score *= languagePenalty
	}
	if score > maxScore {
		score = maxScore
	}
	return Result{
		User:    user,
		Score:   score,
		Reasons: s.reasonsFor(user, ownerVec, ownerTagSet, myNetwork, myFollowers, content),
	}
}

// tagVector builds a normalized vector from hashtags; each tag contributes
// its camel-split parts with equal weight.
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

// reasonsFor builds the human-readable explanation of a match.
func (s *Scorer) reasonsFor(
	user *model.User,
	ownerVec textvec.Vector,
	ownerTagSet, myNetwork, myFollowers map[string]bool,
	content float64,
) []string {
	reasons := make([]string, 0, reasonsTopTerms+reasonsTopHashtags+reasonsExtraSlots)
	shared := 0
	for _, keyword := range user.Keywords {
		if shared >= reasonsTopTerms {
			break
		}
		if _, ok := ownerVec[keyword.Term]; ok {
			reasons = append(reasons, "shared interest: "+keyword.Term)
			shared++
		}
	}
	sharedTags := 0
	for _, tag := range user.Hashtags {
		if sharedTags >= reasonsTopHashtags {
			break
		}
		if ownerTagSet[strings.ToLower(tag)] {
			reasons = append(reasons, "shared hashtag: #"+tag)
			sharedTags++
		}
	}
	mutual := mutualCount(myNetwork, user)
	if mutual > 0 {
		reasons = append(reasons, fmt.Sprintf("%d mutual connections", mutual))
	}
	if myFollowers[user.Acct] {
		reasons = append(reasons, "follows you")
	}
	if last, ok := parseTime(user.LastStatusAt); ok && s.now().Sub(last).Hours() <= recentActiveDays*hoursPerDay {
		reasons = append(reasons, "active recently")
	}
	if len(reasons) == 0 && content > 0 {
		reasons = append(reasons, "overlapping interests")
	}
	return reasons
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

// WriteLatest writes the top-N results to matches/latest.md.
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
	body.WriteString("| # | User | Score | Reasons | Profile |\n")
	body.WriteString("|---|------|-------|---------|---------|\n")
	for idx := range topN {
		result := results[idx]
		fmt.Fprintf(&body, "| %d | [%s](../users/%s.md) | %.3f | %s | %s |\n",
			idx+1, result.User.Acct, storage.SanitizeName(result.User.Acct), result.Score,
			strings.Join(result.Reasons, "; "), result.User.URL)
	}
	if err := s.store.WriteMarkdown(s.store.LatestMatchesPath(), doc, body.String()); err != nil {
		return fmt.Errorf("write latest matches: %w", err)
	}
	return nil
}

// NextUnsent returns the best-scored result that was not sent before. The
// boolean reports whether such a result exists.
func (s *Scorer) NextUnsent(results []Result) (Result, bool, error) {
	history, err := s.store.ListMatchHistory()
	if err != nil {
		return Result{User: nil, Score: 0, Reasons: nil}, false, fmt.Errorf("list match history: %w", err)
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
	return Result{User: nil, Score: 0, Reasons: nil}, false, nil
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
