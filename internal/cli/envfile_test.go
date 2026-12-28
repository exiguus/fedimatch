package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/cli"
)

const (
	// dotenvKeyLoaded and dotenvKeyKept are unique keys no real environment
	// sets, so loadEnvFile can be observed without touching real config.
	dotenvKeyLoaded = "FEDIMATCH_CLI_TEST_DOTENV_LOADED"
	dotenvKeyKept   = "FEDIMATCH_CLI_TEST_DOTENV_KEPT"
	dotenvFilePerm  = 0o600
)

// writeEnvFile writes content into a fresh temporary env file and returns
// its path.
func writeEnvFile(t *testing.T, content string) string {
	t.Helper()
	envPath := filepath.Join(t.TempDir(), "test.env")
	if err := os.WriteFile(envPath, []byte(content), dotenvFilePerm); err != nil {
		t.Fatalf("write env file failed: %v", err)
	}
	return envPath
}

// TestLoadEnvFileLoadsValues checks that loadEnvFile applies the values of
// the file named by ENV_FILE to the process environment and logs no warning.
//
// No t.Parallel: t.Setenv panics in parallel tests.
func TestLoadEnvFileLoadsValues(t *testing.T) {
	t.Setenv("ENV_FILE", writeEnvFile(t, "# comment\n\n"+dotenvKeyLoaded+"=fromfile\n"))
	t.Cleanup(func() { _ = os.Unsetenv(dotenvKeyLoaded) })
	logger, buf := bufferLogger()

	cli.LoadEnvFileForTest(logger)

	if got := os.Getenv(dotenvKeyLoaded); got != "fromfile" {
		t.Errorf("expected %s=fromfile, got %q", dotenvKeyLoaded, got)
	}
	if buf.Len() != 0 {
		t.Errorf("expected no warning, got log %q", buf.String())
	}
}

// TestLoadEnvFileEnvTakesPrecedence checks that a real environment variable
// wins over the value in the env file.
//
// No t.Parallel: t.Setenv panics in parallel tests.
func TestLoadEnvFileEnvTakesPrecedence(t *testing.T) {
	t.Setenv(dotenvKeyKept, "fromenv")
	t.Setenv("ENV_FILE", writeEnvFile(t, dotenvKeyKept+"=fromfile\n"))
	logger, buf := bufferLogger()

	cli.LoadEnvFileForTest(logger)

	if got := os.Getenv(dotenvKeyKept); got != "fromenv" {
		t.Errorf("expected the real environment to win, got %q", got)
	}
	if buf.Len() != 0 {
		t.Errorf("expected no warning, got log %q", buf.String())
	}
}

// TestLoadEnvFileMissingFile checks that a missing env file is not an error
// and logs no warning.
//
// No t.Parallel: t.Setenv panics in parallel tests.
func TestLoadEnvFileMissingFile(t *testing.T) {
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "absent.env"))
	logger, buf := bufferLogger()

	cli.LoadEnvFileForTest(logger)

	if buf.Len() != 0 {
		t.Errorf("expected no warning for a missing env file, got log %q", buf.String())
	}
}

// TestLoadEnvFileDefaultPath checks the default ".env" path used when
// ENV_FILE is unset. The working directory is moved into an empty temporary
// directory first, so the real ./.env is never read.
//
// No t.Parallel: t.Setenv and t.Chdir panic in parallel tests.
func TestLoadEnvFileDefaultPath(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("ENV_FILE", "")
	logger, buf := bufferLogger()

	cli.LoadEnvFileForTest(logger)

	if buf.Len() != 0 {
		t.Errorf("expected no warning for a missing default .env, got log %q", buf.String())
	}
}

// TestLoadEnvFileInvalidContent checks that an unparseable env file is
// reported as a warning instead of failing silently.
//
// No t.Parallel: t.Setenv panics in parallel tests.
func TestLoadEnvFileInvalidContent(t *testing.T) {
	// A line with an empty key makes the dotenv parser fail.
	t.Setenv("ENV_FILE", writeEnvFile(t, "=value\n"))
	logger, buf := bufferLogger()

	cli.LoadEnvFileForTest(logger)

	if !strings.Contains(buf.String(), "failed to load env file") {
		t.Errorf("expected a warning for the broken env file, got log %q", buf.String())
	}
}
