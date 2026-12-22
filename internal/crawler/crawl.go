package crawler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
	"github.com/exiguus/fedimatch/internal/textvec"
)

// Keyword weights and storage caps for user profiling.
const (
	weightBio               = 2.0
	weightField             = 1.0
	weightName              = 0.5
	weightStatus            = 1.0
	maxKeywords             = 50
	maxStoredConnections    = 50
	requestsPerUser         = 3
	maxUsersListedInBody    = 50
	maxPeersListedInBody    = 50
	maxDisplayedHashtags    = 10
	instancePathAPIPrefix   = "/api/"
	softwareMastodon        = "mastodon"
	defaultCrawlQueueSource = "crawl_queue"
	// ownerNetworkPriority ranks the owner's own network (instance, follows,
	// followers, boosts, mentions) above peer-discovered instances in the
	// crawl queue. It must exceed any realistic link count.
	ownerNetworkPriority = 1000
)

// Report summarizes one crawl run.
type Report struct {
	InstancesVisited int
	InstancesSkipped int
	UsersSeen        int
	ProfilesWritten  int
	StubsCreated     int
	Notes            []string
}

// merge adds another worker's report into this one (used after the
// concurrent workers finish).
func (r *Report) merge(other *Report) {
	r.InstancesVisited += other.InstancesVisited
	r.InstancesSkipped += other.InstancesSkipped
	r.UsersSeen += other.UsersSeen
	r.ProfilesWritten += other.ProfilesWritten
	r.StubsCreated += other.StubsCreated
	r.Notes = append(r.Notes, other.Notes...)
}

// queueEntry is a crawl candidate instance.
type queueEntry struct {
	domain      string
	lastCrawled time.Time
	links       int
}

// Runner executes gentle crawl runs over fediverse instances.
type Runner struct {
	cfg             config.Config
	store           *storage.Store
	client          *Client
	logger          *slog.Logger
	now             func() time.Time
	builder         *textvec.Builder
	avatarMu        sync.Mutex
	avatarAttempted map[string]avatarResult
}

// NewRunner returns a Runner with its own polite client (with the persistent
// robots.txt cache enabled).
func NewRunner(cfg config.Config, store *storage.Store, logger *slog.Logger) *Runner {
	client := NewClientWithCache(cfg.Crawl, logger, schemeHTTPS, store, time.Now)
	return NewRunnerWithClient(cfg, store, logger, client, time.Now)
}

// NewRunnerWithClient returns a Runner with an injected client and clock
// (used in tests).
func NewRunnerWithClient(
	cfg config.Config,
	store *storage.Store,
	logger *slog.Logger,
	client *Client,
	now func() time.Time,
) *Runner {
	return &Runner{
		cfg:             cfg,
		store:           store,
		client:          client,
		logger:          logger,
		now:             now,
		builder:         textvec.NewBuilderWithExtraDir(cfg.Text.ExtraStopwords, cfg.Text.DictDir),
		avatarMu:        sync.Mutex{},
		avatarAttempted: make(map[string]avatarResult),
	}
}

// Run executes one gentle crawl run: at most MaxInstancesPerRun instances,
// at most MaxUsersPerInstance users per instance, within the request budget.
func (r *Runner) Run(ctx context.Context) (Report, error) {
	report := Report{
		InstancesVisited: 0,
		InstancesSkipped: 0,
		UsersSeen:        0,
		ProfilesWritten:  0,
		StubsCreated:     0,
		Notes:            nil,
	}
	prunedUsers, prunedInstances, perr := r.store.PruneExpiredStubs(r.now(), r.cfg.Crawl.StubTTL)
	if perr != nil {
		return report, fmt.Errorf("prune expired stubs: %w", perr)
	}
	if prunedUsers > 0 || prunedInstances > 0 {
		r.logger.InfoContext(ctx, "pruned expired stubs",
			slog.Int("users", prunedUsers), slog.Int("instances", prunedInstances))
	}
	queue, err := r.buildQueue()
	if err != nil {
		return report, fmt.Errorf("build crawl queue: %w", err)
	}
	workers := min(r.cfg.Crawl.MaxConcurrentInstances, len(queue))
	if workers < 1 {
		workers = 1
	}
	r.logger.InfoContext(ctx, "crawl run started",
		slog.Int("instances_queued", len(queue)),
		slog.Int("workers", workers),
		slog.Int("budget", r.client.BudgetLeft()))
	jobs := &crawlJobs{
		queue:   queue,
		next:    atomic.Int32{},
		abort:   atomic.Bool{},
		runErr:  nil,
		errOnce: sync.Once{},
	}
	reports := make([]Report, workers)
	var group sync.WaitGroup
	for w := range workers {
		group.Add(1)
		go func() {
			defer group.Done()
			r.worker(ctx, jobs, &reports[w])
		}()
	}
	group.Wait()
	for w := range reports {
		report.merge(&reports[w])
	}
	if jobs.runErr != nil {
		return report, jobs.runErr
	}
	r.logger.InfoContext(ctx, "crawl run finished",
		slog.Int("visited", report.InstancesVisited),
		slog.Int("skipped", report.InstancesSkipped),
		slog.Int("users_seen", report.UsersSeen),
		slog.Int("profiles_written", report.ProfilesWritten))
	return report, nil
}

// crawlJobs shares the work distribution state between the worker
// goroutines of one crawl run.
type crawlJobs struct {
	queue   []queueEntry
	next    atomic.Int32
	abort   atomic.Bool
	runErr  error
	errOnce sync.Once
}

// take returns the next queue entry, or false when the queue is empty or
// the run is aborting.
func (j *crawlJobs) take() (queueEntry, bool) {
	if j.abort.Load() {
		return queueEntry{domain: "", lastCrawled: time.Time{}, links: 0}, false
	}
	idx := int(j.next.Add(1)) - 1
	if idx >= len(j.queue) {
		return queueEntry{domain: "", lastCrawled: time.Time{}, links: 0}, false
	}
	return j.queue[idx], true
}

// fail records the first run-level error and stops the workers.
func (j *crawlJobs) fail(err error) {
	j.errOnce.Do(func() { j.runErr = err })
	j.abort.Store(true)
}

// worker processes queue entries until the queue is empty or the run aborts.
// Each worker keeps its own report; Run merges them after the WaitGroup.
func (r *Runner) worker(ctx context.Context, jobs *crawlJobs, local *Report) {
	first := true
	for {
		entry, ok := jobs.take()
		if !ok {
			return
		}
		if r.client.BudgetLeft() <= 0 {
			local.Notes = append(local.Notes, "request budget exhausted")
			jobs.abort.Store(true)
			return
		}
		if !first {
			if waitErr := r.client.wait(ctx, r.cfg.Crawl.BetweenInstances); waitErr != nil {
				jobs.fail(fmt.Errorf("wait between instances: %w", waitErr))
				return
			}
		}
		first = false
		r.crawlOne(ctx, entry.domain, local, jobs)
	}
}

// crawlOne crawls one instance and classifies errors: budget errors abort
// the run gently; rate-limit errors skip the instance (the client backs the
// host off for the rest of the run) while the run continues with the
// remaining instances; other errors are noted and the run continues.
func (r *Runner) crawlOne(ctx context.Context, domain string, local *Report, jobs *crawlJobs) {
	crawlErr := r.crawlInstance(ctx, domain, local)
	if crawlErr == nil {
		return
	}
	var budgetErr *BudgetExhaustedError
	switch {
	case errors.As(crawlErr, &budgetErr):
		local.Notes = append(local.Notes, "request budget exhausted")
		jobs.abort.Store(true)
	case isRateLimited(crawlErr):
		local.InstancesSkipped++
		local.Notes = append(local.Notes, fmt.Sprintf("%s: rate limited, skipping instance", domain))
	default:
		local.Notes = append(local.Notes, fmt.Sprintf("%s: %v", domain, crawlErr))
	}
}

// candidateMap collects crawl candidate instances by domain.
type candidateMap map[string]*queueEntry

// add registers a domain as crawl candidate, accumulating link counts.
func (candidates candidateMap) add(domain string, links int) {
	if domain == "" || !strings.Contains(domain, ".") {
		return
	}
	entry, ok := candidates[domain]
	if !ok {
		candidates[domain] = &queueEntry{domain: domain, lastCrawled: time.Time{}, links: links}
		return
	}
	entry.links += links
}

// set registers a domain with its known last-crawl time and link count.
func (candidates candidateMap) set(entry queueEntry) {
	candidates[entry.domain] = &entry
}

// buildQueue collects crawl candidates from the store (own instance, own
// follow/follower lists, known users' home instances, linked instances),
// filters recently crawled ones, sorts and caps the queue.
func (r *Runner) buildQueue() ([]queueEntry, error) {
	candidates := candidateMap{}
	if err := r.addKnownInstances(candidates); err != nil {
		return nil, err
	}
	if err := r.addOwnerNetwork(candidates); err != nil {
		return nil, err
	}
	if err := r.addUserHomes(candidates); err != nil {
		return nil, err
	}
	queue := make([]queueEntry, 0, len(candidates))
	for _, entry := range candidates {
		if r.cfg.Crawl.Blacklisted(entry.domain) {
			continue
		}
		if !r.recentlyCrawled(entry.lastCrawled) {
			queue = append(queue, *entry)
		}
	}
	sortQueue(queue)
	if len(queue) > r.cfg.Crawl.MaxInstancesPerRun {
		queue = queue[:r.cfg.Crawl.MaxInstancesPerRun]
	}
	return queue, nil
}

// addKnownInstances registers stored instances and their linked instances.
func (r *Runner) addKnownInstances(candidates candidateMap) error {
	instances, err := r.store.ListInstances()
	if err != nil {
		return fmt.Errorf("list instances: %w", err)
	}
	for _, inst := range instances {
		lastCrawled, _ := parseTimeStr(inst.LastCrawled)
		candidates.set(queueEntry{
			domain: inst.Domain, lastCrawled: lastCrawled, links: len(inst.LinkedInstances),
		})
		for _, link := range inst.LinkedInstances {
			candidates.add(link.Domain, 1)
		}
	}
	return nil
}

// addOwnerNetwork registers the owner's instance and the home instances of
// the owner's follows, followers and status interactions (boosts, mentions).
// These get the owner-network priority so the near network is crawled before
// peer-discovered instances — it is the strongest discovery signal.
func (r *Runner) addOwnerNetwork(candidates candidateMap) error {
	owner, _, err := r.store.LoadMe()
	if err != nil {
		return fmt.Errorf("load owner profile: %w", err)
	}
	if owner == nil {
		return nil
	}
	candidates.add(owner.Instance, ownerNetworkPriority)
	network := make([]string, 0, len(owner.Following)+len(owner.Followers)+len(owner.Boosted)+len(owner.Mentioned))
	network = append(network, owner.Following...)
	network = append(network, owner.Followers...)
	network = append(network, owner.Boosted...)
	network = append(network, owner.Mentioned...)
	for _, acct := range network {
		candidates.add(model.DomainOf(acct, owner.Instance), ownerNetworkPriority)
	}
	return nil
}

// addUserHomes registers the home instances of all known users.
func (r *Runner) addUserHomes(candidates candidateMap) error {
	users, err := r.store.ListUsers()
	if err != nil {
		return fmt.Errorf("list users: %w", err)
	}
	for _, user := range users {
		candidates.add(user.Instance, 0)
	}
	return nil
}

// sortQueue orders the queue: never-crawled first, then oldest crawl, then
// most links, then domain name.
func sortQueue(queue []queueEntry) {
	sort.Slice(queue, func(first, second int) bool {
		left, right := queue[first], queue[second]
		if left.lastCrawled.IsZero() != right.lastCrawled.IsZero() {
			return left.lastCrawled.IsZero()
		}
		if !left.lastCrawled.Equal(right.lastCrawled) {
			return left.lastCrawled.Before(right.lastCrawled)
		}
		if left.links != right.links {
			return left.links > right.links
		}
		return left.domain < right.domain
	})
}

// recentlyCrawled reports whether the instance was crawled within the
// configured recrawl interval.
func (r *Runner) recentlyCrawled(lastCrawled time.Time) bool {
	if lastCrawled.IsZero() {
		return false
	}
	return r.now().Sub(lastCrawled) < r.cfg.Crawl.RecrawlInterval
}

// crawlInstance crawls a single instance: robots.txt, info, peers, directory
// and user profiles. Errors are recorded on the instance profile; typed
// errors (budget, rate limit, denied host) are returned to stop the instance
// crawl early.
func (r *Runner) crawlInstance(ctx context.Context, domain string, report *Report) error {
	if r.cfg.Crawl.Blacklisted(domain) {
		r.logger.InfoContext(ctx, "skipping blacklisted instance", slog.String("domain", domain))
		report.InstancesSkipped++
		return nil
	}
	inst, _, err := r.store.EnsureInstanceStub(domain, defaultCrawlQueueSource)
	if err != nil {
		return fmt.Errorf("ensure instance stub: %w", err)
	}
	proceed, err := r.checkRobots(ctx, inst, report, domain)
	if err != nil {
		return err
	}
	if !proceed {
		return nil
	}

	mastodon := NewMastodon(r.client, domain)
	compatible, infoErr := r.fetchInstanceInfo(ctx, mastodon, inst)
	if infoErr != nil {
		var budgetErr *BudgetExhaustedError
		if errors.As(infoErr, &budgetErr) || isRateLimited(infoErr) {
			return infoErr
		}
		r.markInstance(inst, model.StatusError, "instance info failed: "+infoErr.Error())
		report.InstancesSkipped++
		return r.saveInstance(inst)
	}
	if !compatible {
		r.markInstance(inst, model.StatusUnsupported, "no Mastodon-compatible API")
		report.InstancesSkipped++
		return r.saveInstance(inst)
	}

	if peerErr := r.fetchPeers(ctx, mastodon, inst, report); peerErr != nil {
		var budgetErr *BudgetExhaustedError
		if errors.As(peerErr, &budgetErr) || isRateLimited(peerErr) {
			return peerErr
		}
		if isHostDenied(peerErr) {
			return r.skipInstance(inst, report, peerErr.Error())
		}
		inst.Notes = strings.TrimSpace(inst.Notes + " peers: " + peerErr.Error())
	}
	if dirErr := r.crawlDirectory(ctx, mastodon, inst, report); dirErr != nil {
		if isHostDenied(dirErr) {
			return r.skipInstance(inst, report, dirErr.Error())
		}
		return dirErr
	}

	if countErr := r.refreshInstanceCounts(inst); countErr != nil {
		return countErr
	}
	inst.LastCrawled = r.now().UTC().Format(time.RFC3339)
	inst.CrawlStatus = model.StatusOK
	report.InstancesVisited++
	return r.saveInstance(inst)
}

// markInstance sets status, notes and the crawl timestamp on an instance.
func (r *Runner) markInstance(inst *model.Instance, status, note string) {
	inst.CrawlStatus = status
	inst.Notes = note
	inst.LastCrawled = r.now().UTC().Format(time.RFC3339)
}

// isHostDenied reports whether err is a HostDeniedError: the host answered
// too many requests with HTTP 401/403 and is skipped for the rest of the run.
func isHostDenied(err error) bool {
	var deniedErr *HostDeniedError
	return errors.As(err, &deniedErr)
}

// isRateLimited reports whether err is a rate-limit error: either the server
// answered HTTP 429 (RateLimitedError) or the host is skipped for the rest
// of the run after an earlier 429 (HostRateLimitedError).
func isRateLimited(err error) bool {
	var rateErr *RateLimitedError
	var hostErr *HostRateLimitedError
	return errors.As(err, &rateErr) || errors.As(err, &hostErr)
}

// skipInstance marks the instance as failed with note, counts it as skipped
// and saves it.
func (r *Runner) skipInstance(inst *model.Instance, report *Report, note string) error {
	r.markInstance(inst, model.StatusError, note)
	report.InstancesSkipped++
	return r.saveInstance(inst)
}

// checkRobots loads the robots.txt rules for domain and applies them to the
// instance. Fetch failures and disallowed API paths mark and save the
// instance as skipped; the own-instance exception crawls anyway, as
// configured. It reports whether crawling may proceed; a nil error with
// proceed=false means the instance was skipped gently and the run continues.
func (r *Runner) checkRobots(ctx context.Context, inst *model.Instance, report *Report, domain string) (bool, error) {
	rules, err := r.client.robotsFor(ctx, domain)
	if err != nil {
		note := "robots.txt fetch failed: " + err.Error()
		if isHostDenied(err) {
			note = err.Error()
		}
		return false, r.skipInstance(inst, report, note)
	}
	if rules.allowed(instancePathAPIPrefix) {
		inst.RobotsAllowed = true
		return true, nil
	}
	inst.RobotsAllowed = false
	if r.client.EnforcesRobots(domain) {
		r.markInstance(inst, model.StatusRobotsDenied, "robots.txt disallows API paths")
		report.InstancesSkipped++
		return false, r.saveInstance(inst)
	}
	// Own-instance exception: record the true robots verdict but crawl
	// anyway, as configured.
	r.logger.WarnContext(ctx, "robots.txt disallows API paths; own-instance exception applies",
		slog.String("domain", domain))
	return true, nil
}

// fetchInstanceInfo tries /api/v2/instance, /api/v1/instance and nodeinfo.
// It reports whether the instance speaks a Mastodon-compatible API.
func (r *Runner) fetchInstanceInfo(ctx context.Context, mastodon *Mastodon, inst *model.Instance) (bool, error) {
	if info, err := mastodon.InstanceV2(ctx); err == nil {
		inst.Software = softwareMastodon
		inst.Version = info.Version
		inst.Title = info.Title
		inst.Description = textvec.StripHTML(info.Description)
		inst.URL = mastodon.Base()
		return true, nil
	}
	if info, err := mastodon.InstanceV1(ctx); err == nil {
		inst.Software = softwareMastodon
		inst.Version = info.Version
		inst.Title = info.Title
		description := info.ShortDescription
		if description == "" {
			description = info.Description
		}
		inst.Description = textvec.StripHTML(description)
		inst.URL = mastodon.Base()
		return true, nil
	}
	info, err := mastodon.NodeInfo(ctx)
	if err != nil {
		return false, fmt.Errorf("nodeinfo: %w", err)
	}
	inst.Software = info.Software.Name
	inst.Version = info.Software.Version
	inst.URL = mastodon.Base()
	return isMastodonCompatible(info.Software.Name), nil
}

// fetchPeers records the instance's peer list as links and creates stub
// profiles for newly discovered peer instances.
func (r *Runner) fetchPeers(ctx context.Context, mastodon *Mastodon, inst *model.Instance, report *Report) error {
	peers, err := mastodon.Peers(ctx)
	if err != nil {
		return fmt.Errorf("peers: %w", err)
	}
	inst.PeersCount = len(peers)
	stored := 0
	for _, peer := range peers {
		if stored >= r.cfg.Crawl.MaxStoredPeers {
			break
		}
		if !strings.Contains(peer, ".") {
			continue
		}
		if r.cfg.Crawl.Blacklisted(peer) {
			continue
		}
		inst.AddLink(peer, model.ViaPeers)
		if _, created, stubErr := r.store.EnsureInstanceStub(peer, model.ViaPeers); stubErr != nil {
			return fmt.Errorf("ensure peer stub %s: %w", peer, stubErr)
		} else if created {
			report.StubsCreated++
		}
		stored++
	}
	return nil
}

// crawlDirectory profiles up to MaxUsersPerInstance users from the public
// directory of the instance.
func (r *Runner) crawlDirectory(ctx context.Context, mastodon *Mastodon, inst *model.Instance, report *Report) error {
	accounts, err := mastodon.Directory(ctx, r.cfg.Crawl.MaxUsersPerInstance)
	if err != nil {
		return r.directoryUnavailable(ctx, inst, err)
	}
	inst.DirectoryEnabled = true
	for _, account := range accounts {
		if r.client.BudgetLeft() < requestsPerUser {
			report.Notes = append(report.Notes, "budget low, stopping user profiling on "+inst.Domain)
			break
		}
		report.UsersSeen++
		if account.Bot && r.cfg.Crawl.SkipBots {
			continue
		}
		if userErr := r.crawlUser(ctx, mastodon, account, inst, report); userErr != nil {
			return userErr
		}
	}
	return nil
}

// directoryUnavailable marks the instance directory as unavailable and logs
// the reason. The error is tolerated: the instance stays mapped. A denied or
// rate-limited host is not tolerated: the error propagates so the instance
// crawl stops early.
func (r *Runner) directoryUnavailable(ctx context.Context, inst *model.Instance, err error) error {
	if isHostDenied(err) || isRateLimited(err) {
		return err
	}
	inst.DirectoryEnabled = false
	inst.Notes = strings.TrimSpace(inst.Notes + " directory unavailable")
	r.logger.InfoContext(ctx, "directory unavailable",
		slog.String("domain", inst.Domain), slog.Any("err", err))
	return nil
}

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

// refreshInstanceCounts recomputes users found and profiles created from the
// stored user profiles.
func (r *Runner) refreshInstanceCounts(inst *model.Instance) error {
	users, err := r.store.ListUsers()
	if err != nil {
		return fmt.Errorf("list users for counts: %w", err)
	}
	inst.UsersFound = 0
	inst.ProfilesCreated = 0
	for _, user := range users {
		if user.Instance != inst.Domain {
			continue
		}
		inst.UsersFound++
		if !user.Stub {
			inst.ProfilesCreated++
		}
	}
	return nil
}

// saveInstance writes the instance profile with a freshly generated body.
func (r *Runner) saveInstance(inst *model.Instance) error {
	body, err := r.instanceBody(inst)
	if err != nil {
		return err
	}
	if serr := r.store.SaveInstance(inst, body); serr != nil {
		return fmt.Errorf("save instance %s: %w", inst.Domain, serr)
	}
	return nil
}

// instanceBody renders the markdown body of an instance profile.
func (r *Runner) instanceBody(inst *model.Instance) (string, error) {
	var buf strings.Builder
	fmt.Fprintf(&buf, "# %s\n\n", inst.Domain)
	if inst.Description != "" {
		buf.WriteString(inst.Description + "\n\n")
	}
	fmt.Fprintf(&buf, "- Software: %s %s\n", inst.Software, inst.Version)
	fmt.Fprintf(&buf, "- Crawl status: %s\n", inst.CrawlStatus)
	fmt.Fprintf(&buf, "- Users found: %d (profiles created: %d)\n", inst.UsersFound, inst.ProfilesCreated)
	if inst.PeersCount > 0 {
		fmt.Fprintf(&buf, "- Peers known: %d\n", inst.PeersCount)
	}
	if len(inst.LinkedInstances) > 0 {
		buf.WriteString("\n## Linked instances\n\n")
		listed := 0
		for _, link := range inst.LinkedInstances {
			if listed >= maxPeersListedInBody {
				break
			}
			fmt.Fprintf(&buf, "- [%s](../instances/%s.md) via %s (x%d)\n",
				link.Domain, storage.SanitizeName(link.Domain), link.Via, link.Count)
			listed++
		}
	}
	users, err := r.store.ListUsers()
	if err != nil {
		return "", fmt.Errorf("list users for instance body: %w", err)
	}
	buf.WriteString("\n## Users found here\n\n")
	listed := 0
	for _, user := range users {
		if user.Instance != inst.Domain || listed >= maxUsersListedInBody {
			continue
		}
		fmt.Fprintf(&buf, "- [%s](../users/%s.md)%s\n", user.Acct, storage.SanitizeName(user.Acct), stubMarker(user))
		listed++
	}
	buf.WriteString(storage.RenderDatesTable([][2]string{
		{"First seen", inst.FirstSeen},
		{"Last crawled", inst.LastCrawled},
	}))
	return buf.String(), nil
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

// parseTimeStr parses an RFC3339 timestamp, returning the zero time on
// empty or invalid input.
func parseTimeStr(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse time %q: %w", value, err)
	}
	return parsed, nil
}
