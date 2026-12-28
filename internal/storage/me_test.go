package storage_test

import (
	"testing"

	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
)

func TestSaveMeRoundTrip(t *testing.T) {
	t.Parallel()
	const (
		followingCount = 80
		followersCount = 100
		keywordWeight  = 0.9
	)
	store := storage.NewWithClock(t.TempDir(), fixedClock())
	owner := &model.Me{
		Type:            model.TypeMe,
		Handle:          "@alice@example.social",
		Username:        "alice",
		Instance:        "example.social",
		URL:             "https://example.social/@alice",
		DisplayName:     "Alice",
		Bio:             "photography and linux",
		Updated:         "2026-02-05T12:00:00Z",
		FollowingCount:  followingCount,
		FollowersCount:  followersCount,
		Keywords:        []model.Keyword{{Term: "photography", Weight: keywordWeight}},
		ContentKeywords: nil,
		Following:       []string{"bob@mas.example"},
		Followers:       nil,
		Boosted:         nil,
		Mentioned:       nil,
		Hashtags:        []string{"photography"},
		ProfileTags:     nil,
	}
	body := "# Alice\n\nBio text.\n"
	if err := store.SaveMe(owner, body); err != nil {
		t.Fatalf("SaveMe failed: %v", err)
	}

	loaded, loadedBody, lerr := store.LoadMe()
	if lerr != nil {
		t.Fatalf("LoadMe failed: %v", lerr)
	}
	if loaded == nil {
		t.Fatalf("expected a loaded me profile")
	}
	if loaded.Handle != owner.Handle || loaded.DisplayName != owner.DisplayName ||
		loaded.FollowingCount != followingCount || loaded.FollowersCount != followersCount ||
		len(loaded.Keywords) != 1 {
		t.Errorf("round trip mismatch: %+v", loaded)
	}
	if loadedBody != body {
		t.Errorf("unexpected body: %q", loadedBody)
	}
}
