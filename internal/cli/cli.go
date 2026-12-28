// Package cli implements the fedimatch command-line interface: subcommand
// dispatch, dotenv and configuration loading, and logger setup.
package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/exiguus/fedimatch"
	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/crawler"
	"github.com/exiguus/fedimatch/internal/maps"
	"github.com/exiguus/fedimatch/internal/matching"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/notify"
	"github.com/exiguus/fedimatch/internal/profile"
	"github.com/exiguus/fedimatch/internal/sitegen"
	"github.com/exiguus/fedimatch/internal/storage"
)

const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2

	logLevelDebug = "debug"
	logLevelWarn  = "warn"
	logLevelError = "error"

	usageText = `fedimatch — gentle fediverse crawler and matching bot

Usage: fedimatch <command>

Commands:
  serve     Start the HTTP server (default when no command is given).
  profile   Refresh the owner profile (me.md) from the home instance.
  crawl     Politely crawl up to the configured number of instances.
  maps      Regenerate map-instances.md and map-users.md.
  match     Score all users and write matches/latest.md.
  notify    Send the best unsent match via Telegram.
  sitegen   Generate the static website from the markdown data.
  run       Pipeline: crawl -> maps -> match -> sitegen.
  help      Show this help text.

Configuration is read from the environment and the gitignored .env file
(see .env.example for the full reference).`
)

// unknownCommandError marks an unrecognized subcommand so Main can print
// the usage text and exit with a usage error code.
type unknownCommandError struct {
	Command string
}

func (e *unknownCommandError) Error() string {
	return fmt.Sprintf("unknown command %q", e.Command)
}

// Main is the entrypoint of the fedimatch executable. It loads the dotenv
// file and the configuration, then runs the requested subcommand (serve by
// default). It returns the process exit code.
func Main(args []string) int {
	logger := newLogger()
	loadEnvFile(logger)

	cfg := config.Load()

	command := "serve"
	if len(args) > 0 {
		command = args[0]
	}
	if command == "help" || command == "-h" || command == "--help" {
		fmt.Fprint(os.Stderr, usageText)
		return exitOK
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store := storage.New(cfg.DataDir)
	logConfigWarnings(ctx, command, logger)
	started := time.Now()
	runErr := runCommand(ctx, command, cfg, store, logger)
	for _, file := range store.CorruptFiles() {
		logger.WarnContext(ctx, "quarantined corrupt markdown file",
			slog.String("path", file.Path), slog.Any("err", file.Err))
	}
	result := commandResult{Command: command, Err: runErr, Started: started}
	sender := notify.NewSender(cfg, store, logger)
	return finishCommand(ctx, cfg, store, logger, result, sender, time.Now)
}

// commandResult bundles the outcome of one dispatched command for
// finishCommand.
type commandResult struct {
	Command string
	Err     error
	Started time.Time
}

// finishCommand records the outcome of a finished command and returns the
// process exit code: it writes the run status file (except for usage
// errors), logs failures and sends a Telegram failure alert when configured
// and enabled. Status writing and alert delivery are best effort — they
// never change the exit code.
func finishCommand(
	ctx context.Context,
	cfg config.Config,
	store *storage.Store,
	logger *slog.Logger,
	result commandResult,
	sender *notify.Sender,
	now func() time.Time,
) int {
	var usageErr *unknownCommandError
	if errors.As(result.Err, &usageErr) {
		fmt.Fprintf(os.Stderr, "%v\n\n", result.Err)
		fmt.Fprint(os.Stderr, usageText)
		return exitUsage
	}
	writeRunStatus(ctx, store, logger, result, now())
	if result.Err == nil {
		return exitOK
	}
	logger.ErrorContext(ctx, "command failed",
		slog.String("command", result.Command), slog.Any("err", result.Err))
	sendFailureAlert(ctx, cfg, logger, result, sender)
	return exitError
}

// writeRunStatus saves the outcome of a command as status.md in the data
// directory so failed cron runs stay visible after the fact. Write failures
// are logged and otherwise ignored: observability must not break the work.
func writeRunStatus(
	ctx context.Context,
	store *storage.Store,
	logger *slog.Logger,
	result commandResult,
	finished time.Time,
) {
	status := &model.RunStatus{
		Type:     model.TypeRunStatus,
		Command:  result.Command,
		Started:  result.Started.UTC().Format(time.RFC3339),
		Finished: finished.UTC().Format(time.RFC3339),
		OK:       result.Err == nil,
		Error:    "",
	}
	outcome := "ok"
	if result.Err != nil {
		status.Error = result.Err.Error()
		outcome = "failed: " + result.Err.Error()
	}
	body := "# fedimatch run status\n\n" +
		"- Command: `" + result.Command + "`\n" +
		"- Started: " + status.Started + "\n" +
		"- Finished: " + status.Finished + "\n" +
		"- Result: " + outcome + "\n"
	if serr := store.SaveRunStatus(status, body); serr != nil {
		logger.WarnContext(ctx, "write run status failed", slog.Any("err", serr))
	}
}

// sendFailureAlert notifies the owner about a failed command via Telegram
// when credentials are configured and alerting is enabled. Delivery is best
// effort: a failed alert is logged and never changes the exit code.
func sendFailureAlert(
	ctx context.Context,
	cfg config.Config,
	logger *slog.Logger,
	result commandResult,
	sender *notify.Sender,
) {
	if sender == nil || !cfg.Telegram.AlertOnFailure ||
		cfg.Telegram.Token == "" || cfg.Telegram.ChatID == "" {
		return
	}
	if err := sender.SendAlert(ctx, result.Command, result.Err); err != nil {
		logger.WarnContext(ctx, "telegram failure alert failed", slog.Any("err", err))
		return
	}
	logger.InfoContext(ctx, "telegram failure alert sent", slog.String("command", result.Command))
}

// logConfigWarnings logs configuration problems that do not stop the command
// (silent fallbacks to defaults, invalid settings the command does not use)
// as warnings, so misconfiguration stays visible without breaking the run.
func logConfigWarnings(ctx context.Context, command string, logger *slog.Logger) {
	for _, warning := range config.FallbackWarnings(command) {
		logger.WarnContext(ctx, "configuration warning", slog.Any("err", warning))
	}
}

// runCommand validates the configuration for the given command and then
// dispatches it. Validation failures are returned like any other command
// failure so they are recorded in status.md and alerted on; unknown commands
// pass validation and are reported by dispatch as usage errors.
func runCommand(
	ctx context.Context,
	command string,
	cfg config.Config,
	store *storage.Store,
	logger *slog.Logger,
) error {
	if err := cfg.Validate(command); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	return dispatch(ctx, command, cfg, store, logger)
}

// dispatch runs a single subcommand.
func dispatch(
	ctx context.Context,
	command string,
	cfg config.Config,
	store *storage.Store,
	logger *slog.Logger,
) error {
	switch command {
	case "serve":
		if err := fedimatch.Run(cfg, logger); err != nil {
			return fmt.Errorf("serve: %w", err)
		}
		return nil
	case "profile":
		return runProfile(ctx, cfg, store, logger)
	case "crawl":
		return runCrawl(ctx, cfg, store, logger)
	case "maps":
		return runMaps(cfg, store, logger)
	case "match":
		return runMatch(ctx, cfg, store, logger)
	case "notify":
		return runNotify(ctx, cfg, store, logger)
	case "sitegen":
		return runSitegen(ctx, cfg, store, logger)
	case "run":
		return runPipeline(ctx, cfg, store, logger)
	default:
		return &unknownCommandError{Command: command}
	}
}

// runProfile refreshes the owner profile from the home instance.
func runProfile(ctx context.Context, cfg config.Config, store *storage.Store, logger *slog.Logger) error {
	builder := profile.NewBuilder(cfg, store, logger)
	if err := builder.Run(ctx); err != nil {
		return fmt.Errorf("build owner profile: %w", err)
	}
	logger.InfoContext(ctx, "owner profile refreshed")
	return nil
}

// runCrawl politely crawls the next batch of instances.
func runCrawl(ctx context.Context, cfg config.Config, store *storage.Store, logger *slog.Logger) error {
	runner := crawler.NewRunner(cfg, store, logger)
	report, err := runner.Run(ctx)
	if err != nil {
		return fmt.Errorf("crawl: %w", err)
	}
	logger.InfoContext(ctx, "crawl finished",
		slog.Int("instances_visited", report.InstancesVisited),
		slog.Int("instances_skipped", report.InstancesSkipped),
		slog.Int("users_seen", report.UsersSeen),
		slog.Int("profiles_written", report.ProfilesWritten),
		slog.Int("stubs_created", report.StubsCreated))
	return nil
}

// runMaps regenerates the fediverse maps from the stored markdown files.
func runMaps(cfg config.Config, store *storage.Store, logger *slog.Logger) error {
	if err := maps.Generate(store, logger, cfg.Crawl.Blacklisted); err != nil {
		return fmt.Errorf("generate maps: %w", err)
	}
	return nil
}

// runMatch scores all users and writes the latest matches file.
func runMatch(ctx context.Context, cfg config.Config, store *storage.Store, logger *slog.Logger) error {
	scorer := matching.NewScorer(cfg, store, logger)
	results, err := scorer.ScoreAll()
	if err != nil {
		return fmt.Errorf("score users: %w", err)
	}
	if werr := scorer.WriteLatest(results); werr != nil {
		return fmt.Errorf("write latest matches: %w", werr)
	}
	logger.InfoContext(ctx, "matching finished", slog.Int("candidates", len(results)))
	return nil
}

// runNotify sends the best unsent match via Telegram.
func runNotify(ctx context.Context, cfg config.Config, store *storage.Store, logger *slog.Logger) error {
	scorer := matching.NewScorer(cfg, store, logger)
	sender := notify.NewSender(cfg, store, logger)
	sent, err := sender.SendDaily(ctx, scorer)
	if err != nil {
		return fmt.Errorf("send daily match: %w", err)
	}
	logger.InfoContext(ctx, "notify finished", slog.Bool("sent", sent))
	return nil
}

// runSitegen generates the static website from the markdown data.
func runSitegen(ctx context.Context, cfg config.Config, store *storage.Store, logger *slog.Logger) error {
	scores, breakdowns, err := matchScores(cfg, store, logger)
	if err != nil {
		return err
	}
	generator := sitegen.NewGenerator(store, logger, cfg.Match.HighlightMinScore, cfg.Web.BaseURL)
	if gerr := generator.Generate(scores, breakdowns); gerr != nil {
		return fmt.Errorf("generate site: %w", gerr)
	}
	logger.InfoContext(ctx, "site generated", slog.String("dir", store.SiteDir()))
	return nil
}

// runPipeline runs the daily pipeline: crawl, maps, match, sitegen.
func runPipeline(ctx context.Context, cfg config.Config, store *storage.Store, logger *slog.Logger) error {
	steps := []pipelineStep{
		{name: "crawl", run: func() error { return runCrawl(ctx, cfg, store, logger) }},
		{name: "maps", run: func() error { return runMaps(cfg, store, logger) }},
		{name: "match", run: func() error { return runMatch(ctx, cfg, store, logger) }},
		{name: "sitegen", run: func() error { return runSitegen(ctx, cfg, store, logger) }},
	}
	for _, step := range steps {
		logger.InfoContext(ctx, "pipeline step started", slog.String("step", step.name))
		if err := step.run(); err != nil {
			return fmt.Errorf("pipeline step %s: %w", step.name, err)
		}
	}
	logger.InfoContext(ctx, "pipeline finished")
	return nil
}

// pipelineStep is a named step of the daily pipeline.
type pipelineStep struct {
	name string
	run  func() error
}

// matchScores scores all users and returns maps of account to score and to
// similarity breakdown. When me.md is absent (e.g. fresh install before the
// first profile run), it returns empty maps so sitegen can still render the
// site from whatever data exists.
func matchScores(
	cfg config.Config,
	store *storage.Store,
	logger *slog.Logger,
) (map[string]float64, map[string]model.Breakdown, error) {
	owner, _, err := store.LoadMe()
	if err != nil {
		return nil, nil, fmt.Errorf("load owner profile: %w", err)
	}
	if owner == nil {
		logger.Warn("me.md not found; generating site without match scores")
		return make(map[string]float64), make(map[string]model.Breakdown), nil
	}
	scorer := matching.NewScorer(cfg, store, logger)
	results, err := scorer.ScoreAll()
	if err != nil {
		return nil, nil, fmt.Errorf("score users: %w", err)
	}
	scores := make(map[string]float64, len(results))
	breakdowns := make(map[string]model.Breakdown, len(results))
	for _, result := range results {
		scores[result.User.Acct] = result.Score
		breakdowns[result.User.Acct] = result.Breakdown
	}
	return scores, breakdowns, nil
}

// newLogger builds the application logger from the LOG_LEVEL environment
// variable (debug, info, warn, error; default info).
func newLogger() *slog.Logger {
	level := new(slog.LevelVar)
	switch strings.ToLower(os.Getenv("LOG_LEVEL")) {
	case logLevelDebug:
		level.Set(slog.LevelDebug)
	case logLevelWarn:
		level.Set(slog.LevelWarn)
	case logLevelError:
		level.Set(slog.LevelError)
	default:
		level.Set(slog.LevelInfo)
	}
	options := &slog.HandlerOptions{Level: level, AddSource: false, ReplaceAttr: nil}
	return slog.New(slog.NewTextHandler(os.Stderr, options))
}

// loadEnvFile loads the dotenv file (ENV_FILE or .env). A missing file is
// not an error; real environment variables take precedence.
func loadEnvFile(logger *slog.Logger) {
	envFile := os.Getenv("ENV_FILE")
	if envFile == "" {
		envFile = config.DefaultEnvFile
	}
	if err := config.LoadDotEnv(envFile); err != nil {
		logger.Warn("failed to load env file", slog.String("path", envFile), slog.Any("err", err))
	}
}
