package cli

import (
	"context"
	"log/slog"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/notify"
	"github.com/exiguus/fedimatch/internal/storage"
)

// This file exposes internals to the external test package only.

// CommandResult aliases commandResult for external tests.
type CommandResult = commandResult

// UnknownCommandError aliases unknownCommandError for external tests.
type UnknownCommandError = unknownCommandError

// FinishCommandForTest exposes finishCommand for external tests.
func FinishCommandForTest(
	ctx context.Context,
	cfg config.Config,
	store *storage.Store,
	logger *slog.Logger,
	result CommandResult,
	sender *notify.Sender,
	now func() time.Time,
) int {
	return finishCommand(ctx, cfg, store, logger, result, sender, now)
}

// RunCommandForTest exposes runCommand for external tests.
func RunCommandForTest(
	ctx context.Context,
	command string,
	cfg config.Config,
	store *storage.Store,
	logger *slog.Logger,
) error {
	return runCommand(ctx, command, cfg, store, logger)
}

// LogConfigWarningsForTest exposes logConfigWarnings for external tests.
func LogConfigWarningsForTest(ctx context.Context, command string, logger *slog.Logger) {
	logConfigWarnings(ctx, command, logger)
}

// MatchScoresForTest exposes matchScores for external tests.
func MatchScoresForTest(
	cfg config.Config,
	store *storage.Store,
	logger *slog.Logger,
) (map[string]float64, map[string]model.Breakdown, error) {
	return matchScores(cfg, store, logger)
}

// NewLoggerForTest exposes newLogger for external tests.
func NewLoggerForTest() *slog.Logger {
	return newLogger()
}

// LoadEnvFileForTest exposes loadEnvFile for external tests.
func LoadEnvFileForTest(logger *slog.Logger) {
	loadEnvFile(logger)
}

// RunProfileForTest exposes runProfile for external tests.
func RunProfileForTest(
	ctx context.Context,
	cfg config.Config,
	store *storage.Store,
	logger *slog.Logger,
) error {
	return runProfile(ctx, cfg, store, logger)
}
