package cli_test

import (
	"bytes"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/cli"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
)

const (
	// testComponentCount is the number of similarity components (words and
	// hashtags times profile and content) in a match breakdown.
	testComponentCount = 4
	testAcctBob        = "bob@mas.example"
	testAcctAlice      = "alice@mas.example"
	testWeightGo       = 0.9
	testWeightPhoto    = 0.8
	testWeightContent  = 0.5
	testDirPerm        = 0o755
)

// bufferLogger returns a logger writing text records into a buffer so tests
// can assert on warning output.
func bufferLogger() (*slog.Logger, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	return slog.New(slog.NewTextHandler(buf, nil)), buf
}

// testOwnerProfile returns a complete owner profile (exhaustruct) with
// interest vectors, so matching can score candidates against it.
func testOwnerProfile() model.Me {
	return model.Me{
		Type:            model.TypeMe,
		Handle:          "@me@home.example",
		Username:        "me",
		Instance:        "home.example",
		URL:             "https://home.example/@me",
		DisplayName:     "Me",
		Bio:             "I like go and photography",
		Updated:         "2026-02-05T12:00:00Z",
		FollowingCount:  1,
		FollowersCount:  1,
		Keywords:        []model.Keyword{{Term: "go", Weight: 1.0}, {Term: "photography", Weight: testWeightPhoto}},
		ContentKeywords: []model.Keyword{{Term: "go", Weight: testWeightContent}},
		Following:       nil,
		Followers:       nil,
		Boosted:         nil,
		Mentioned:       nil,
		Hashtags:        []string{"go"},
		ProfileTags:     []string{"photography"},
	}
}

// testUserProfile returns a complete, match-eligible user profile
// (exhaustruct) with interest data overlapping the owner profile.
func testUserProfile(acct string) model.User {
	return model.User{
		Type:            model.TypeUser,
		Acct:            acct,
		Username:        model.UsernameOf(acct),
		Instance:        model.DomainOf(acct, ""),
		URL:             model.ProfileURL(acct),
		Avatar:          "",
		AvatarFetchedAt: "",
		DisplayName:     "Bob",
		Bio:             "go and photography",
		Fields:          nil,
		Hashtags:        []string{"go"},
		Keywords: []model.Keyword{
			{Term: "go", Weight: testWeightGo},
			{Term: "photography", Weight: testWeightPhoto},
		},
		ContentKeywords: []model.Keyword{{Term: "go", Weight: testWeightContent}},
		ProfileTags:     []string{"photography"},
		FollowersCount:  100,
		FollowingCount:  50,
		StatusesCount:   300,
		Bot:             false,
		CreatedAt:       "2020-01-01T00:00:00Z",
		LastStatusAt:    "2026-02-01T00:00:00Z",
		LastCrawled:     "2026-02-05T12:00:00Z",
		FirstSeen:       "2026-02-05T12:00:00Z",
		FirstMatched:    "",
		Stub:            false,
		Source:          model.SourceDirectory,
		Following:       nil,
		Followers:       nil,
		Languages:       []string{"en"},
	}
}

// saveMe writes the owner profile into the store.
func saveMe(t *testing.T, store *storage.Store, owner *model.Me) {
	t.Helper()
	if err := store.SaveMe(owner, "# Me\n"); err != nil {
		t.Fatalf("SaveMe failed: %v", err)
	}
}

// saveUser writes one user profile into the store.
func saveUser(t *testing.T, store *storage.Store, user *model.User) {
	t.Helper()
	if err := store.SaveUser(user, "# User\n"); err != nil {
		t.Fatalf("SaveUser failed: %v", err)
	}
}

// TestMatchScoresMeFileAbsent checks the fresh-install branch: without
// me.md, matchScores returns empty (non-nil) maps, no error, and logs a
// warning so sitegen can still render the site.
func TestMatchScoresMeFileAbsent(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := storage.New(t.TempDir())
	logger, buf := bufferLogger()

	scores, breakdowns, err := cli.MatchScoresForTest(cfg, store, logger)
	if err != nil {
		t.Fatalf("expected no error without me.md, got %v", err)
	}
	if scores == nil || breakdowns == nil {
		t.Errorf("expected non-nil empty maps, got scores=%v breakdowns=%v", scores, breakdowns)
	}
	if len(scores) != 0 || len(breakdowns) != 0 {
		t.Errorf("expected empty maps, got %d scores and %d breakdowns", len(scores), len(breakdowns))
	}
	if !strings.Contains(buf.String(), "me.md not found") {
		t.Errorf("expected a me.md warning, got log %q", buf.String())
	}
}

// TestMatchScoresWithOwnerAndUsers checks the regular branch: with me.md
// and crawled users, matchScores returns the score and the similarity
// breakdown keyed by each user acct and logs no warning.
func TestMatchScoresWithOwnerAndUsers(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := storage.New(t.TempDir())
	owner := testOwnerProfile()
	saveMe(t, store, &owner)
	user := testUserProfile(testAcctBob)
	saveUser(t, store, &user)
	other := testUserProfile(testAcctAlice)
	saveUser(t, store, &other)
	logger, buf := bufferLogger()

	scores, breakdowns, err := cli.MatchScoresForTest(cfg, store, logger)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	for _, acct := range []string{testAcctBob, testAcctAlice} {
		score, scoreFound := scores[acct]
		if !scoreFound {
			t.Errorf("expected a score for %s, got %v", acct, scores)
			continue
		}
		if score <= 0 {
			t.Errorf("expected a positive score for %s, got %f", acct, score)
		}
		breakdown, breakdownFound := breakdowns[acct]
		if !breakdownFound {
			t.Errorf("expected a breakdown for %s, got %v", acct, breakdowns)
			continue
		}
		if len(breakdown.Components) != testComponentCount {
			t.Errorf("expected %d breakdown components for %s, got %d",
				testComponentCount, acct, len(breakdown.Components))
		}
	}
	if strings.Contains(buf.String(), "me.md not found") {
		t.Errorf("unexpected me.md warning with me.md present, got log %q", buf.String())
	}
}

// TestMatchScoresMeFileUnreadable checks the load-error branch: when me.md
// exists but cannot be read (a directory sits at its path), LoadMe returns a
// real error — unlike the tolerated absent case — and matchScores wraps it.
func TestMatchScoresMeFileUnreadable(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := storage.New(t.TempDir())
	if err := os.Mkdir(store.MePath(), testDirPerm); err != nil {
		t.Fatalf("mkdir at the me.md path failed: %v", err)
	}
	logger, _ := bufferLogger()

	scores, breakdowns, err := cli.MatchScoresForTest(cfg, store, logger)
	if err == nil {
		t.Fatal("expected a load error for an unreadable me.md")
	}
	if !strings.Contains(err.Error(), "load owner profile") {
		t.Errorf("expected the load-owner wrap, got %v", err)
	}
	if scores != nil || breakdowns != nil {
		t.Errorf("expected nil maps on error, got scores=%v breakdowns=%v", scores, breakdowns)
	}
}

// TestMatchScoresOwnerWithoutVectors checks the error branch: an owner
// profile without any interest vectors cannot be scored, so matchScores
// returns the wrapped scoring error and nil maps.
func TestMatchScoresOwnerWithoutVectors(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := storage.New(t.TempDir())
	owner := testOwnerProfile()
	owner.Keywords = nil
	owner.ContentKeywords = nil
	owner.Hashtags = nil
	owner.ProfileTags = nil
	saveMe(t, store, &owner)
	logger, _ := bufferLogger()

	scores, breakdowns, err := cli.MatchScoresForTest(cfg, store, logger)
	if err == nil {
		t.Fatal("expected an error for an owner profile without interest vectors")
	}
	if !strings.Contains(err.Error(), "score users") {
		t.Errorf("expected the score-users wrap, got %v", err)
	}
	if !strings.Contains(err.Error(), "no interest vectors") {
		t.Errorf("expected the underlying vectors error, got %v", err)
	}
	if scores != nil || breakdowns != nil {
		t.Errorf("expected nil maps on error, got scores=%v breakdowns=%v", scores, breakdowns)
	}
}
