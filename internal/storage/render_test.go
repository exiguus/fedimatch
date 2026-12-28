package storage_test

import (
	"testing"

	"github.com/exiguus/fedimatch/internal/storage"
)

func TestRenderDatesTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		rows [][2]string
		want string
	}{
		{
			name: "no rows",
			rows: nil,
			want: "",
		},
		{
			name: "all values empty",
			rows: [][2]string{{"First seen", ""}, {"Last crawled", ""}},
			want: "",
		},
		{
			name: "single row",
			rows: [][2]string{{"First seen", "2026-02-05"}},
			want: "\n## Dates\n\n| Field | Value |\n|---|---|\n| First seen | 2026-02-05 |\n",
		},
		{
			name: "empty values are skipped",
			rows: [][2]string{{"First seen", "2026-02-05"}, {"Last crawled", ""}, {"Matched", "2026-02-06"}},
			want: "\n## Dates\n\n| Field | Value |\n|---|---|\n" +
				"| First seen | 2026-02-05 |\n| Matched | 2026-02-06 |\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := storage.RenderDatesTable(test.rows); got != test.want {
				t.Errorf("RenderDatesTable(%v) = %q, want %q", test.rows, got, test.want)
			}
		})
	}
}
