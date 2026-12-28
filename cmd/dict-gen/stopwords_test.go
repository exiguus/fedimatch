package main

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadWordSetFromBytes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		data string
		want map[string]struct{}
	}{
		{name: "empty", data: "", want: map[string]struct{}{}},
		{name: "comments and blanks skipped", data: "# comment\n\n   \n", want: map[string]struct{}{}},
		{
			name: "lowercase trim dedup",
			data: "Alpha\n BETA \nalpha\n",
			want: map[string]struct{}{"alpha": {}, "beta": {}},
		},
		{name: "crlf handled", data: "delta\r\nepsilon\r\n", want: map[string]struct{}{"delta": {}, "epsilon": {}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := loadWordSetFromBytes([]byte(test.data))
			if !maps.Equal(got, test.want) {
				t.Errorf("loadWordSetFromBytes(%q) = %v, want %v", test.data, got, test.want)
			}
		})
	}
}

func TestLoadWordSetFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "words.txt")
	if err := os.WriteFile(path, []byte("One\nTwo\n"), filePermissions); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	want := map[string]struct{}{"one": {}, "two": {}}
	if got := loadWordSet(path); !maps.Equal(got, want) {
		t.Errorf("loadWordSet = %v, want %v", got, want)
	}
	if got := loadWordSet(filepath.Join(dir, "absent.txt")); len(got) != 0 {
		t.Errorf("loadWordSet missing file = %v, want empty set", got)
	}
}
