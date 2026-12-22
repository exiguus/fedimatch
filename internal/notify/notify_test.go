package notify_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/matching"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/notify"
	"github.com/exiguus/fedimatch/internal/storage"
)

const (
	testMinScore      = 0.01
	testHighMinScore  = 2.0
	testTopN          = 20
	testFollowers     = 100
	testFollowing     = 50
	testStatuses      = 300
	testKeywordWeight = 0.9
	testOwnerWeight   = 1.0
	testAcct          = "bob@mas.example"
	fakeQueueSize     = 8
)

// telegramRequest mirrors the JSON body sent to the fake Bot API.
type telegramRequest struct {
	ChatID                string `json:"chat_id"`
	Text                  string `json:"text"`
	ParseMode             string `json:"parse_mode"`
	DisableWebPagePreview bool   `json:"disable_web_page_preview"`
}

// capturedRequest records the path and decoded body of one fake API call.
type capturedRequest struct {
	Path string
	Body telegramRequest
}

func fixedNow() time.Time {
	return time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC)
}

func testLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

// testConfig returns a full configuration literal for deterministic tests.
func testConfig() config.Config {
	return config.Config{
		Handle:  "",
		DataDir: "",
		Web: config.WebConfig{
			Port: "", RateLimitRPS: 0, RateLimitBurst: 0,
			BaseURL: "https://fedimatch.test", TrustedProxies: nil,
		},
		Crawl: config.CrawlConfig{
			MaxInstancesPerRun: 0, MaxUsersPerInstance: 0, Delay: 0, Jitter: 0,
			BetweenInstances: 0, RequestBudget: 0, RecrawlInterval: 0, CacheTTL: 0, StatusesPerUser: 0,
			ConnectionsPerUser: 0, MaxStoredPeers: 0, SkipBots: false, FetchConnections: false,
			Timeout: 0, UserAgent: "", StubTTL: 0, MaxConcurrentInstances: 0,
			NetworkRetries: 0, RetryBackoff: 0,
			OwnDomain: "", IgnoreRobotsOwnInstance: false, InstanceBlacklist: nil, MaxDeniedPerHost: 0,
		},
		Profile: config.ProfileConfig{
			StatusesLimit: 0, ConnectionsLimit: 0, MaxInterests: 0, CreateStubs: false,
		},
		Match: config.MatchConfig{
			Languages: []string{"en", "de"}, MinScore: testMinScore, TopN: testTopN,
			HighlightMinScore: 0,
		},
		Text:     config.TextConfig{ExtraStopwords: nil, DictDir: ""},
		Telegram: config.TelegramConfig{Token: "test-token", ChatID: "test-chat", AlertOnFailure: false},
	}
}

func testOwner() model.Me {
	return model.Me{
		Type:           model.TypeMe,
		Handle:         "@me@home.example",
		Username:       "me",
		Instance:       "home.example",
		URL:            "https://home.example/@me",
		DisplayName:    "Me",
		Bio:            "My interests",
		Updated:        "2026-02-05T12:00:00Z",
		FollowingCount: 0,
		FollowersCount: 0,
		Keywords: []model.Keyword{
			{Term: "go", Weight: testOwnerWeight},
			{Term: "photography", Weight: testKeywordWeight},
		},
		ContentKeywords: nil,
		ProfileTags:     nil,
		Following:       nil,
		Followers:       nil,
		Boosted:         nil,
		Mentioned:       nil,
		Hashtags:        nil,
	}
}

func testUser() model.User {
	return model.User{
		Type:            model.TypeUser,
		Acct:            testAcct,
		Username:        model.UsernameOf(testAcct),
		Instance:        model.DomainOf(testAcct, ""),
		URL:             model.ProfileURL(testAcct),
		Avatar:          "",
		AvatarFetchedAt: "",
		DisplayName:     "Bob <b>Builder</b>",
		Bio:             "Go and photography",
		Fields:          nil,
		Hashtags:        []string{"go"},
		Keywords:        []model.Keyword{{Term: "go", Weight: testKeywordWeight}},
		ContentKeywords: nil,
		ProfileTags:     nil,
		FollowersCount:  testFollowers,
		FollowingCount:  testFollowing,
		StatusesCount:   testStatuses,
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

func setupStore(t *testing.T, users ...model.User) *storage.Store {
	t.Helper()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	owner := testOwner()
	if err := store.SaveMe(&owner, "# Me\n"); err != nil {
		t.Fatalf("SaveMe failed: %v", err)
	}
	for idx := range users {
		if err := store.SaveUser(&users[idx], "# User\n"); err != nil {
			t.Fatalf("SaveUser failed: %v", err)
		}
	}
	return store
}

func newFakeTelegram(t *testing.T, response string) (*httptest.Server, <-chan capturedRequest) {
	t.Helper()
	requests := make(chan capturedRequest, fakeQueueSize)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body telegramRequest
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode fake Telegram request failed: %v", err)
		}
		requests <- capturedRequest{Path: request.URL.Path, Body: body}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(response))
	}))
	t.Cleanup(server.Close)
	return server, requests
}

func receiveRequest(t *testing.T, requests <-chan capturedRequest) capturedRequest {
	t.Helper()
	select {
	case request := <-requests:
		return request
	default:
		t.Fatal("expected a Telegram request")
		return capturedRequest{
			Path: "",
			Body: telegramRequest{ChatID: "", Text: "", ParseMode: "", DisableWebPagePreview: false},
		}
	}
}

func assertNoRequest(t *testing.T, requests <-chan capturedRequest) {
	t.Helper()
	select {
	case request := <-requests:
		t.Fatalf("unexpected Telegram request: %+v", request)
	default:
	}
}

func newTestScorer(cfg config.Config, store *storage.Store) *matching.Scorer {
	return matching.NewScorerWithClock(cfg, store, testLogger(), fixedNow)
}

func TestSendDailySendsAndRecordsMatch(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := setupStore(t, testUser())
	server, requests := newFakeTelegram(t, `{"ok":true}`)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), server.URL, fixedNow)
	scorer := newTestScorer(cfg, store)

	sent, err := sender.SendDaily(context.Background(), scorer)
	if err != nil {
		t.Fatalf("SendDaily failed: %v", err)
	}
	if !sent {
		t.Fatal("expected SendDaily to report a sent match")
	}
	captured := receiveRequest(t, requests)
	if !strings.Contains(captured.Path, "/bot") || !strings.Contains(captured.Path, "/sendMessage") {
		t.Errorf("unexpected Telegram path: %q", captured.Path)
	}
	if captured.Body.ChatID != cfg.Telegram.ChatID || captured.Body.ParseMode != "HTML" {
		t.Errorf("unexpected Telegram request: %+v", captured.Body)
	}
	if captured.Body.DisableWebPagePreview {
		t.Error("expected web page preview to be enabled for the profile link")
	}
	for _, part := range []string{
		"bob@mas.example", "Bob &lt;b&gt;Builder&lt;/b&gt;", "Score:",
		cfg.Web.BaseURL + "/users/bob@mas.example.html",
	} {
		if !strings.Contains(captured.Body.Text, part) {
			t.Errorf("expected message to contain %q: %q", part, captured.Body.Text)
		}
	}
	// only the link to our own site is sent, not the external profile URL.
	if strings.Contains(captured.Body.Text, "https://mas.example/@bob") {
		t.Errorf("expected no external profile link in message: %q", captured.Body.Text)
	}

	history, err := store.ListMatchHistory()
	if err != nil {
		t.Fatalf("ListMatchHistory failed: %v", err)
	}
	if len(history) != 1 || !history[0].Sent || history[0].Acct != "bob@mas.example" {
		t.Fatalf("unexpected match history: %+v", history)
	}
	if history[0].Date != "2026-02-05" {
		t.Errorf("unexpected match date: %q", history[0].Date)
	}

	sentAgain, err := sender.SendDaily(context.Background(), scorer)
	if err != nil {
		t.Fatalf("second SendDaily failed: %v", err)
	}
	if sentAgain {
		t.Error("expected an already-sent match not to be sent again")
	}
	assertNoRequest(t, requests)
}

func TestSendDailyBelowMinScoreDoesNotCallAPI(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Match.MinScore = testHighMinScore
	store := setupStore(t, testUser())
	server, requests := newFakeTelegram(t, `{"ok":true}`)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), server.URL, fixedNow)

	sent, err := sender.SendDaily(context.Background(), newTestScorer(cfg, store))
	if err != nil {
		t.Fatalf("SendDaily failed: %v", err)
	}
	if sent {
		t.Error("expected a below-threshold match not to be sent")
	}
	assertNoRequest(t, requests)
}

func TestSendDailyRequiresTelegramConfiguration(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Telegram.Token = ""
	store := setupStore(t, testUser())
	server, requests := newFakeTelegram(t, `{"ok":true}`)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), server.URL, fixedNow)

	sent, err := sender.SendDaily(context.Background(), newTestScorer(cfg, store))
	if err == nil || !strings.Contains(err.Error(), "telegram not configured") {
		t.Fatalf("expected telegram configuration error, got sent=%v err=%v", sent, err)
	}
	if sent {
		t.Error("expected no match to be sent without a token")
	}
	assertNoRequest(t, requests)
}

func TestSendDailyReportsTelegramError(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := setupStore(t, testUser())
	server, requests := newFakeTelegram(t, `{"ok":false,"description":"chat not found"}`)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), server.URL, fixedNow)

	sent, err := sender.SendDaily(context.Background(), newTestScorer(cfg, store))
	if err == nil || !strings.Contains(err.Error(), "chat not found") {
		t.Fatalf("expected Telegram API error, got sent=%v err=%v", sent, err)
	}
	if sent {
		t.Error("expected failed Telegram delivery not to report success")
	}
	receiveRequest(t, requests)
	history, err := store.ListMatchHistory()
	if err != nil {
		t.Fatalf("ListMatchHistory failed: %v", err)
	}
	if len(history) != 0 {
		t.Errorf("expected no history after failed delivery: %+v", history)
	}
}

func TestSendAlertPostsPlainTextMessage(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := setupStore(t)
	server, requests := newFakeTelegram(t, `{"ok":true}`)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), server.URL, fixedNow)

	if err := sender.SendAlert(context.Background(), "crawl", errors.New("boom")); err != nil {
		t.Fatalf("SendAlert failed: %v", err)
	}
	captured := receiveRequest(t, requests)
	if captured.Body.ChatID != cfg.Telegram.ChatID {
		t.Errorf("unexpected chat id: %q", captured.Body.ChatID)
	}
	if captured.Body.ParseMode != "" {
		t.Errorf("expected plain text alert without parse mode, got %q", captured.Body.ParseMode)
	}
	if !captured.Body.DisableWebPagePreview {
		t.Error("expected web page preview disabled for alerts")
	}
	for _, part := range []string{"fedimatch crawl failed", "boom"} {
		if !strings.Contains(captured.Body.Text, part) {
			t.Errorf("expected alert to contain %q: %q", part, captured.Body.Text)
		}
	}
}

func TestSendAlertTelegramError(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := setupStore(t)
	server, requests := newFakeTelegram(t, `{"ok":false,"description":"chat not found"}`)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), server.URL, fixedNow)

	err := sender.SendAlert(context.Background(), "run", errors.New("boom"))
	if err == nil || !strings.Contains(err.Error(), "chat not found") {
		t.Fatalf("expected Telegram API error, got %v", err)
	}
	receiveRequest(t, requests)
}

func TestSendAlertNotConfigured(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Telegram.Token = ""
	cfg.Telegram.ChatID = ""
	store := setupStore(t)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), "http://127.0.0.1:1", fixedNow)

	if err := sender.SendAlert(context.Background(), "crawl", errors.New("boom")); err == nil {
		t.Fatal("expected an error when Telegram is not configured")
	}
}

func TestSendAlertTruncatesLongErrors(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := setupStore(t)
	server, requests := newFakeTelegram(t, `{"ok":true}`)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), server.URL, fixedNow)

	longErr := errors.New(strings.Repeat("x", 5000))
	if err := sender.SendAlert(context.Background(), "crawl", longErr); err != nil {
		t.Fatalf("SendAlert failed: %v", err)
	}
	captured := receiveRequest(t, requests)
	if runes := len([]rune(captured.Body.Text)); runes > 4000 {
		t.Errorf("expected alert truncated to 4000 runes, got %d", runes)
	}
}
