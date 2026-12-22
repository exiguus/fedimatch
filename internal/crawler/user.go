package crawler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"strings"
	"time"

	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
	"github.com/exiguus/fedimatch/internal/textvec"
)

// Per-user profiling: full profile crawls with avatars, statuses,
// connections and interest vectors, plus the user profile body.

// Keyword weights and storage caps for user profiling.
const (
	weightBio            = 2.0
	weightField          = 1.0
	weightName           = 0.5
	weightStatus         = 1.0
	maxKeywords          = 50
	maxDisplayedHashtags = 10
)

// crawlUser creates or updates the full profile of one account, including
// hashtags, languages and first-page connections.
func (r *Runner) crawlUser(
	ctx context.Context,
	mastodon *Mastodon,
	account Account,
	inst *model.Instance,
	report *Report,
) error {
	acct := model.ResolveAcct(account.Acct, inst.Domain)
	existing, _, err := r.store.LoadUser(acct)
	if err != nil {
		return fmt.Errorf("load user %s: %w", acct, err)
	}
	user := accountToUser(account, inst.Domain)
	if existing != nil {
		user.FirstSeen = existing.FirstSeen
		user.FirstMatched = existing.FirstMatched
		user.Hashtags = existing.Hashtags
		user.ContentKeywords = existing.ContentKeywords
		user.ProfileTags = existing.ProfileTags
		user.Following = existing.Following
		user.Followers = existing.Followers
		user.Languages = existing.Languages
		user.Avatar = existing.Avatar
		user.AvatarFetchedAt = existing.AvatarFetchedAt
	} else {
		user.FirstSeen = r.now().UTC().Format(time.RFC3339)
	}
	// Hashtags linked in the self-description (bio, profile fields) form the
	// profile tag section; they are merged with previously stored tags.
	user.ProfileTags = mergeStrings(user.ProfileTags, profileTagNames(account))
	if account.Avatar != "" {
		r.refreshAvatar(ctx, user, account.Avatar)
	}

	var statuses []Status
	haveStatuses := false
	fetched, statusErr := mastodon.Statuses(ctx, account.ID, r.cfg.Crawl.StatusesPerUser)
	if isHostDenied(statusErr) {
		return statusErr
	}
	if statusErr == nil {
		statuses = fetched
		haveStatuses = true
		r.mergeStatuses(user, statuses)
		if r.cfg.Crawl.FetchConnections {
			// Boosts and mentions inside the already-fetched statuses
			// seed discovery without any extra requests — this is the
			// fallback path for instances with empty follow APIs.
			if connErr := r.recordStatusConnections(user, statuses, inst, report); connErr != nil {
				return connErr
			}
		}
	} else {
		inst.Notes = strings.TrimSpace(inst.Notes + " statuses failed for " + acct)
	}
	if r.cfg.Crawl.FetchConnections {
		if connErr := r.recordConnections(ctx, mastodon, account, user, inst, report); connErr != nil {
			return connErr
		}
	}
	r.buildKeywords(user, statuses, haveStatuses)
	user.Stub = false
	user.Source = model.SourceDirectory
	user.LastCrawled = r.now().UTC().Format(time.RFC3339)
	if saveErr := r.store.SaveUser(user, userBody(user)); saveErr != nil {
		return fmt.Errorf("save user %s: %w", acct, saveErr)
	}
	report.ProfilesWritten++
	return nil
}

// avatarResult is the outcome of one avatar fetch attempt, remembered per
// run so each picture URL is fetched at most once per run.
type avatarResult struct {
	body []byte
	ext  string
	err  error
}

// refreshAvatar brings the user's profile picture up to date respecting the
// persistent cache: a fresh cached avatar (younger than CacheTTL, file
// present) is kept without fetching; otherwise the picture is fetched at
// most once per run and URL. A failed fetch keeps the previously cached
// avatar (if any); without a cache the user simply has no avatar. Only
// raster image types are accepted (SVG and unknown types are skipped so
// actively served files cannot carry scripts). Failures never abort the
// profile crawl.
func (r *Runner) refreshAvatar(ctx context.Context, user *model.User, avatarURL string) {
	if r.avatarFresh(user) {
		return
	}
	r.avatarMu.Lock()
	result, attempted := r.avatarAttempted[avatarURL]
	r.avatarMu.Unlock()
	if !attempted {
		result = r.fetchAvatar(ctx, avatarURL)
		r.avatarMu.Lock()
		// Double-check: a concurrent worker may have fetched the same URL
		// while this one was waiting on the per-host lock.
		if existing, ok := r.avatarAttempted[avatarURL]; ok {
			result = existing
		} else {
			r.avatarAttempted[avatarURL] = result
		}
		r.avatarMu.Unlock()
	}
	if result.err != nil {
		if isHostDenied(result.err) || isRateLimited(result.err) {
			// The client already logged the host skip once; stay quiet here.
			r.logger.DebugContext(ctx, "avatar skipped, host blocked for this run",
				slog.String("acct", user.Acct))
			return
		}
		r.logger.WarnContext(ctx, "avatar download failed, keeping cached avatar if any",
			slog.String("acct", user.Acct), slog.String("error", result.err.Error()))
		return
	}
	name := storage.SanitizeName(user.Acct) + result.ext
	if saveErr := r.store.SaveAvatar(name, result.body); saveErr != nil {
		r.logger.WarnContext(ctx, "avatar save failed",
			slog.String("acct", user.Acct), slog.String("error", saveErr.Error()))
		return
	}
	user.Avatar = name
	user.AvatarFetchedAt = r.now().UTC().Format(time.RFC3339)
}

// avatarFresh reports whether the user's cached avatar is still valid:
// a fetch timestamp younger than CacheTTL and the file present on disk.
func (r *Runner) avatarFresh(user *model.User) bool {
	if user.Avatar == "" || user.AvatarFetchedAt == "" || r.cfg.Crawl.CacheTTL <= 0 {
		return false
	}
	fetchedAt, err := parseTimeStr(user.AvatarFetchedAt)
	if err != nil {
		return false
	}
	if r.now().Sub(fetchedAt) >= r.cfg.Crawl.CacheTTL {
		return false
	}
	return r.store.HasAvatar(user.Avatar)
}

// fetchAvatar downloads one profile picture through the polite client and
// returns the outcome; nothing is stored here.
func (r *Runner) fetchAvatar(ctx context.Context, avatarURL string) avatarResult {
	body, contentType, err := r.client.GetImage(ctx, avatarURL)
	if err != nil {
		return avatarResult{body: nil, ext: "", err: fmt.Errorf("fetch avatar %s: %w", avatarURL, err)}
	}
	ext := avatarExtension(contentType)
	if ext == "" {
		return avatarResult{
			body: nil, ext: "",
			err: fmt.Errorf("unsupported avatar content type %q", contentType),
		}
	}
	return avatarResult{body: body, ext: ext, err: nil}
}

// avatarExtension maps an image Content-Type to a file extension. It
// returns an empty string for non-image or unsupported (e.g. SVG) types.
func avatarExtension(contentType string) string {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return ""
	}
	switch mediaType {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/avif":
		return ".avif"
	default:
		return ""
	}
}

// mergeStatuses merges hashtags (own toots and boosts), languages and the
// latest status date from the fetched statuses into the user profile.
func (r *Runner) mergeStatuses(user *model.User, statuses []Status) {
	hashtags := make([]string, 0, len(statuses))
	languages := make([]string, 0, len(statuses))
	latest := user.LastStatusAt
	for _, status := range statuses {
		hashtags = append(hashtags, statusTagNames(status)...)
		if status.Reblog != nil {
			// Boosted toots are content too: their tags count as well.
			hashtags = append(hashtags, statusTagNames(*status.Reblog)...)
		}
		if status.Language != "" {
			languages = append(languages, status.Language)
		}
		if status.CreatedAt > latest {
			latest = status.CreatedAt
		}
	}
	user.Hashtags = mergeStrings(user.Hashtags, hashtags)
	user.Languages = mergeStrings(user.Languages, languages)
	user.LastStatusAt = latest
}

// statusTagNames returns the lowercased, non-empty tag names of one status.
// Hashtags are used as they are: no stopword, verb or length filtering.
func statusTagNames(status Status) []string {
	names := make([]string, 0, len(status.Tags))
	for _, tag := range status.Tags {
		name := strings.ToLower(strings.TrimSpace(tag.Name))
		if name == "" {
			continue
		}
		names = append(names, name)
	}
	return names
}

// profileTagNames extracts the hashtags linked in the raw profile HTML
// (bio and field values) of an API account.
func profileTagNames(account Account) []string {
	tags := ExtractTags(ProfileNote(account.Note))
	for _, field := range account.Fields {
		tags = append(tags, ExtractTags(field.Value)...)
	}
	return tags
}

// recordConnections fetches the first page of following/followers, merges
// them into the user profile and records the connected instances as links
// and stubs.
func (r *Runner) recordConnections(
	ctx context.Context,
	mastodon *Mastodon,
	account Account,
	user *model.User,
	inst *model.Instance,
	report *Report,
) error {
	limit := r.cfg.Crawl.ConnectionsPerUser
	following, err := mastodon.Following(ctx, account.ID, limit)
	if err != nil {
		var budgetErr *BudgetExhaustedError
		if errors.As(err, &budgetErr) || isRateLimited(err) {
			return err
		}
		following = nil
	}
	followers, err := mastodon.Followers(ctx, account.ID, limit)
	if err != nil {
		var budgetErr *BudgetExhaustedError
		if errors.As(err, &budgetErr) || isRateLimited(err) {
			return err
		}
		followers = nil
	}

	followingAccts := make([]string, 0, len(following))
	for _, connected := range following {
		followingAccts = append(followingAccts, model.ResolveAcct(connected.Acct, inst.Domain))
	}
	followerAccts := make([]string, 0, len(followers))
	for _, connected := range followers {
		followerAccts = append(followerAccts, model.ResolveAcct(connected.Acct, inst.Domain))
	}
	user.Following = mergeStrings(user.Following, followingAccts)
	user.Followers = mergeStrings(user.Followers, followerAccts)

	for _, acct := range append(append([]string{}, followingAccts...), followerAccts...) {
		stubErr := r.recordConnection(acct, inst, report, model.SourceConnection, model.ViaConnection)
		if stubErr != nil {
			return stubErr
		}
	}
	return nil
}

// recordStatusConnections creates stubs and instance links for the accounts
// discovered in a user's statuses (boost authors and mentioned accounts).
// No extra requests are needed: the data is inside the statuses already
// fetched. This keeps discovery working on instances whose follow/follower
// API returns empty lists (e.g. snac).
func (r *Runner) recordStatusConnections(
	user *model.User,
	statuses []Status,
	inst *model.Instance,
	report *Report,
) error {
	boosted, mentioned := StatusAccounts(statuses, inst.Domain, user.Acct)
	for _, acct := range boosted {
		if err := r.recordConnection(acct, inst, report, model.SourceBoost, model.ViaStatus); err != nil {
			return err
		}
	}
	for _, acct := range mentioned {
		if err := r.recordConnection(acct, inst, report, model.SourceMention, model.ViaStatus); err != nil {
			return err
		}
	}
	return nil
}

// recordConnection creates stubs for a connected account and its home
// instance and links the current instance to it. source and via describe how
// the connection was discovered (follow list, boost, mention, ...).
func (r *Runner) recordConnection(
	acct string,
	inst *model.Instance,
	report *Report,
	source, via string,
) error {
	domain := model.DomainOf(acct, inst.Domain)
	if r.cfg.Crawl.Blacklisted(domain) {
		// Blacklisted instances never enter the graph: no stubs, no links.
		return nil
	}
	if _, created, err := r.store.EnsureUserStub(acct, source); err != nil {
		return fmt.Errorf("ensure user stub %s: %w", acct, err)
	} else if created {
		report.StubsCreated++
	}
	if domain == inst.Domain {
		return nil
	}
	inst.AddLink(domain, via)
	if _, created, err := r.store.EnsureInstanceStub(domain, via); err != nil {
		return fmt.Errorf("ensure instance stub %s: %w", domain, err)
	} else if created {
		report.StubsCreated++
	}
	return nil
}

// buildKeywords builds the word vectors of a user profile: the profile
// section (bio, name, profile fields) and the content section (own toots
// and boosted toots). Hashtags are deliberately NOT merged in: they are
// stored separately (user.Hashtags for content, user.ProfileTags for the
// profile) and matched as their own category in internal/matching.
// When no statuses could be fetched (haveStatuses false), previously
// stored content keywords are kept.
func (r *Runner) buildKeywords(user *model.User, statuses []Status, haveStatuses bool) {
	profile := textvec.Vector{}
	r.builder.AddText(profile, user.Bio, weightBio)
	r.builder.AddText(profile, user.DisplayName, weightName)
	for _, field := range user.Fields {
		r.builder.AddText(profile, field.Value, weightField)
	}
	textvec.Normalize(profile)
	user.Keywords = textvec.Top(profile, maxKeywords)
	if !haveStatuses {
		return
	}
	content := textvec.Vector{}
	for _, status := range statuses {
		r.builder.AddText(content, textvec.StripHTML(StatusContent(status.Content)), weightStatus)
		if status.Reblog != nil {
			r.builder.AddText(content, textvec.StripHTML(StatusContent(status.Reblog.Content)), weightStatus)
		}
	}
	textvec.Normalize(content)
	user.ContentKeywords = textvec.Top(content, maxKeywords)
}

// userBody renders the markdown body of a user profile.
func userBody(user *model.User) string {
	var buf strings.Builder
	name := user.DisplayName
	if name == "" {
		name = user.Username
	}
	fmt.Fprintf(&buf, "# %s (@%s)\n\n", name, user.Acct)
	if user.Stub {
		buf.WriteString("Stub profile (seen via " + user.Source + "), not yet crawled.\n\n")
	}
	if user.Bio != "" {
		buf.WriteString(user.Bio + "\n\n")
	}
	fmt.Fprintf(&buf, "- Home instance: [%s](../instances/%s.md)\n", user.Instance, storage.SanitizeName(user.Instance))
	fmt.Fprintf(&buf, "- Profile: %s\n", user.URL)
	writeKeywordLine(&buf, "Interests (profile)", user.Keywords)
	writeKeywordLine(&buf, "Interests (toots)", user.ContentKeywords)
	writeUserTagSection(&buf, "Profile hashtags", user.Instance, user.ProfileTags)
	writeUserTagSection(&buf, "Hashtags (toots)", user.Instance, user.Hashtags)
	if len(user.Following) > 0 {
		fmt.Fprintf(&buf, "- Known following: %s\n", strings.Join(user.Following, ", "))
	}
	if len(user.Followers) > 0 {
		fmt.Fprintf(&buf, "- Known followers: %s\n", strings.Join(user.Followers, ", "))
	}
	buf.WriteString(storage.RenderDatesTable([][2]string{
		{"Created", user.CreatedAt},
		{"Last status", user.LastStatusAt},
		{"Last crawled", user.LastCrawled},
		{"First seen", user.FirstSeen},
	}))
	return buf.String()
}

// writeKeywordLine appends one weighted term list line, if the list is
// not empty.
func writeKeywordLine(buf *strings.Builder, title string, keywords []model.Keyword) {
	if len(keywords) == 0 {
		return
	}
	terms := make([]string, 0, len(keywords))
	for _, keyword := range keywords {
		terms = append(terms, fmt.Sprintf("%s (%.2f)", keyword.Term, keyword.Weight))
	}
	fmt.Fprintf(buf, "- %s: %s\n", title, strings.Join(terms, ", "))
}

// writeUserTagSection appends a hashtag section of a user profile, each tag
// linked to its tag page on the user's instance.
func writeUserTagSection(buf *strings.Builder, title, instance string, tags []string) {
	if len(tags) == 0 {
		return
	}
	fmt.Fprintf(buf, "\n## %s\n\n", title)
	for idx, tag := range tags {
		if idx >= maxDisplayedHashtags {
			break
		}
		fmt.Fprintf(buf, "- [#%s](%s)\n", tag, model.TagURL(instance, tag))
	}
	buf.WriteString("\n")
}

// stubMarker returns a marker suffix for stub users in listings.
func stubMarker(user *model.User) string {
	if user.Stub {
		return " (stub)"
	}
	return ""
}
