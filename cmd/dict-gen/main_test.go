package main

import (
	"path/filepath"
	"testing"
)

func TestDictPath(t *testing.T) {
	t.Parallel()
	if got, want := dictPath("en", "stopwords.txt"), filepath.Join(dictDir, "en", "stopwords.txt"); got != want {
		t.Errorf("dictPath = %q, want %q", got, want)
	}
	if got, want := dictPath("protect.txt"), filepath.Join(dictDir, "protect.txt"); got != want {
		t.Errorf("dictPath single element = %q, want %q", got, want)
	}
}
