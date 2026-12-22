package crawler

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/exiguus/fedimatch/internal/model"
)

// Crawl queue building: candidates from stored instances, the owner's
// network and known user homes, filtered by blacklist and recrawl interval,
// then sorted and capped.

// ownerNetworkPriority ranks the owner's own network (instance, follows,
// followers, boosts, mentions) above peer-discovered instances in the
// crawl queue. It must exceed any realistic link count.
const ownerNetworkPriority = 1000

// queueEntry is a crawl candidate instance.
type queueEntry struct {
	domain      string
	lastCrawled time.Time
	links       int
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
