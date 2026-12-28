package cli_test

import (
	"context"
	"log/slog"
	"testing"

	"github.com/exiguus/fedimatch/internal/cli"
)

// TestNewLoggerLevels checks that newLogger maps the LOG_LEVEL environment
// variable (case-insensitively) onto the handler level, defaulting to info
// for unset or unknown values.
//
// The test and its subtests intentionally do not call t.Parallel: t.Setenv
// panics in parallel tests because environment variables are process-wide.
func TestNewLoggerLevels(t *testing.T) {
	tests := []struct {
		name     string
		envValue string
		want     slog.Level
	}{
		{name: "debug", envValue: "debug", want: slog.LevelDebug},
		{name: "debug uppercase", envValue: "DEBUG", want: slog.LevelDebug},
		{name: "info", envValue: "info", want: slog.LevelInfo},
		{name: "unset defaults to info", envValue: "", want: slog.LevelInfo},
		{name: "unknown defaults to info", envValue: "verbose", want: slog.LevelInfo},
		{name: "warn", envValue: "warn", want: slog.LevelWarn},
		{name: "warn mixed case", envValue: "WaRn", want: slog.LevelWarn},
		{name: "error", envValue: "error", want: slog.LevelError},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// No t.Parallel here: t.Setenv requires a sequential test.
			t.Setenv("LOG_LEVEL", test.envValue)
			logger := cli.NewLoggerForTest()
			ctx := context.Background()
			if !logger.Enabled(ctx, test.want) {
				t.Errorf("LOG_LEVEL=%q: expected level %v to be enabled", test.envValue, test.want)
			}
			if logger.Enabled(ctx, test.want-1) {
				t.Errorf("LOG_LEVEL=%q: expected level %v to be disabled", test.envValue, test.want-1)
			}
		})
	}
}
