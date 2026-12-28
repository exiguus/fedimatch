package storage_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/exiguus/fedimatch/internal/storage"
)

func TestRobotsCachePath(t *testing.T) {
	t.Parallel()
	store := storage.New(t.TempDir())
	tests := []struct {
		name     string
		host     string
		wantName string
	}{
		{name: "plain host", host: "example.social", wantName: "example.social.md"},
		{name: "host with port", host: "example.social:8443", wantName: "example.social_8443.md"},
		{name: "path traversal is sanitized", host: "../evil", wantName: ".._evil.md"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := store.RobotsCachePath(test.host)
			want := filepath.Join(store.Root(), "cache", "robots", test.wantName)
			if got != want {
				t.Errorf("RobotsCachePath(%q) = %q, want %q", test.host, got, want)
			}
		})
	}
}

func TestStorePaths(t *testing.T) {
	t.Parallel()
	store := storage.New(t.TempDir())
	root := store.Root()
	tests := []struct {
		name string
		got  string
		want string
	}{
		{
			name: "site dir",
			got:  store.SiteDir(),
			want: filepath.Join(root, "site"),
		},
		{
			name: "map instances path",
			got:  store.MapInstancesPath(),
			want: filepath.Join(root, "map-instances.md"),
		},
		{
			name: "map users path",
			got:  store.MapUsersPath(),
			want: filepath.Join(root, "map-users.md"),
		},
		{
			name: "map sub path for instance",
			got:  store.MapSubPath("mas.example"),
			want: filepath.Join(root, "maps", "mas.example.md"),
		},
		{
			name: "map sub path for user",
			got:  store.MapSubPath("alice@example.social"),
			want: filepath.Join(root, "maps", "alice@example.social.md"),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if test.got != test.want {
				t.Errorf("path = %q, want %q", test.got, test.want)
			}
		})
	}
}

func TestMapSubName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		entity string
		want   string
	}{
		{
			name:   "instance domain",
			entity: "mas.example",
			want:   filepath.Join("maps", "mas.example.md"),
		},
		{
			name:   "user acct",
			entity: "alice@example.social",
			want:   filepath.Join("maps", "alice@example.social.md"),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := storage.MapSubName(test.entity); got != test.want {
				t.Errorf("MapSubName(%q) = %q, want %q", test.entity, got, test.want)
			}
		})
	}
}

func TestListMapSubNames(t *testing.T) {
	t.Parallel()
	store := storage.New(t.TempDir())

	// Without a maps directory the list is empty.
	emptyNames, err := store.ListMapSubNames()
	if err != nil {
		t.Fatalf("ListMapSubNames without maps dir failed: %v", err)
	}
	if len(emptyNames) != 0 {
		t.Errorf("expected no sub-map names, got %v", emptyNames)
	}

	writeRawFile(t, filepath.Join(store.Root(), "maps", "z.example.md"), "---\n---\n")
	writeRawFile(t, filepath.Join(store.Root(), "maps", "alice@example.social.md"), "---\n---\n")
	writeRawFile(t, filepath.Join(store.Root(), "maps", "mas.example.md"), "---\n---\n")
	// Files without the .md suffix are ignored.
	writeRawFile(t, filepath.Join(store.Root(), "maps", "notes.txt"), "ignored\n")

	names, lerr := store.ListMapSubNames()
	if lerr != nil {
		t.Fatalf("ListMapSubNames failed: %v", lerr)
	}
	want := []string{"alice@example.social", "mas.example", "z.example"}
	if !slices.Equal(names, want) {
		t.Errorf("ListMapSubNames() = %v, want %v", names, want)
	}
}

// saveTestAvatar stores a small avatar file below the store's avatars directory.
func saveTestAvatar(t *testing.T, store *storage.Store) {
	t.Helper()
	if err := store.SaveAvatar("alice.png", []byte("png-bytes")); err != nil {
		t.Fatalf("SaveAvatar failed: %v", err)
	}
}

// makeTestAvatarDir creates a directory where an avatar file would live.
func makeTestAvatarDir(t *testing.T, store *storage.Store) {
	t.Helper()
	avatarDir := filepath.Join(store.AvatarsDir(), "alice.png")
	if mkdirErr := os.MkdirAll(avatarDir, testDirPerm); mkdirErr != nil {
		t.Fatalf("mkdir avatar dir failed: %v", mkdirErr)
	}
}

func TestHasAvatar(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		avatarName string
		prepare    func(t *testing.T, store *storage.Store)
		want       bool
	}{
		{name: "missing file", avatarName: "alice.png", prepare: nil, want: false},
		{name: "empty name", avatarName: "", prepare: nil, want: false},
		{name: "parent traversal", avatarName: "../alice.png", prepare: nil, want: false},
		{name: "nested path", avatarName: "sub/alice.png", prepare: nil, want: false},
		{name: "saved avatar is found", avatarName: "alice.png", prepare: saveTestAvatar, want: true},
		{name: "other name stays missing", avatarName: "bob.png", prepare: saveTestAvatar, want: false},
		{name: "directory is not an avatar", avatarName: "alice.png", prepare: makeTestAvatarDir, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			store := storage.New(t.TempDir())
			if test.prepare != nil {
				test.prepare(t, store)
			}
			if got := store.HasAvatar(test.avatarName); got != test.want {
				t.Errorf("HasAvatar(%q) = %v, want %v", test.avatarName, got, test.want)
			}
		})
	}
}
