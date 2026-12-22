// Package profile builds and refreshes the owner's profile (me.md) with an
// interest vector derived from their bio, posts, follows and followers.
package profile

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/crawler"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
	"github.com/exiguus/fedimatch/internal/textvec"
)

// Interest weights for the owner profile. The own bio weighs most, followed
// by boosted content and own posts; the bios of followed accounts contribute
// with a weight normalized by their count so a large follow list does not
// drown out the own signals. Hashtags are NOT part of the content vector:
// they are collected separately (me.md hashtags) and matched as their own
// 50/50 component in internal/matching.
const (
	weightOwnBio       = 5.0
	weightOwnName      = 1.0
	weightOwnField     = 2.0
	weightOwnStatus    = 1.0
	weightFollowBio    = 2.0
	weightBoostContent = 3.0
	minFollowDivisor   = 1.0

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
		builder: textvec.NewBuilderWithExtra(cfg.Text.ExtraStopwords),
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

	interests := b.buildInterests(account, statuses, following)
	followingAccts := resolveAccts(following, domain)
	followerAccts := resolveAccts(followers, domain)
	selfAcct := model.ResolveAcct(username, domain)
	boostedAccts, mentionedAccts := crawler.StatusAccounts(statuses, domain, selfAcct)
	hashtags := collectHashtags(statuses, b.cfg.Profile.MaxInterests)
	hashtags = filterTags(b.builder, hashtags)

	owner := &model.Me{
		Type:           model.TypeMe,
		Handle:         b.cfg.Handle,
		Username:       username,
		Instance:       domain,
		URL:            account.URL,
		DisplayName:    account.DisplayName,
		Bio:            textvec.StripHTML(account.Note),
		Updated:        b.now().UTC().Format(time.RFC3339),
		FollowingCount: account.FollowingCount,
		FollowersCount: account.FollowersCount,
		Interests:      interests,
		Following:      followingAccts,
		Followers:      followerAccts,
		Boosted:        boostedAccts,
		Mentioned:      mentionedAccts,
		Hashtags:       hashtags,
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
		slog.Int("interests", len(interests)),
		slog.Int("following", len(followingAccts)),
		slog.Int("followers", len(followerAccts)),
		slog.Int("boosted", len(boostedAccts)),
		slog.Int("mentioned", len(mentionedAccts)))
	return nil
}

// buildInterests computes the owner's interest vector from their bio, profile
// fields, statuses and the bios of the accounts they follow.
func (b *Builder) buildInterests(
	account crawler.Account,
	statuses []crawler.Status,
	following []crawler.Account,
) []model.Keyword {
	vec := textvec.Vector{}
	b.builder.AddText(vec, textvec.StripHTML(account.Note), weightOwnBio)
	b.builder.AddText(vec, account.DisplayName, weightOwnName)
	for _, field := range account.Fields {
		b.builder.AddText(vec, textvec.StripHTML(field.Value), weightOwnField)
	}
	for _, status := range statuses {
		b.builder.AddText(vec, textvec.StripHTML(status.Content), weightOwnStatus)
		if status.Reblog != nil {
			// Boosted content is an active endorsement of another
			// account's post and feeds the interest vector.
			b.builder.AddText(vec, textvec.StripHTML(status.Reblog.Content), weightBoostContent)
		}
	}
	followWeight := weightFollowBio / math.Sqrt(math.Max(minFollowDivisor, float64(len(following))))
	for _, followed := range following {
		b.builder.AddText(vec, textvec.StripHTML(followed.Note), followWeight)
	}
	textvec.Normalize(vec)
	return textvec.Top(vec, b.cfg.Profile.MaxInterests)
}

// resolveAccts resolves a list of API accounts to fully qualified accts.
func resolveAccts(accounts []crawler.Account, homeDomain string) []string {
	accts := make([]string, 0, len(accounts))
	for _, account := range accounts {
		accts = append(accts, model.ResolveAcct(account.Acct, homeDomain))
	}
	return accts
}

// collectHashtags gathers the hashtags of the owner's own statuses (not the
// tags of boosted accounts), counted by frequency, sorted by count descending
// (ties alphabetically), lowercased and capped at limit (no cap when
// limit <= 0).
func collectHashtags(statuses []crawler.Status, limit int) []string {
	counts := make(map[string]int)
	for _, status := range statuses {
		for _, tag := range status.Tags {
			name := strings.ToLower(strings.TrimSpace(tag.Name))
			if name == "" {
				continue
			}
			counts[name]++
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

// filterTags drops hashtags that tokenize to nothing (too short, pure
// numbers, stopwords or noise words), reusing the builder's token rules.
func filterTags(builder *textvec.Builder, tags []string) []string {
	kept := make([]string, 0, len(tags))
	for _, tag := range tags {
		if len(builder.Tokens(tag)) > 0 {
			kept = append(kept, tag)
		}
	}
	return kept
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
	if len(owner.Interests) > 0 {
		buf.WriteString("\n## Interests\n\n")
		for _, keyword := range owner.Interests {
			fmt.Fprintf(&buf, "- %s (%.2f)\n", keyword.Term, keyword.Weight)
		}
	}
	writeAcctSection(&buf, "Boosted", owner.Boosted)
	writeAcctSection(&buf, "Mentioned", owner.Mentioned)
	writeHashtagSection(&buf, owner.Instance, owner.Hashtags)
	buf.WriteString(storage.RenderDatesTable([][2]string{{"Updated", owner.Updated}}))
	return buf.String()
}

// writeHashtagSection appends the top hashtags, each linked to its tag page
// on the owner's instance.
func writeHashtagSection(buf *strings.Builder, instance string, hashtags []string) {
	if len(hashtags) == 0 {
		return
	}
	fmt.Fprintf(buf, "\n## Hashtags\n\n")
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
