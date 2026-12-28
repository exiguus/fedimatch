package sitegen_test

import (
	"fmt"
	"testing"

	"github.com/exiguus/fedimatch/internal/sitegen"
)

func TestPaginateRowsSinglePage(t *testing.T) {
	rows := make([]int, 10)
	pageRows, nav := sitegen.PaginateRowsForTest(rows, 1)

	if len(pageRows) != 10 {
		t.Errorf("rows = %d, want 10", len(pageRows))
	}
	if nav.TotalPages != 1 {
		t.Errorf("TotalPages = %d, want 1", nav.TotalPages)
	}
	if nav.PrevFile != "" {
		t.Errorf("PrevFile = %q, want empty on single page", nav.PrevFile)
	}
	if nav.NextFile != "" {
		t.Errorf("NextFile = %q, want empty on single page", nav.NextFile)
	}
}

func TestPaginateRowsMultiplePages(t *testing.T) {
	size := sitegen.ListPageSizeForTest
	rows := make([]int, size*2+50) // 2.1 pages worth

	// Page 1: first full page, has next but no prev.
	pageRows, nav := sitegen.PaginateRowsForTest(rows, 1)
	if len(pageRows) != size {
		t.Errorf("page 1 rows = %d, want %d", len(pageRows), size)
	}
	if nav.TotalPages != 3 {
		t.Errorf("TotalPages = %d, want 3", nav.TotalPages)
	}
	if nav.PrevFile != "" {
		t.Errorf("page 1 PrevFile = %q, want empty", nav.PrevFile)
	}
	if nav.NextFile != "page-2.html" {
		t.Errorf("page 1 NextFile = %q, want page-2.html", nav.NextFile)
	}
	if nav.PageStart != 1 || nav.PageEnd != size {
		t.Errorf("page 1 range = %d-%d, want 1-%d", nav.PageStart, nav.PageEnd, size)
	}

	// Page 2: full middle page, has both prev and next.
	pageRows, nav = sitegen.PaginateRowsForTest(rows, 2)
	if len(pageRows) != size {
		t.Errorf("page 2 rows = %d, want %d", len(pageRows), size)
	}
	if nav.PrevFile != "index.html" {
		t.Errorf("page 2 PrevFile = %q, want index.html", nav.PrevFile)
	}
	if nav.NextFile != "page-3.html" {
		t.Errorf("page 2 NextFile = %q, want page-3.html", nav.NextFile)
	}

	// Page 3: partial last page, has prev but no next.
	pageRows, nav = sitegen.PaginateRowsForTest(rows, 3)
	if len(pageRows) != 50 {
		t.Errorf("page 3 rows = %d, want 50", len(pageRows))
	}
	if nav.PrevFile != "page-2.html" {
		t.Errorf("page 3 PrevFile = %q, want page-2.html", nav.PrevFile)
	}
	if nav.NextFile != "" {
		t.Errorf("page 3 NextFile = %q, want empty", nav.NextFile)
	}
	if nav.PageStart != size*2+1 || nav.PageEnd != size*2+50 {
		t.Errorf("page 3 range = %d-%d, want %d-%d",
			nav.PageStart, nav.PageEnd, size*2+1, size*2+50)
	}
}

func TestPaginateRowsEmpty(t *testing.T) {
	pageRows, nav := sitegen.PaginateRowsForTest([]int{}, 1)
	if len(pageRows) != 0 {
		t.Errorf("rows = %d, want 0", len(pageRows))
	}
	if nav.TotalPages != 1 {
		t.Errorf("TotalPages = %d, want 1 for empty list", nav.TotalPages)
	}
	if nav.TotalItems != 0 {
		t.Errorf("TotalItems = %d, want 0", nav.TotalItems)
	}
}

func TestPaginateRowsOutOfRange(t *testing.T) {
	rows := make([]int, 10)

	// Page 0 clamps to page 1.
	pageRows, nav := sitegen.PaginateRowsForTest(rows, 0)
	if nav.Page != 1 {
		t.Errorf("page 0 clamps to %d, want 1", nav.Page)
	}
	if len(pageRows) != 10 {
		t.Errorf("rows = %d, want 10", len(pageRows))
	}

	// Page 999 clamps to last page.
	_, nav = sitegen.PaginateRowsForTest(rows, 999)
	if nav.Page != 1 {
		t.Errorf("page 999 clamps to %d, want 1 (only page)", nav.Page)
	}
}

func TestPaginateRowsExactBoundary(t *testing.T) {
	size := sitegen.ListPageSizeForTest
	rows := make([]int, size*2) // Exactly 2 full pages.

	_, nav := sitegen.PaginateRowsForTest(rows, 1)
	if nav.TotalPages != 2 {
		t.Errorf("TotalPages = %d, want 2", nav.TotalPages)
	}

	pageRows, nav := sitegen.PaginateRowsForTest(rows, 2)
	if len(pageRows) != size {
		t.Errorf("page 2 rows = %d, want %d", len(pageRows), size)
	}
	if nav.NextFile != "" {
		t.Errorf("last page NextFile = %q, want empty", nav.NextFile)
	}
	if nav.PrevFile != "index.html" {
		t.Errorf("page 2 PrevFile = %q, want index.html", nav.PrevFile)
	}
}

func TestPageFileName(t *testing.T) {
	tests := []struct {
		dir  string
		page int
		want string
	}{
		{"users", 1, "users/index.html"},
		{"users", 2, "users/page-2.html"},
		{"users", 3, "users/page-3.html"},
		{"instances", 1, "instances/index.html"},
		{"instances", 5, "instances/page-5.html"},
		{"users", 0, "users/index.html"},
		{"users", -1, "users/index.html"},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprintf("%s_page%d", tc.dir, tc.page), func(t *testing.T) {
			got := sitegen.PageFileNameForTest(tc.dir, tc.page)
			if got != tc.want {
				t.Errorf("pageFileName(%q, %d) = %q, want %q", tc.dir, tc.page, got, tc.want)
			}
		})
	}
}
