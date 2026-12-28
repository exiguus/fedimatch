package crawler_test

import (
	"testing"

	"github.com/exiguus/fedimatch/internal/crawler"
)

func TestRobotsDeniedErrorMessage(t *testing.T) {
	t.Parallel()
	denied := &crawler.RobotsDeniedError{URL: "https://instance.example/api/v1/instance"}
	want := "robots.txt disallows https://instance.example/api/v1/instance"
	if got := denied.Error(); got != want {
		t.Errorf("RobotsDeniedError.Error() = %q, want %q", got, want)
	}
}

func TestBudgetExhaustedErrorMessage(t *testing.T) {
	t.Parallel()
	exhausted := &crawler.BudgetExhaustedError{}
	want := "crawl request budget exhausted"
	if got := exhausted.Error(); got != want {
		t.Errorf("BudgetExhaustedError.Error() = %q, want %q", got, want)
	}
}
