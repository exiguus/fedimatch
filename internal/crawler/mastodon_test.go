package crawler_test

import (
	"testing"

	"github.com/exiguus/fedimatch/internal/crawler"
)

// testAccount builds a complete Account literal (exhaustruct) with only the
// acct set.
func testAccount(acct string) crawler.Account {
	return crawler.Account{
		ID:             "",
		Username:       "",
		Acct:           acct,
		URL:            "",
		Avatar:         "",
		DisplayName:    "",
		Note:           "",
		FollowersCount: 0,
		FollowingCount: 0,
		StatusesCount:  0,
		Bot:            false,
		CreatedAt:      "",
		Fields:         nil,
	}
}

// testStatus builds an empty complete Status literal (exhaustruct).
func testStatus() crawler.Status {
	return crawler.Status{
		ID:        "",
		CreatedAt: "",
		Content:   "",
		Language:  "",
		Account:   testAccount(""),
		Reblog:    nil,
		Mentions:  nil,
		Tags:      nil,
	}
}

func TestStatusAccountsEmpty(t *testing.T) {
	t.Parallel()
	boosted, mentioned := crawler.StatusAccounts(nil, "home.example", "me@home.example")
	if len(boosted) != 0 || len(mentioned) != 0 {
		t.Errorf("expected empty lists, got %v %v", boosted, mentioned)
	}
}

func TestStatusAccountsBoostsAndMentions(t *testing.T) {
	t.Parallel()
	boost := testStatus()
	reblog := testStatus()
	reblog.Account = testAccount("bob@remote.example")
	boost.Reblog = &reblog

	chat := testStatus()
	chat.Mentions = []crawler.Mention{
		{ID: "", Username: "", Acct: "carol@mention.example", URL: ""},
	}

	boosted, mentioned := crawler.StatusAccounts(
		[]crawler.Status{boost, chat}, "home.example", "me@home.example")
	if len(boosted) != 1 || boosted[0] != "bob@remote.example" {
		t.Errorf("unexpected boosted: %v", boosted)
	}
	if len(mentioned) != 1 || mentioned[0] != "carol@mention.example" {
		t.Errorf("unexpected mentioned: %v", mentioned)
	}
}

func TestStatusAccountsResolvesBareAccts(t *testing.T) {
	t.Parallel()
	boost := testStatus()
	reblog := testStatus()
	reblog.Account = testAccount("bob")
	boost.Reblog = &reblog

	boosted, _ := crawler.StatusAccounts([]crawler.Status{boost}, "home.example", "me@home.example")
	if len(boosted) != 1 || boosted[0] != "bob@home.example" {
		t.Errorf("expected bare acct resolved against home domain, got %v", boosted)
	}
}

func TestStatusAccountsSkipsSelf(t *testing.T) {
	t.Parallel()
	boost := testStatus()
	reblog := testStatus()
	reblog.Account = testAccount("me")
	boost.Reblog = &reblog
	boost.Mentions = []crawler.Mention{
		{ID: "", Username: "", Acct: "me@home.example", URL: ""},
	}

	boosted, mentioned := crawler.StatusAccounts(
		[]crawler.Status{boost}, "home.example", "me@home.example")
	if len(boosted) != 0 || len(mentioned) != 0 {
		t.Errorf("expected self interactions skipped, got %v %v", boosted, mentioned)
	}
}

func TestStatusAccountsDeduplicatesWithBoostPrecedence(t *testing.T) {
	t.Parallel()
	first := testStatus()
	firstReblog := testStatus()
	firstReblog.Account = testAccount("bob@remote.example")
	first.Reblog = &firstReblog

	second := testStatus()
	secondReblog := testStatus()
	secondReblog.Account = testAccount("bob@remote.example")
	second.Reblog = &secondReblog
	second.Mentions = []crawler.Mention{
		{ID: "", Username: "", Acct: "bob@remote.example", URL: ""},
	}

	boosted, mentioned := crawler.StatusAccounts(
		[]crawler.Status{first, second}, "home.example", "me@home.example")
	if len(boosted) != 1 || boosted[0] != "bob@remote.example" {
		t.Errorf("expected deduplicated boosted list, got %v", boosted)
	}
	if len(mentioned) != 0 {
		t.Errorf("expected boost precedence over mention, got mentioned %v", mentioned)
	}
}
