package storage_test

import (
	"errors"
	"testing"

	"github.com/exiguus/fedimatch/internal/storage"
)

// FuzzSplitMarkdown feeds arbitrary bytes to the frontmatter splitter.
// Invariants: no panic, and every failure is a *FormatError (callers rely on
// errors.As to distinguish parse failures from I/O errors).
func FuzzSplitMarkdown(f *testing.F) {
	f.Add([]byte("---\ntype: user\nacct: a@b.c\n---\n\n# Body\n"))
	f.Add([]byte("no frontmatter at all"))
	f.Add([]byte("---\n---\n"))
	f.Add([]byte("---\r\ntype: me\r\n---\r\nbody\r\n"))
	f.Add([]byte(""))
	f.Add([]byte("---\nonly opening delimiter\n"))
	f.Add([]byte("---\nkey: [unclosed\n---\nbody"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _, err := storage.SplitMarkdown(data)
		if err == nil {
			return
		}
		var formatErr *storage.FormatError
		if !errors.As(err, &formatErr) {
			t.Errorf("unexpected error type %T for input %q", err, data)
		}
	})
}
