package storage_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
)

const testScore = 0.42

// fixedClock returns a deterministic clock for tests.
func fixedClock() func() time.Time {
	return func() time.Time {
		return time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC)
	}
}

// fullUser returns a user with all fields initialized (exhaustruct).
func fullUser(acct string) model.User {
	return model.User{
		Type:            model.TypeUser,
		Acct:            acct,
		Username:        model.UsernameOf(acct),
		Instance:        model.DomainOf(acct, ""),
		URL:             model.ProfileURL(acct),
		Avatar:          "",
		AvatarFetchedAt: "",
		DisplayName:     "Alice",
		Bio:             "photography and linux",
		Fields:          []model.Field{{Name: "Pronouns", Value: "she/her"}},
		Hashtags:        []string{"photography", "linux"},
		Keywords:        []model.Keyword{{Term: "photography", Weight: 0.9}},
		ContentKeywords: nil,
		ProfileTags:     nil,
		FollowersCount:  100,
		FollowingCount:  80,
		StatusesCount:   500,
		Bot:             false,
		CreatedAt:       "2020-01-01T00:00:00Z",
		LastStatusAt:    "2026-02-01T00:00:00Z",
		LastCrawled:     "2026-02-05T12:00:00Z",
		FirstSeen:       "2026-02-05T12:00:00Z",
		FirstMatched:    "",
		Stub:            false,
		Source:          model.SourceDirectory,
		Following:       []string{"bob@mas.example"},
		Followers:       []string{"carol@mas.example"},
		Languages:       []string{"en"},
	}
}

func TestSplitMarkdown(t *testing.T) {
	t.Parallel()
	doc := "---\ntype: user\nacct: alice@example.social\n---\n\n# Alice\n\nHello.\n"
	fm, body, err := storage.SplitMarkdown([]byte(doc))
	if err != nil {
		t.Fatalf("SplitMarkdown failed: %v", err)
	}
	if string(fm) != "type: user\nacct: alice@example.social" {
		t.Errorf("unexpected frontmatter: %q", string(fm))
	}
	if body != "# Alice\n\nHello.\n" {
		t.Errorf("unexpected body: %q", body)
	}

	if _, _, perr := storage.SplitMarkdown([]byte("no frontmatter here")); perr == nil {
		t.Errorf("expected FormatError for missing frontmatter")
	} else {
		var formatErr *storage.FormatError
		if !errors.As(perr, &formatErr) {
			t.Errorf("expected FormatError, got %T", perr)
		}
	}
}

func TestWriteReadRoundTrip(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())
	user := fullUser("alice@example.social")
	if err := store.SaveUser(&user, "# Alice\n\nBio text.\n"); err != nil {
		t.Fatalf("SaveUser failed: %v", err)
	}

	loaded, body, err := store.LoadUser("alice@example.social")
	if err != nil {
		t.Fatalf("LoadUser failed: %v", err)
	}
	if loaded.Acct != user.Acct || loaded.DisplayName != user.DisplayName {
		t.Errorf("round trip mismatch: %+v", loaded)
	}
	if loaded.FollowersCount != 100 || len(loaded.Keywords) != 1 {
		t.Errorf("round trip field mismatch: %+v", loaded)
	}
	if body != "# Alice\n\nBio text.\n" {
		t.Errorf("unexpected body: %q", body)
	}

	missing, _, err := store.LoadUser("nobody@example.social")
	if err != nil {
		t.Fatalf("LoadUser missing failed: %v", err)
	}
	if missing != nil {
		t.Errorf("expected nil for missing user, got %+v", missing)
	}
}

func TestSanitizeName(t *testing.T) {
	t.Parallel()
	if got := storage.SanitizeName("alice@example.social"); got != "alice@example.social" {
		t.Errorf("expected unchanged name, got %q", got)
	}
	if got := storage.SanitizeName("../etc/passwd"); got == "../etc/passwd" {
		t.Errorf("expected sanitization, got %q", got)
	}
	if got := storage.SanitizeName(""); got != "_" {
		t.Errorf("expected underscore for empty name, got %q", got)
	}
}

func TestEnsureUserStub(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())

	stub, created, err := store.EnsureUserStub("bob@mas.example", model.SourceConnection)
	if err != nil {
		t.Fatalf("EnsureUserStub failed: %v", err)
	}
	if !created || !stub.Stub {
		t.Errorf("expected new stub, got created=%v stub=%v", created, stub.Stub)
	}
	if stub.FirstSeen != "2026-02-05T12:00:00Z" {
		t.Errorf("expected fixed FirstSeen, got %q", stub.FirstSeen)
	}

	again, createdAgain, err := store.EnsureUserStub("bob@mas.example", model.SourceConnection)
	if err != nil {
		t.Fatalf("second EnsureUserStub failed: %v", err)
	}
	if createdAgain {
		t.Errorf("expected existing stub, not a new one")
	}
	if again.Acct != stub.Acct {
		t.Errorf("expected same acct, got %q", again.Acct)
	}

	// A full profile must not be replaced by a stub.
	full := fullUser("carol@mas.example")
	if serr := store.SaveUser(&full, "# Carol\n"); serr != nil {
		t.Fatalf("SaveUser failed: %v", serr)
	}
	existing, createdExisting, err := store.EnsureUserStub("carol@mas.example", model.SourceConnection)
	if err != nil {
		t.Fatalf("EnsureUserStub on full profile failed: %v", err)
	}
	if createdExisting || existing.Stub {
		t.Errorf("full profile must not become a stub")
	}
}

func TestEnsureInstanceStub(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())

	stub, created, err := store.EnsureInstanceStub("mas.example", model.ViaPeers)
	if err != nil {
		t.Fatalf("EnsureInstanceStub failed: %v", err)
	}
	if !created || stub.CrawlStatus != model.StatusDiscovered {
		t.Errorf("expected new discovered stub, got %+v", stub)
	}

	_, createdAgain, err := store.EnsureInstanceStub("mas.example", model.ViaPeers)
	if err != nil {
		t.Fatalf("second EnsureInstanceStub failed: %v", err)
	}
	if createdAgain {
		t.Errorf("expected existing instance, not a new stub")
	}
}

func TestListUsersAndInstances(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())

	alice := fullUser("alice@example.social")
	bob := fullUser("bob@mas.example")
	if err := store.SaveUser(&alice, "# Alice\n"); err != nil {
		t.Fatalf("SaveUser alice: %v", err)
	}
	if err := store.SaveUser(&bob, "# Bob\n"); err != nil {
		t.Fatalf("SaveUser bob: %v", err)
	}
	users, err := store.ListUsers()
	if err != nil {
		t.Fatalf("ListUsers failed: %v", err)
	}
	if len(users) != 2 {
		t.Errorf("expected 2 users, got %d", len(users))
	}

	inst := &model.Instance{
		Type:             model.TypeInstance,
		Domain:           "example.social",
		URL:              "https://example.social",
		Software:         "mastodon",
		Version:          "4.3.0",
		Title:            "Example",
		Description:      "An example instance",
		UsersFound:       2,
		ProfilesCreated:  2,
		PeersCount:       10,
		LinkedInstances:  nil,
		FirstSeen:        "2026-02-05T12:00:00Z",
		LastCrawled:      "2026-02-05T12:00:00Z",
		CrawlStatus:      model.StatusOK,
		RobotsAllowed:    true,
		DirectoryEnabled: true,
		Notes:            "",
	}
	if serr := store.SaveInstance(inst, "# example.social\n"); serr != nil {
		t.Fatalf("SaveInstance failed: %v", serr)
	}
	instances, err := store.ListInstances()
	if err != nil {
		t.Fatalf("ListInstances failed: %v", err)
	}
	if len(instances) != 1 || instances[0].Domain != "example.social" {
		t.Errorf("unexpected instances: %+v", instances)
	}
}

func TestMatchHistory(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())

	match := &model.Match{
		Type:    model.TypeMatch,
		Date:    "2026-02-05",
		Acct:    "alice@example.social",
		Score:   testScore,
		Sent:    true,
		Reasons: []string{"shared interest: photography"},
	}
	if err := store.SaveMatch(match); err != nil {
		t.Fatalf("SaveMatch failed: %v", err)
	}
	// The candidates file must not be treated as history.
	if err := store.WriteMarkdown(
		store.LatestMatchesPath(),
		map[string]string{"type": "matches"},
		"# Latest\n",
	); err != nil {
		t.Fatalf("WriteMarkdown latest failed: %v", err)
	}

	history, err := store.ListMatchHistory()
	if err != nil {
		t.Fatalf("ListMatchHistory failed: %v", err)
	}
	if len(history) != 1 || history[0].Acct != "alice@example.social" {
		t.Errorf("unexpected history: %+v", history)
	}
	if !history[0].Sent {
		t.Errorf("expected sent match")
	}
}

func TestLoadMeMissing(t *testing.T) {
	t.Parallel()
	store := storage.New(t.TempDir())
	me, _, err := store.LoadMe()
	if err != nil {
		t.Fatalf("LoadMe failed: %v", err)
	}
	if me != nil {
		t.Errorf("expected nil me for missing file")
	}
	if _, statErr := os.Stat(store.MePath()); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("expected me.md to not exist")
	}
}

func TestSaveAvatarRoundTrip(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())
	if err := store.SaveAvatar("alice@example.com.png", []byte("png-bytes")); err != nil {
		t.Fatalf("SaveAvatar failed: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(store.AvatarsDir(), "alice@example.com.png"))
	if err != nil {
		t.Fatalf("read avatar failed: %v", err)
	}
	if string(data) != "png-bytes" {
		t.Errorf("unexpected avatar content: %q", data)
	}
}

func TestPruneExpiredStubs(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())
	now := fixedClock()()
	const ttl = 30 * 24 * time.Hour

	// Old user stub: deleted. Fresh stub, old crawled user and a stub with an
	// unparseable first-seen date: kept.
	oldStub := fullUser("old@example.com")
	oldStub.Stub = true
	oldStub.FirstSeen = "2025-12-01T00:00:00Z"
	freshStub := fullUser("fresh@example.com")
	freshStub.Stub = true
	freshStub.FirstSeen = "2026-02-01T00:00:00Z"
	oldCrawled := fullUser("crawled@example.com")
	oldCrawled.FirstSeen = "2025-12-01T00:00:00Z"
	brokenStub := fullUser("broken@example.com")
	brokenStub.Stub = true
	brokenStub.FirstSeen = "not-a-date"
	for _, user := range []model.User{oldStub, freshStub, oldCrawled, brokenStub} {
		u := user
		if err := store.SaveUser(&u, "# stub\n"); err != nil {
			t.Fatalf("SaveUser failed: %v", err)
		}
	}

	// Old discovered instance stub: deleted. Old crawled instance: kept.
	oldInst := &model.Instance{
		Type:             model.TypeInstance,
		Domain:           "old.example",
		URL:              "https://old.example",
		Software:         "",
		Version:          "",
		Title:            "",
		Description:      "",
		UsersFound:       0,
		ProfilesCreated:  0,
		PeersCount:       0,
		LinkedInstances:  nil,
		FirstSeen:        "2025-12-01T00:00:00Z",
		LastCrawled:      "",
		CrawlStatus:      model.StatusDiscovered,
		RobotsAllowed:    false,
		DirectoryEnabled: false,
		Notes:            "",
	}
	okInst := &model.Instance{
		Type:             model.TypeInstance,
		Domain:           "ok.example",
		URL:              "https://ok.example",
		Software:         "",
		Version:          "",
		Title:            "",
		Description:      "",
		UsersFound:       0,
		ProfilesCreated:  0,
		PeersCount:       0,
		LinkedInstances:  nil,
		FirstSeen:        "2025-12-01T00:00:00Z",
		LastCrawled:      "2026-02-01T00:00:00Z",
		CrawlStatus:      model.StatusOK,
		RobotsAllowed:    true,
		DirectoryEnabled: true,
		Notes:            "",
	}
	for _, inst := range []*model.Instance{oldInst, okInst} {
		if err := store.SaveInstance(inst, "# inst\n"); err != nil {
			t.Fatalf("SaveInstance failed: %v", err)
		}
	}

	prunedUsers, prunedInstances, err := store.PruneExpiredStubs(now, ttl)
	if err != nil {
		t.Fatalf("PruneExpiredStubs failed: %v", err)
	}
	if prunedUsers != 1 || prunedInstances != 1 {
		t.Errorf("expected 1 user and 1 instance pruned, got %d/%d", prunedUsers, prunedInstances)
	}
	if user, _, lerr := store.LoadUser("old@example.com"); lerr != nil || user != nil {
		t.Errorf("expected old stub deleted, got user=%v err=%v", user, lerr)
	}
	for _, acct := range []string{"fresh@example.com", "crawled@example.com", "broken@example.com"} {
		if user, _, lerr := store.LoadUser(acct); lerr != nil || user == nil {
			t.Errorf("expected %s kept, got user=%v err=%v", acct, user, lerr)
		}
	}
	if inst, _, lerr := store.LoadInstance("old.example"); lerr != nil || inst != nil {
		t.Errorf("expected old instance stub deleted, got inst=%v err=%v", inst, lerr)
	}
	if inst, _, lerr := store.LoadInstance("ok.example"); lerr != nil || inst == nil {
		t.Errorf("expected crawled instance kept, got inst=%v err=%v", inst, lerr)
	}
}

func TestPruneExpiredStubsDisabled(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())
	stub := fullUser("old@example.com")
	stub.Stub = true
	stub.FirstSeen = "2025-12-01T00:00:00Z"
	if err := store.SaveUser(&stub, "# stub\n"); err != nil {
		t.Fatalf("SaveUser failed: %v", err)
	}
	prunedUsers, prunedInstances, err := store.PruneExpiredStubs(fixedClock()(), 0)
	if err != nil {
		t.Fatalf("PruneExpiredStubs failed: %v", err)
	}
	if prunedUsers != 0 || prunedInstances != 0 {
		t.Errorf("expected no pruning with ttl=0, got %d/%d", prunedUsers, prunedInstances)
	}
	if user, _, lerr := store.LoadUser("old@example.com"); lerr != nil || user == nil {
		t.Errorf("expected stub kept with ttl=0, got user=%v err=%v", user, lerr)
	}
}

const (
	testDirPerm  = 0o755
	testFilePerm = 0o644
)

// writeRawFile writes raw content to path; a helper for corrupt files that
// the Save* methods would never produce.
func writeRawFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), testDirPerm); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), testFilePerm); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// quarantinedCopy returns the path a quarantined file was moved to.
func quarantinedCopy(t *testing.T, store *storage.Store, path string) string {
	t.Helper()
	rel, err := filepath.Rel(store.Root(), path)
	if err != nil {
		t.Fatalf("rel %s: %v", path, err)
	}
	return filepath.Join(store.Root(), "corrupt", rel)
}

func TestListUsersSkipsCorruptFiles(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())

	alice := fullUser("alice@example.social")
	bob := fullUser("bob@mas.example")
	for _, user := range []model.User{alice, bob} {
		u := user
		if err := store.SaveUser(&u, "# user\n"); err != nil {
			t.Fatalf("SaveUser failed: %v", err)
		}
	}
	// One file with invalid YAML frontmatter, one without frontmatter at all.
	badYAML := store.UserPath("mallory@evil.example")
	writeRawFile(t, badYAML, "---\nacct: [unclosed\n---\n\n# Mallory\n")
	noFrontmatter := store.UserPath("trent@evil.example")
	writeRawFile(t, noFrontmatter, "# Trent\n\nno frontmatter here\n")

	users, err := store.ListUsers()
	if err != nil {
		t.Fatalf("ListUsers must not abort on corrupt files: %v", err)
	}
	if len(users) != 2 {
		t.Errorf("expected 2 intact users, got %d", len(users))
	}
	if corrupt := store.CorruptFiles(); len(corrupt) != 2 {
		t.Errorf("expected 2 recorded corrupt files, got %d", len(corrupt))
	}
	for _, path := range []string{badYAML, noFrontmatter} {
		if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("expected %s to be moved away", path)
		}
		if _, statErr := os.Stat(quarantinedCopy(t, store, path)); statErr != nil {
			t.Errorf("expected quarantined copy of %s: %v", path, statErr)
		}
	}
}

func TestListInstancesSkipsCorruptFiles(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())
	if _, _, err := store.EnsureInstanceStub("good.example", model.ViaPeers); err != nil {
		t.Fatalf("EnsureInstanceStub failed: %v", err)
	}
	badPath := store.InstancePath("broken.example")
	writeRawFile(t, badPath, "---\ndomain: [unclosed\n---\n")

	instances, err := store.ListInstances()
	if err != nil {
		t.Fatalf("ListInstances must not abort on corrupt files: %v", err)
	}
	if len(instances) != 1 || instances[0].Domain != "good.example" {
		t.Errorf("unexpected instances: %+v", instances)
	}
	if corrupt := store.CorruptFiles(); len(corrupt) != 1 {
		t.Errorf("expected 1 recorded corrupt file, got %d", len(corrupt))
	}
	if _, statErr := os.Stat(quarantinedCopy(t, store, badPath)); statErr != nil {
		t.Errorf("expected quarantined copy of %s: %v", badPath, statErr)
	}
}

func TestListMatchHistorySkipsCorruptFiles(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())
	match := &model.Match{
		Type:    model.TypeMatch,
		Date:    "2026-02-05",
		Acct:    "alice@example.social",
		Score:   testScore,
		Sent:    true,
		Reasons: []string{"shared interest: photography"},
	}
	if err := store.SaveMatch(match); err != nil {
		t.Fatalf("SaveMatch failed: %v", err)
	}
	writeRawFile(t, filepath.Join(store.MatchesDir(), "2026-02-04_bob@mas.example.md"),
		"---\ndate: [unclosed\n---\n")

	history, err := store.ListMatchHistory()
	if err != nil {
		t.Fatalf("ListMatchHistory must not abort on corrupt files: %v", err)
	}
	if len(history) != 1 || history[0].Acct != "alice@example.social" {
		t.Errorf("unexpected history: %+v", history)
	}
	if corrupt := store.CorruptFiles(); len(corrupt) != 1 {
		t.Errorf("expected 1 recorded corrupt file, got %d", len(corrupt))
	}
}

func TestLoadUserCorruptTreatedAsAbsent(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())
	writeRawFile(t, store.UserPath("alice@example.social"), "---\nacct: [unclosed\n---\n")

	user, _, err := store.LoadUser("alice@example.social")
	if err != nil {
		t.Fatalf("LoadUser must treat a corrupt file as absent: %v", err)
	}
	if user != nil {
		t.Errorf("expected nil user for corrupt file, got %+v", user)
	}
	if corrupt := store.CorruptFiles(); len(corrupt) != 1 {
		t.Errorf("expected 1 recorded corrupt file, got %d", len(corrupt))
	}

	// Self-heal: a fresh stub can be created where the corrupt file was.
	stub, created, serr := store.EnsureUserStub("alice@example.social", model.SourceConnection)
	if serr != nil {
		t.Fatalf("EnsureUserStub after quarantine failed: %v", serr)
	}
	if !created || !stub.Stub {
		t.Errorf("expected fresh stub after quarantine, got created=%v stub=%v", created, stub.Stub)
	}
}

func TestLoadMeCorruptTreatedAsAbsent(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())
	writeRawFile(t, store.MePath(), "---\nhandle: [unclosed\n---\n")

	me, _, err := store.LoadMe()
	if err != nil {
		t.Fatalf("LoadMe must treat a corrupt file as absent: %v", err)
	}
	if me != nil {
		t.Errorf("expected nil me for corrupt file, got %+v", me)
	}
}

func TestReadMarkdownCorruptError(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())
	badPath := store.UserPath("alice@example.social")
	writeRawFile(t, badPath, "no frontmatter at all\n")

	var target model.User
	_, err := store.ReadMarkdown(badPath, &target)
	var corrupt *storage.CorruptError
	if !errors.As(err, &corrupt) {
		t.Fatalf("expected *CorruptError, got %v", err)
	}
	if corrupt.Path != badPath {
		t.Errorf("unexpected corrupt path: %q", corrupt.Path)
	}

	// Missing files keep their os.ErrNotExist identity.
	missingPath := store.UserPath("nobody@example.social")
	if _, merr := store.ReadMarkdown(missingPath, &target); !errors.Is(merr, os.ErrNotExist) {
		t.Errorf("expected os.ErrNotExist for missing file, got %v", merr)
	}
}

func TestListUsersAbortsOnIOErrors(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())
	// A symlink loop is unreadable without being missing or corrupt: real
	// I/O errors must still abort the list.
	loopPath := store.UserPath("loop@example.social")
	if err := os.MkdirAll(store.UsersDir(), testDirPerm); err != nil {
		t.Fatalf("mkdir users dir: %v", err)
	}
	if err := os.Symlink(filepath.Base(loopPath), loopPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	_, err := store.ListUsers()
	if err == nil {
		t.Fatalf("expected ListUsers to abort on an unreadable file")
	}
	var corrupt *storage.CorruptError
	if errors.As(err, &corrupt) {
		t.Errorf("I/O error must not be reported as corrupt: %v", err)
	}
	if corrupt := store.CorruptFiles(); len(corrupt) != 0 {
		t.Errorf("expected no recorded corrupt files, got %d", len(corrupt))
	}
}

func TestRunStatusRoundTrip(t *testing.T) {
	t.Parallel()
	store := storage.NewWithClock(t.TempDir(), fixedClock())

	// A missing status file loads as nil without error.
	if status, _, err := store.LoadRunStatus(); err != nil || status != nil {
		t.Fatalf("expected nil status for missing file, got %+v err %v", status, err)
	}

	status := &model.RunStatus{
		Type:     model.TypeRunStatus,
		Command:  "run",
		Started:  "2026-02-05T11:30:00Z",
		Finished: "2026-02-05T11:37:00Z",
		OK:       false,
		Error:    "pipeline step crawl: boom",
	}
	if err := store.SaveRunStatus(status, "# status\n"); err != nil {
		t.Fatalf("SaveRunStatus failed: %v", err)
	}
	loaded, body, err := store.LoadRunStatus()
	if err != nil {
		t.Fatalf("LoadRunStatus failed: %v", err)
	}
	if loaded == nil || loaded.Command != "run" || loaded.OK ||
		loaded.Error != "pipeline step crawl: boom" {
		t.Errorf("unexpected status round trip: %+v", loaded)
	}
	if loaded.Started != status.Started || loaded.Finished != status.Finished {
		t.Errorf("unexpected timestamps: %+v", loaded)
	}
	if body != "# status\n" {
		t.Errorf("unexpected body: %q", body)
	}
}
