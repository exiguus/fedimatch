package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/exiguus/fedimatch/internal/config"
)

// writeEnvFile creates a dotenv file with the given content in a temp dir.
func writeEnvFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write env file: %v", err)
	}
	return path
}

func TestLoadDotEnvValues(t *testing.T) {
	path := writeEnvFile(t, "FEDIMATCH_TEST_A=hello\n"+
		"FEDIMATCH_TEST_B=\"quoted value\"\n"+
		"FEDIMATCH_TEST_C='single'\n"+
		"export FEDIMATCH_TEST_D=exported\n"+
		"# comment\n\n"+
		"FEDIMATCH_TEST_E = spaced \n")

	keys := []string{"FEDIMATCH_TEST_A", "FEDIMATCH_TEST_B", "FEDIMATCH_TEST_C", "FEDIMATCH_TEST_D", "FEDIMATCH_TEST_E"}
	for _, key := range keys {
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unsetenv: %v", err)
		}
	}

	if err := config.LoadDotEnv(path); err != nil {
		t.Fatalf("LoadDotEnv failed: %v", err)
	}

	cases := map[string]string{
		"FEDIMATCH_TEST_A": "hello",
		"FEDIMATCH_TEST_B": "quoted value",
		"FEDIMATCH_TEST_C": "single",
		"FEDIMATCH_TEST_D": "exported",
		"FEDIMATCH_TEST_E": "spaced",
	}
	for key, want := range cases {
		if got := os.Getenv(key); got != want {
			t.Errorf("key %s: expected %q, got %q", key, want, got)
		}
	}
}

func TestLoadDotEnvDoesNotOverride(t *testing.T) {
	path := writeEnvFile(t, "FEDIMATCH_TEST_KEEP=file-value\n")
	t.Setenv("FEDIMATCH_TEST_KEEP", "real-env")

	if err := config.LoadDotEnv(path); err != nil {
		t.Fatalf("LoadDotEnv failed: %v", err)
	}
	if got := os.Getenv("FEDIMATCH_TEST_KEEP"); got != "real-env" {
		t.Fatalf("expected real env to win, got %q", got)
	}
}

func TestLoadDotEnvMissingFile(t *testing.T) {
	t.Parallel()
	if err := config.LoadDotEnv(filepath.Join(t.TempDir(), "does-not-exist.env")); err != nil {
		t.Fatalf("missing file must not be an error, got: %v", err)
	}
}
