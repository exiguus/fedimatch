package storage_test

import (
	"errors"
	"testing"

	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
)

func TestFormatErrorMessage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		path string
		want string
	}{
		{
			name: "named path",
			path: "users/alice.md",
			want: "invalid markdown frontmatter in users/alice.md",
		},
		{
			name: "empty path",
			path: "",
			want: "invalid markdown frontmatter in ",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			formatErr := &storage.FormatError{Path: test.path}
			if got := formatErr.Error(); got != test.want {
				t.Errorf("Error() = %q, want %q", got, test.want)
			}
		})
	}

	// SplitMarkdown reports in-memory documents with the <memory> path.
	_, _, perr := storage.SplitMarkdown([]byte("no frontmatter at all"))
	var splitErr *storage.FormatError
	if !errors.As(perr, &splitErr) {
		t.Fatalf("expected *FormatError, got %v", perr)
	}
	const wantSplit = "invalid markdown frontmatter in <memory>"
	if got := splitErr.Error(); got != wantSplit {
		t.Errorf("Error() = %q, want %q", got, wantSplit)
	}
}

func TestCorruptErrorMessage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		path string
		err  error
		want string
	}{
		{
			name: "wrapped parse error",
			path: "users/alice.md",
			err:  errors.New("yaml: line 1: unclosed bracket"),
			want: "corrupt markdown file users/alice.md: yaml: line 1: unclosed bracket",
		},
		{
			name: "wrapped format error",
			path: "me.md",
			err:  &storage.FormatError{Path: "<memory>"},
			want: "corrupt markdown file me.md: invalid markdown frontmatter in <memory>",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			corruptErr := &storage.CorruptError{Path: test.path, Err: test.err}
			if got := corruptErr.Error(); got != test.want {
				t.Errorf("Error() = %q, want %q", got, test.want)
			}
		})
	}

	// A file that fails to parse on disk is quarantined and reported with
	// its real path.
	store := storage.NewWithClock(t.TempDir(), fixedClock())
	badPath := store.UserPath("alice@example.social")
	writeRawFile(t, badPath, "no frontmatter at all\n")
	var target model.User
	_, rerr := store.ReadMarkdown(badPath, &target)
	var readErr *storage.CorruptError
	if !errors.As(rerr, &readErr) {
		t.Fatalf("expected *CorruptError, got %v", rerr)
	}
	want := "corrupt markdown file " + badPath + ": invalid markdown frontmatter in " + badPath
	if got := readErr.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	var ferr *storage.FormatError
	if !errors.As(rerr, &ferr) || ferr.Path != badPath {
		t.Errorf("wrapped FormatError = %v, want path %q", ferr, badPath)
	}
}
