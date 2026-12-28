package version_test

import (
	"os"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/version"
)

// goModPath locates the module file relative to this package's directory.
const goModPath = "../../go.mod"

func TestIdentityConstants(t *testing.T) {
	t.Parallel()
	if version.Module == "" || version.Name == "" || version.Version == "" {
		t.Fatal("identity constants must not be empty")
	}

	// Name is the last path element of Module.
	parts := strings.Split(version.Module, "/")
	if got := parts[len(parts)-1]; got != version.Name {
		t.Errorf("Name = %q, want last element of Module %q", version.Name, got)
	}

	wantGenerator := version.Name + "/" + version.Version
	if version.Generator != wantGenerator {
		t.Errorf("Generator = %q, want %q", version.Generator, wantGenerator)
	}
	if !strings.Contains(version.UserAgent, version.Generator) {
		t.Errorf("UserAgent %q does not contain Generator %q", version.UserAgent, version.Generator)
	}
	if !strings.Contains(version.UserAgent, "https://"+version.Module) {
		t.Errorf("UserAgent %q does not contain the project URL", version.UserAgent)
	}
}

// TestModuleMatchesGoMod guards the documented invariant that Module stays
// in sync with the go.mod module path.
func TestModuleMatchesGoMod(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}

	const modulePrefix = "module "
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, modulePrefix) {
			continue
		}
		got := strings.TrimSpace(strings.TrimPrefix(line, modulePrefix))
		if got != version.Module {
			t.Errorf("go.mod module = %q, version.Module = %q; keep them in sync", got, version.Module)
		}
		return
	}
	t.Fatal("no module line found in go.mod")
}
