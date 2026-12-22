package crawler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/storage"
	"github.com/exiguus/fedimatch/internal/textvec"
)

// Crawl run orchestration: the Runner, the worker pool and per-run reports.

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
