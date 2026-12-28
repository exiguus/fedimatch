package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// groupsEqual compares two synonym group lists element-wise.
func groupsEqual(got, want [][]string) bool {
	return slices.EqualFunc(got, want, slices.Equal[[]string])
}

// buildZip assembles an in-memory zip archive with the given files.
func buildZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zipWriter := zip.NewWriter(&buf)
	for name, content := range files {
		entry, err := zipWriter.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, werr := entry.Write([]byte(content)); werr != nil {
			t.Fatalf("write zip entry %s: %v", name, werr)
		}
	}
	if cerr := zipWriter.Close(); cerr != nil {
		t.Fatalf("close zip writer: %v", cerr)
	}
	return buf.Bytes()
}

func TestFilterTerms(t *testing.T) {
	t.Parallel()
	longTerm := strings.Repeat("x", maxTermLen+1)
	maxTerm := strings.Repeat("y", maxTermLen)
	tests := []struct {
		name string
		raw  []string
		want []string
	}{
		{name: "empty", raw: nil, want: nil},
		{name: "lowercase and trim", raw: []string{" Dog ", "HOUND"}, want: []string{"dog", "hound"}},
		{name: "dedup case-insensitive", raw: []string{"Dog", "dog", "DOG"}, want: []string{"dog"}},
		{name: "too short dropped", raw: []string{"a", "ab"}, want: []string{"ab"}},
		{name: "too long dropped", raw: []string{longTerm, "ok"}, want: []string{"ok"}},
		{name: "exact max length kept", raw: []string{maxTerm}, want: []string{maxTerm}},
		{name: "multi-word dropped", raw: []string{"two words", "single"}, want: []string{"single"}},
		{name: "non-letters dropped", raw: []string{"hy-phen", "digits123", "größe"}, want: []string{"größe"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := filterTerms(test.raw)
			if !slices.Equal(got, test.want) {
				t.Errorf("filterTerms(%q) = %q, want %q", test.raw, got, test.want)
			}
		})
	}
}

func TestFilterTermsCapsGroupSize(t *testing.T) {
	t.Parallel()
	raw := []string{"aa", "bb", "cc", "dd", "ee", "ff", "gg", "hh", "ii", "jj", "kk", "ll"}
	got := filterTerms(raw)
	if len(got) != maxGroupSize {
		t.Fatalf("filterTerms cap = %d words, want %d", len(got), maxGroupSize)
	}
	if !slices.Equal(got, raw[:maxGroupSize]) {
		t.Errorf("filterTerms cap kept %q, want the first %d of %q", got, maxGroupSize, raw)
	}
}

func TestIsSingleWord(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		term string
		want bool
	}{
		{name: "plain word", term: "holz", want: true},
		{name: "umlauts allowed", term: "größe", want: true},
		{name: "eszett allowed", term: "straße", want: true},
		{name: "empty rejected", term: "", want: false},
		{name: "digits rejected", term: "a1", want: false},
		{name: "space rejected", term: "two words", want: false},
		{name: "hyphen rejected", term: "hy-phen", want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := isSingleWord(test.term); got != test.want {
				t.Errorf("isSingleWord(%q) = %v, want %v", test.term, got, test.want)
			}
		})
	}
}

func TestDedupGroups(t *testing.T) {
	t.Parallel()
	groups := [][]string{{"b", "a"}, {"a", "b"}, {"c"}}
	got := dedupGroups(groups)
	want := [][]string{{"a", "b"}, {"c"}}
	if !groupsEqual(got, want) {
		t.Errorf("dedupGroups = %q, want %q", got, want)
	}
	if !slices.Equal(groups[0], []string{"b", "a"}) {
		t.Errorf("dedupGroups mutated its input: %q", groups[0])
	}
	if empty := dedupGroups(nil); len(empty) != 0 {
		t.Errorf("dedupGroups(nil) = %q, want empty", empty)
	}
}

func TestParseOpenThesaurus(t *testing.T) {
	t.Parallel()
	// "Cat" and the deduplicated "Fisch" line fall below minGroupSize.
	csvData := []byte("Dog,Hound\n\nCat\nFisch, Fisch, fisch\nAuto,Car\n")
	got := parseOpenThesaurus(csvData)
	want := [][]string{{"dog", "hound"}, {"auto", "car"}}
	if !groupsEqual(got, want) {
		t.Errorf("parseOpenThesaurus = %q, want %q", got, want)
	}
}

func TestParseOEWN(t *testing.T) {
	t.Parallel()
	zipData := buildZip(t, map[string]string{
		"noun.test.json": `{"s1":{"members":["Dog","Hound"],"partOfSpeech":"noun"},` +
			`"s2":{"members":["solo"],"partOfSpeech":"noun"}}`,
		"adj.test.json":  `{"s3":{"members":["Happy","Glad","happy"],"partOfSpeech":"adj"}}`,
		"verb.test.json": `{"s4":{"members":["Run","Walk"],"partOfSpeech":"verb"}}`,
		"noun.test.txt":  "not json, must be skipped by suffix",
		"entries.json":   "not json, must be skipped by prefix",
	})
	// Synset maps iterate in random order, so normalize with dedupGroups
	// before comparing. Verb files, non-JSON suffixes and non-noun/adj
	// prefixes must be skipped; single-member synsets are dropped.
	got := dedupGroups(parseOEWN(zipData))
	want := [][]string{{"dog", "hound"}, {"glad", "happy"}}
	if !groupsEqual(got, want) {
		t.Errorf("parseOEWN = %q, want %q", got, want)
	}
}

func TestWriteGroups(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "synonyms.txt")
	groups := [][]string{{"auto", "car", "vehicle"}, {"dog", "hound"}}
	writeGroups(path, groups, "Header one.", "Header two.")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read generated file: %v", err)
	}
	want := "# Header one.\n" +
		"# Header two.\n" +
		"# Format: word: synonym1, synonym2, ... (one synset per line).\n" +
		"# All words in a group are interchangeable for matching (bidirectional).\n" +
		"# Lines starting with # are comments. Extensible via TEXT_DICT_DIR.\n" +
		"auto: car, vehicle\n" +
		"dog: hound\n"
	if string(data) != want {
		t.Errorf("writeGroups content =\n%s\nwant:\n%s", data, want)
	}

	info, serr := os.Stat(path)
	if serr != nil {
		t.Fatalf("stat generated file: %v", serr)
	}
	if info.Mode().Perm() != filePermissions {
		t.Errorf("file permissions = %o, want %o", info.Mode().Perm(), filePermissions)
	}
}
