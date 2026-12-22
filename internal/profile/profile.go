// Package profile builds and refreshes the owner's profile (me.md) with
// interest vectors derived from their self-description and their toots.
package profile

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/crawler"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
	"github.com/exiguus/fedimatch/internal/textvec"
)

// Interest weights for the owner profile, split into the two sections of
// the matching model: profile (self-description: bio, display name, fields)
// and content (own and boosted toots). Hashtags are NOT part of the word
// vectors: they are collected separately per section (me.md profile_tags and
// hashtags) and matched as their own category in internal/matching. The bios
// of followed accounts are not vectorized: they are neither the owner's
// self-description nor their content.
const (
	weightOwnBio    = 5.0
	weightOwnName   = 1.0
	weightOwnField  = 2.0
	weightOwnStatus = 1.0

	maxDisplayedHashtags = 10
)

// Builder refreshes the owner profile stored in me.md.
type Builder struct {
	cfg     config.Config
	store   *storage.Store
	client  *crawler.Client
	logger  *slog.Logger
	now     func() time.Time
	builder *textvec.Builder
}

// NewBuilder returns a Builder with its own polite client.
func NewBuilder(cfg config.Config, store *storage.Store, logger *slog.Logger) *Builder {
	return NewBuilderWithClient(cfg, store, logger, crawler.NewClient(cfg.Crawl, logger), time.Now)
}

// NewBuilderWithClient returns a Builder with an injected client and clock
// (used in tests).
func NewBuilderWithClient(
	cfg config.Config,
	store *storage.Store,
	logger *slog.Logger,
	client *crawler.Client,
	now func() time.Time,
) *Builder {
	return &Builder{
		cfg:     cfg,
		store:   store,
		client:  client,
		logger:  logger,
		now:     now,
		builder: textvec.NewBuilderWithExtraDir(cfg.Text.ExtraStopwords, cfg.Text.DictDir),
	}
}

// Run fetches the owner's account data from their instance and writes me.md
// with the interest vector, follow/follower lists and stats.
func (b *Builder) Run(ctx context.Context) error {
	username, domain, err := model.ParseHandle(b.cfg.Handle)
	if err != nil {
		return fmt.Errorf("parse handle: %w", err)
	}
	mastodon := crawler.NewMastodon(b.client, domain)

	account, err := mastodon.Lookup(ctx, username)
	if err != nil {
		return fmt.Errorf("lookup own account: %w", err)
	}
	statuses, err := mastodon.Statuses(ctx, account.ID, b.cfg.Profile.StatusesLimit)
	if err != nil {
		return fmt.Errorf("fetch own statuses: %w", err)
	}
	following, err := mastodon.Following(ctx, account.ID, b.cfg.Profile.ConnectionsLimit)
	if err != nil {
		return fmt.Errorf("fetch own following: %w", err)
	}
	followers, err := mastodon.Followers(ctx, account.ID, b.cfg.Profile.ConnectionsLimit)
	if err != nil {
		return fmt.Errorf("fetch own followers: %w", err)
	}

	vectors := b.buildVectors(account, statuses)
	followingAccts := resolveAccts(following, domain)
	followerAccts := resolveAccts(followers, domain)
	selfAcct := model.ResolveAcct(username, domain)
	boostedAccts, mentionedAccts := crawler.StatusAccounts(statuses, domain, selfAcct)

	owner := &model.Me{
		Type:            model.TypeMe,
		Handle:          b.cfg.Handle,
		Username:        username,
		Instance:        domain,
		URL:             account.URL,
		DisplayName:     account.DisplayName,
		Bio:             textvec.StripHTML(crawler.ProfileNote(account.Note)),
		Updated:         b.now().UTC().Format(time.RFC3339),
		FollowingCount:  account.FollowingCount,
		FollowersCount:  account.FollowersCount,
		Keywords:        vectors.profileWords,
		ContentKeywords: vectors.contentWords,
		ProfileTags:     vectors.profileTags,
		Following:       followingAccts,
		Followers:       followerAccts,
		Boosted:         boostedAccts,
		Mentioned:       mentionedAccts,
		Hashtags:        vectors.contentTags,
	}
	if b.cfg.Profile.CreateStubs {
		if stubErr := b.createStubs(ctx, domain, owner); stubErr != nil {
			return stubErr
		}
	}
	if saveErr := b.store.SaveMe(owner, meBody(owner)); saveErr != nil {
		return fmt.Errorf("save owner profile: %w", saveErr)
	}
	b.logger.InfoContext(ctx, "owner profile updated",
		slog.String("handle", owner.Handle),
		slog.Int("keywords", len(vectors.profileWords)+len(vectors.contentWords)),
		slog.Int("hashtags", len(vectors.profileTags)+len(vectors.contentTags)),
		slog.Int("following", len(followingAccts)),
		slog.Int("followers", len(followerAccts)),
		slog.Int("boosted", len(boostedAccts)),
		slog.Int("mentioned", len(mentionedAccts)))
	return nil
}

// interestVectors bundles the four owner interest vectors of the 2x2
// matching model (categories words/hashtags x sections profile/content).
type interestVectors struct {
	profileWords []model.Keyword
	contentWords []model.Keyword
	profileTags  []string
	contentTags  []string
}

// buildVectors computes the owner's four interest vectors: profile words
// (bio, display name, profile fields), content words (own and boosted
// toots), profile hashtags (linked in the bio or field HTML) and content
// hashtags (tags of own and boosted toots). Each word vector is normalized
// and capped at MaxInterests terms, the tag lists are filtered through the
// token rules and capped as well.
func (b *Builder) buildVectors(account crawler.Account, statuses []crawler.Status) interestVectors {
	profileVec := textvec.Vector{}
	b.builder.AddText(profileVec, textvec.StripHTML(crawler.ProfileNote(account.Note)), weightOwnBio)
	b.builder.AddText(profileVec, account.DisplayName, weightOwnName)
	for _, field := range account.Fields {
		b.builder.AddText(profileVec, textvec.StripHTML(field.Value), weightOwnField)
	}
	textvec.Normalize(profileVec)

	contentVec := textvec.Vector{}
	for _, status := range statuses {
		b.builder.AddText(contentVec, textvec.StripHTML(crawler.StatusContent(status.Content)), weightOwnStatus)
		if status.Reblog != nil {
			// Boosted toots are content too: an active endorsement.
			reblogText := textvec.StripHTML(crawler.StatusContent(status.Reblog.Content))
			b.builder.AddText(contentVec, reblogText, weightOwnStatus)
		}
	}
	textvec.Normalize(contentVec)

	limit := b.cfg.Profile.MaxInterests
	return interestVectors{
		profileWords: textvec.Top(profileVec, limit),
		contentWords: textvec.Top(contentVec, limit),
		profileTags:  capTags(profileTagNames(account), limit),
		contentTags:  collectHashtags(statuses, limit),
	}
}

// capTags caps a tag list at limit (no cap when limit <= 0).
func capTags(tags []string, limit int) []string {
	if limit > 0 && len(tags) > limit {
		return tags[:limit]
	}
	return tags
}

// profileTagNames extracts the hashtags linked in the raw profile HTML
// (bio and field values) of the owner's API account.
func profileTagNames(account crawler.Account) []string {
	tags := crawler.ExtractTags(crawler.ProfileNote(account.Note))
	for _, field := range account.Fields {
		tags = append(tags, crawler.ExtractTags(field.Value)...)
	}
	return tags
}

// resolveAccts resolves a list of API accounts to fully qualified accts.
func resolveAccts(accounts []crawler.Account, homeDomain string) []string {
	accts := make([]string, 0, len(accounts))
	for _, account := range accounts {
		accts = append(accts, model.ResolveAcct(account.Acct, homeDomain))
	}
	return accts
}

// collectHashtags gathers the hashtags of the owner's own and boosted
// statuses, counted by frequency, sorted by count descending (ties
// alphabetically), lowercased and capped at limit (no cap when limit <= 0).
func collectHashtags(statuses []crawler.Status, limit int) []string {
	counts := make(map[string]int)
	for _, status := range statuses {
		countTags(counts, status.Tags)
		if status.Reblog != nil {
			// Boosted toots are content too: their tags count as well.
			countTags(counts, status.Reblog.Tags)
		}
	}
	type counted struct {
		name  string
		count int
	}
	ordered := make([]counted, 0, len(counts))
	for name, count := range counts {
		ordered = append(ordered, counted{name: name, count: count})
	}
	sort.Slice(ordered, func(first, second int) bool {
		if ordered[first].count != ordered[second].count {
			return ordered[first].count > ordered[second].count
		}
		return ordered[first].name < ordered[second].name
	})
	hashtags := make([]string, 0, len(ordered))
	for _, entry := range ordered {
		if limit > 0 && len(hashtags) >= limit {
			break
		}
		hashtags = append(hashtags, entry.name)
	}
	return hashtags
}

// countTags adds the lowercased, non-empty tag names to the frequency map.
func countTags(counts map[string]int, tags []crawler.Tag) {
	for _, tag := range tags {
		name := strings.ToLower(strings.TrimSpace(tag.Name))
		if name == "" {
			continue
		}
		counts[name]++
	}
}

// createStubs creates stub profiles for the accounts in the owner's network
// (follows, followers, boosted and mentioned accounts) and stub instances for
// their home instances, seeding discovery and the map. Boosted and mentioned
// accounts come from the owner's statuses, so instances whose follow API
// returns nothing (e.g. snac) still seed discovery.
func (b *Builder) createStubs(ctx context.Context, domain string, owner *model.Me) error {
	if _, _, err := b.store.EnsureInstanceStub(domain, model.ViaMe); err != nil {
		return fmt.Errorf("ensure own instance stub: %w", err)
	}
	groups := []struct {
		accts  []string
		source string
	}{
		{accts: owner.Following, source: model.SourceMeList},
		{accts: owner.Followers, source: model.SourceMeList},
		{accts: owner.Boosted, source: model.SourceBoost},
		{accts: owner.Mentioned, source: model.SourceMention},
	}
	total := 0
	for _, group := range groups {
		for _, acct := range group.accts {
			homeDomain := model.DomainOf(acct, domain)
			if b.cfg.Crawl.Blacklisted(homeDomain) {
				continue
			}
			total++
			if _, _, err := b.store.EnsureUserStub(acct, group.source); err != nil {
				return fmt.Errorf("ensure user stub %s: %w", acct, err)
			}
			if homeDomain == domain {
				continue
			}
			via := model.ViaMeList
			if group.source != model.SourceMeList {
				via = model.ViaStatus
			}
			if _, _, err := b.store.EnsureInstanceStub(homeDomain, via); err != nil {
				return fmt.Errorf("ensure instance stub %s: %w", homeDomain, err)
			}
		}
	}
	b.logger.InfoContext(ctx, "stubs created for own network", slog.Int("accounts", total))
	return nil
}

// meBody renders the markdown body of the owner profile.
func meBody(owner *model.Me) string {
	var buf strings.Builder
	fmt.Fprintf(&buf, "# Me — %s\n\n", owner.Handle)
	if owner.Bio != "" {
		buf.WriteString(owner.Bio + "\n\n")
	}
	fmt.Fprintf(&buf, "- Instance: [%s](instances/%s.md)\n", owner.Instance, storage.SanitizeName(owner.Instance))
	fmt.Fprintf(&buf, "- Profile: %s\n", owner.URL)
	fmt.Fprintf(&buf, "- Following: %d, Followers: %d\n", owner.FollowingCount, owner.FollowersCount)
	fmt.Fprintf(&buf, "- Boosted accounts: %d, mentioned accounts: %d\n", len(owner.Boosted), len(owner.Mentioned))
	writeKeywordSection(&buf, "Interests (profile)", owner.Keywords)
	writeKeywordSection(&buf, "Interests (toots)", owner.ContentKeywords)
	writeHashtagSection(&buf, "Profile hashtags", owner.Instance, owner.ProfileTags)
	writeHashtagSection(&buf, "Hashtags (toots)", owner.Instance, owner.Hashtags)
	writeAcctSection(&buf, "Boosted", owner.Boosted)
	writeAcctSection(&buf, "Mentioned", owner.Mentioned)
	buf.WriteString(storage.RenderDatesTable([][2]string{{"Updated", owner.Updated}}))
	return buf.String()
}

// writeKeywordSection appends a weighted term list section, if any.
func writeKeywordSection(buf *strings.Builder, title string, keywords []model.Keyword) {
	if len(keywords) == 0 {
		return
	}
	fmt.Fprintf(buf, "\n## %s\n\n", title)
	for _, keyword := range keywords {
		fmt.Fprintf(buf, "- %s (%.2f)\n", keyword.Term, keyword.Weight)
	}
}

// writeHashtagSection appends the top hashtags of one section, each linked
// to its tag page on the owner's instance.
func writeHashtagSection(buf *strings.Builder, title, instance string, hashtags []string) {
	if len(hashtags) == 0 {
		return
	}
	fmt.Fprintf(buf, "\n## %s\n\n", title)
	for idx, tag := range hashtags {
		if idx >= maxDisplayedHashtags {
			break
		}
		fmt.Fprintf(buf, "- [#%s](%s)\n", tag, model.TagURL(instance, tag))
	}
}

// writeAcctSection appends a markdown section listing accounts, if any.
func writeAcctSection(buf *strings.Builder, title string, accts []string) {
	if len(accts) == 0 {
		return
	}
	fmt.Fprintf(buf, "\n## %s\n\n", title)
	for _, acct := range accts {
		fmt.Fprintf(buf, "- [%s](users/%s.md)\n", acct, storage.SanitizeName(acct))
	}
}
