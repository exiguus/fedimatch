package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/cli"
	"github.com/exiguus/fedimatch/internal/storage"
)

const (
	testTopN        = 20
	testBaseURL     = "https://fedimatch.test"
	testOwnerHandle = "@owner@home.example"
	testFilePerm    = 0o600
)

// newFileRootStore returns a store whose root path is a regular file, so
// every directory listing below it fails with ENOTDIR. Used to exercise the
// runners' error wraps hermetically.
func newFileRootStore(t *testing.T) *storage.Store {
	t.Helper()
	root := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(root, []byte("not a directory"), testFilePerm); err != nil {
		t.Fatalf("write file root failed: %v", err)
	}
	return storage.New(root)
}

// TestRunCrawlEmptyDataDir checks that the crawl runner finishes without
// error on an empty data directory. The crawl queue is built only from
// stored instances, the owner network and user homes — all absent here — so
// the run visits zero instances and never touches the network.
func TestRunCrawlEmptyDataDir(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Handle = testOwnerHandle // Validation requires a handle for crawl.
	store := storage.New(t.TempDir())

	err := cli.RunCommandForTest(context.Background(), "crawl", cfg, store, testLogger())
	if err != nil {
		t.Fatalf("expected a hermetic empty crawl run, got %v", err)
	}
}

// TestRunCrawlStoreError checks the crawl runner's error wrap when the data
// directory cannot be listed (the store root is a regular file).
func TestRunCrawlStoreError(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Handle = testOwnerHandle
	store := newFileRootStore(t)

	err := cli.RunCommandForTest(context.Background(), "crawl", cfg, store, testLogger())
	if err == nil {
		t.Fatal("expected an error for an unreadable data directory")
	}
	if !strings.Contains(err.Error(), "crawl: build crawl queue") {
		t.Errorf("expected the crawl wrap, got %v", err)
	}
}

// TestRunMapsEmptyDataDir checks that the maps runner writes both map files
// even when no instances or users are stored yet.
func TestRunMapsEmptyDataDir(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := storage.New(t.TempDir())

	err := cli.RunCommandForTest(context.Background(), "maps", cfg, store, testLogger())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	for _, path := range []string{store.MapInstancesPath(), store.MapUsersPath()} {
		if _, serr := os.Stat(path); serr != nil {
			t.Errorf("expected map file %s to exist: %v", path, serr)
		}
	}
}

// TestRunMapsStoreError checks the maps runner's error wrap when the data
// directory cannot be listed.
func TestRunMapsStoreError(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := newFileRootStore(t)

	err := cli.RunCommandForTest(context.Background(), "maps", cfg, store, testLogger())
	if err == nil {
		t.Fatal("expected an error for an unreadable data directory")
	}
	if !strings.Contains(err.Error(), "generate maps") {
		t.Errorf("expected the generate-maps wrap, got %v", err)
	}
}

// TestRunMatchWithoutMeFile checks that the match runner fails with the
// scoring error when the owner profile is missing.
func TestRunMatchWithoutMeFile(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := storage.New(t.TempDir())

	err := cli.RunCommandForTest(context.Background(), "match", cfg, store, testLogger())
	if err == nil {
		t.Fatal("expected an error without me.md")
	}
	if !strings.Contains(err.Error(), "me.md not found") {
		t.Errorf("expected the me.md error, got %v", err)
	}
}

// TestRunMatchWritesLatest checks that the match runner scores the stored
// users and writes matches/latest.md naming the candidate.
func TestRunMatchWritesLatest(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Match.TopN = testTopN
	store := storage.New(t.TempDir())
	owner := testOwnerProfile()
	saveMe(t, store, &owner)
	user := testUserProfile(testAcctBob)
	saveUser(t, store, &user)

	err := cli.RunCommandForTest(context.Background(), "match", cfg, store, testLogger())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	data, rerr := os.ReadFile(store.LatestMatchesPath())
	if rerr != nil {
		t.Fatalf("expected a latest matches file: %v", rerr)
	}
	if !strings.Contains(string(data), testAcctBob) {
		t.Errorf("expected %s in the latest matches file, got %q", testAcctBob, string(data))
	}
}

// TestRunMatchWriteLatestError checks the match runner's second error wrap:
// scoring succeeds, but writing matches/latest.md fails because a regular
// file blocks the matches directory.
func TestRunMatchWriteLatestError(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Match.TopN = testTopN
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "matches"), []byte("blocked"), testFilePerm); err != nil {
		t.Fatalf("write blocking file failed: %v", err)
	}
	store := storage.New(root)
	owner := testOwnerProfile()
	saveMe(t, store, &owner)
	user := testUserProfile(testAcctBob)
	saveUser(t, store, &user)

	err := cli.RunCommandForTest(context.Background(), "match", cfg, store, testLogger())
	if err == nil {
		t.Fatal("expected a write error for the blocked matches directory")
	}
	if !strings.Contains(err.Error(), "write latest matches") {
		t.Errorf("expected the write-latest wrap, got %v", err)
	}
}

// TestRunNotifyWithoutCandidates checks that the notify runner finishes
// without sending anything when no match candidate exists. Sending is not
// reachable hermetically: runNotify builds its sender with the hardcoded
// public Telegram API base (no injection point), so any test that reached
// the send call would hit the real api.telegram.org. With zero users the
// scorer returns no candidates and SendDaily returns before any request.
func TestRunNotifyWithoutCandidates(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Web.BaseURL = testBaseURL // Validation checks the base URL for notify.
	store := storage.New(t.TempDir())
	owner := testOwnerProfile()
	saveMe(t, store, &owner)
	logger, buf := bufferLogger()

	err := cli.RunCommandForTest(context.Background(), "notify", cfg, store, logger)
	if err != nil {
		t.Fatalf("expected no error without candidates, got %v", err)
	}
	if !strings.Contains(buf.String(), "notify finished") || !strings.Contains(buf.String(), "sent=false") {
		t.Errorf("expected a not-sent log record, got %q", buf.String())
	}
}

// TestRunNotifyWithoutMeFile checks that the notify runner wraps the
// scoring error when the owner profile is missing.
func TestRunNotifyWithoutMeFile(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Web.BaseURL = testBaseURL
	store := storage.New(t.TempDir())

	err := cli.RunCommandForTest(context.Background(), "notify", cfg, store, testLogger())
	if err == nil {
		t.Fatal("expected an error without me.md")
	}
	if !strings.Contains(err.Error(), "send daily match") {
		t.Errorf("expected the send-daily wrap, got %v", err)
	}
	if !strings.Contains(err.Error(), "me.md not found") {
		t.Errorf("expected the me.md error, got %v", err)
	}
}

// TestRunSitegenWithoutMeFile checks that the sitegen runner tolerates a
// missing owner profile: matchScores returns empty scores and the site is
// generated from the (empty) data directory.
func TestRunSitegenWithoutMeFile(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Web.BaseURL = testBaseURL // Validation checks the base URL for sitegen.
	store := storage.New(t.TempDir())

	err := cli.RunCommandForTest(context.Background(), "sitegen", cfg, store, testLogger())
	if err != nil {
		t.Fatalf("expected sitegen to tolerate a missing me.md, got %v", err)
	}
	indexPath := filepath.Join(store.SiteDir(), "index.html")
	if _, serr := os.Stat(indexPath); serr != nil {
		t.Errorf("expected a generated index page: %v", serr)
	}
}

// TestRunSitegenOwnerWithoutVectors checks that runSitegen returns the
// matchScores error unwrapped when the owner profile has no interest
// vectors (the site cannot be scored, so generation never starts).
func TestRunSitegenOwnerWithoutVectors(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Web.BaseURL = testBaseURL
	store := storage.New(t.TempDir())
	owner := testOwnerProfile()
	owner.Keywords = nil
	owner.ContentKeywords = nil
	owner.Hashtags = nil
	owner.ProfileTags = nil
	saveMe(t, store, &owner)

	err := cli.RunCommandForTest(context.Background(), "sitegen", cfg, store, testLogger())
	if err == nil {
		t.Fatal("expected an error for an owner profile without interest vectors")
	}
	if !strings.Contains(err.Error(), "no interest vectors") {
		t.Errorf("expected the vectors error, got %v", err)
	}
	if strings.Contains(err.Error(), "generate site") {
		t.Errorf("matchScores errors must be returned unwrapped, got %v", err)
	}
}

// TestRunSitegenGenerateError checks the sitegen runner's generate wrap:
// matchScores succeeds (it never reads the match history), but the site
// generation fails because a regular file blocks the matches directory
// that the site data loader lists.
func TestRunSitegenGenerateError(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Web.BaseURL = testBaseURL
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "matches"), []byte("blocked"), testFilePerm); err != nil {
		t.Fatalf("write blocking file failed: %v", err)
	}
	store := storage.New(root)

	err := cli.RunCommandForTest(context.Background(), "sitegen", cfg, store, testLogger())
	if err == nil {
		t.Fatal("expected a generate error for the blocked matches directory")
	}
	if !strings.Contains(err.Error(), "generate site") {
		t.Errorf("expected the generate-site wrap, got %v", err)
	}
}

// TestRunSitegenWithScores checks that the sitegen runner generates the
// site with match scores when the owner profile and a user exist.
func TestRunSitegenWithScores(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Web.BaseURL = testBaseURL
	store := storage.New(t.TempDir())
	owner := testOwnerProfile()
	saveMe(t, store, &owner)
	user := testUserProfile(testAcctBob)
	saveUser(t, store, &user)

	err := cli.RunCommandForTest(context.Background(), "sitegen", cfg, store, testLogger())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	userPage := filepath.Join(store.SiteDir(), "users", storage.SanitizeName(testAcctBob)+".html")
	if _, serr := os.Stat(userPage); serr != nil {
		t.Errorf("expected a generated user page: %v", serr)
	}
}

// TestRunPipelineFailsAtMatch checks the pipeline error path: on an empty
// data directory the crawl step runs hermetically (empty queue, no network)
// and the maps step succeeds, but the match step fails without me.md and
// aborts the pipeline with a step-wrapped error.
func TestRunPipelineFailsAtMatch(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Handle = testOwnerHandle // Validation requires a handle for run.
	cfg.Web.BaseURL = testBaseURL
	store := storage.New(t.TempDir())

	err := cli.RunCommandForTest(context.Background(), "run", cfg, store, testLogger())
	if err == nil {
		t.Fatal("expected the pipeline to fail at the match step")
	}
	if !strings.Contains(err.Error(), "pipeline step match") {
		t.Errorf("expected the pipeline step wrap, got %v", err)
	}
	if !strings.Contains(err.Error(), "me.md not found") {
		t.Errorf("expected the me.md error, got %v", err)
	}
}

// TestRunPipelineSuccess checks a full hermetic pipeline run: crawl (empty
// queue — owner and user instances are blanked so no crawl candidate and
// thus no network request exists), maps, match and sitegen all succeed and
// leave their output files behind.
func TestRunPipelineSuccess(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Handle = testOwnerHandle
	cfg.Web.BaseURL = testBaseURL
	cfg.Match.TopN = testTopN
	store := storage.New(t.TempDir())
	owner := testOwnerProfile()
	owner.Instance = "" // Keep the crawl queue empty: no network requests.
	saveMe(t, store, &owner)
	user := testUserProfile(testAcctBob)
	user.Instance = "" // Same: no crawl candidate from the user home.
	saveUser(t, store, &user)

	err := cli.RunCommandForTest(context.Background(), "run", cfg, store, testLogger())
	if err != nil {
		t.Fatalf("expected a hermetic pipeline run, got %v", err)
	}
	outputs := []string{
		store.MapInstancesPath(),
		store.MapUsersPath(),
		store.LatestMatchesPath(),
		filepath.Join(store.SiteDir(), "index.html"),
	}
	for _, path := range outputs {
		if _, serr := os.Stat(path); serr != nil {
			t.Errorf("expected pipeline output %s to exist: %v", path, serr)
		}
	}
}

// TestRunProfileInvalidHandle checks the one hermetic path of the profile
// runner: an unparseable handle fails before any request is built. The
// success path is not testable hermetically — runProfile constructs its own
// HTTPS client for the handle's home instance (hardcoded scheme and host,
// no injection point), so it would contact a real external host.
func TestRunProfileInvalidHandle(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Handle = "not-a-handle"
	store := storage.New(t.TempDir())

	err := cli.RunProfileForTest(context.Background(), cfg, store, testLogger())
	if err == nil {
		t.Fatal("expected a handle parse error")
	}
	if !strings.Contains(err.Error(), "build owner profile") {
		t.Errorf("expected the runProfile wrap, got %v", err)
	}
	if !strings.Contains(err.Error(), "invalid fediverse handle") {
		t.Errorf("expected the underlying parse error, got %v", err)
	}
}
