package crawler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
	"github.com/exiguus/fedimatch/internal/textvec"
)

// Per-instance crawling: robots.txt check, instance info, peers, directory
// and the instance profile body.

// Crawl limits and labels for instance profiling.
const (
	requestsPerUser         = 3
	maxUsersListedInBody    = 50
	maxPeersListedInBody    = 50
	instancePathAPIPrefix   = "/api/"
	defaultCrawlQueueSource = "crawl_queue"
)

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
