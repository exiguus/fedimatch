package cli_test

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

	"github.com/exiguus/fedimatch/internal/cli"
	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/notify"
	"github.com/exiguus/fedimatch/internal/storage"
)

const fakeQueueSize = 8

// testConfig returns a full config literal (exhaustruct) with Telegram
// alerting enabled and test credentials.
func testConfig() config.Config {
	return config.Config{
		Handle:  "",
		DataDir: "",
		Web: config.WebConfig{
			Port: "", RateLimitRPS: 0, RateLimitBurst: 0, BaseURL: "", TrustedProxies: nil,
		},
		Crawl: config.CrawlConfig{
			MaxInstancesPerRun: 0, MaxUsersPerInstance: 0, Delay: 0, Jitter: 0,
			BetweenInstances: 0, RequestBudget: 0, RecrawlInterval: 0, CacheTTL: 0,
			MaxDeniedPerHost: 0, StubTTL: 0, MaxConcurrentInstances: 0,
			NetworkRetries: 0, RetryBackoff: 0,
			StatusesPerUser: 0, ConnectionsPerUser: 0, MaxStoredPeers: 0,
			SkipBots: false, FetchConnections: false, Timeout: 0, UserAgent: "",
			OwnDomain: "", IgnoreRobotsOwnInstance: false, InstanceBlacklist: nil,
		},
		Profile: config.ProfileConfig{
			StatusesLimit: 0, ConnectionsLimit: 0, MaxInterests: 0, CreateStubs: false,
		},
		Match: config.MatchConfig{
			Languages: nil, MinScore: 0, TopN: 0, HighlightMinScore: 0,
		},
		Text: config.TextConfig{ExtraStopwords: nil, DictDir: ""},
		Telegram: config.TelegramConfig{
			Token: "test-token", ChatID: "test-chat", AlertOnFailure: true,
		},
	}
}

func fixedNow() time.Time {
	return time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC)
}

func testLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

// capturedMessage mirrors the JSON body sent to the fake Bot API.
type capturedMessage struct {
	ChatID string `json:"chat_id"`
	Text   string `json:"text"`
}

// newFakeTelegram returns a fake Bot API server that answers ok and captures
// every sendMessage body.
func newFakeTelegram(t *testing.T) (*httptest.Server, <-chan capturedMessage) {
	t.Helper()
	messages := make(chan capturedMessage, fakeQueueSize)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body capturedMessage
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode fake Telegram request failed: %v", err)
		}
		messages <- body
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(server.Close)
	return server, messages
}

func receiveMessage(t *testing.T, messages <-chan capturedMessage) capturedMessage {
	t.Helper()
	select {
	case msg := <-messages:
		return msg
	default:
		t.Fatal("expected a Telegram message")
		return capturedMessage{ChatID: "", Text: ""}
	}
}

func assertNoMessage(t *testing.T, messages <-chan capturedMessage) {
	t.Helper()
	select {
	case msg := <-messages:
		t.Errorf("expected no Telegram message, got %+v", msg)
	default:
	}
}

func TestFinishCommandSuccessWritesStatus(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	server, messages := newFakeTelegram(t)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), server.URL, fixedNow)

	result := cli.CommandResult{Command: "crawl", Err: nil, Started: fixedNow()}
	code := cli.FinishCommandForTest(context.Background(), cfg, store, testLogger(), result, sender, fixedNow)
	if code != 0 {
		t.Errorf("expected exit code 0, got %d", code)
	}
	status, _, err := store.LoadRunStatus()
	if err != nil || status == nil {
		t.Fatalf("expected status file, got %+v err %v", status, err)
	}
	if !status.OK || status.Command != "crawl" || status.Error != "" {
		t.Errorf("unexpected status: %+v", status)
	}
	if status.Started != "2026-02-05T12:00:00Z" || status.Finished != "2026-02-05T12:00:00Z" {
		t.Errorf("unexpected timestamps: %+v", status)
	}
	assertNoMessage(t, messages)
}

func TestFinishCommandFailureWritesStatusAndAlerts(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	server, messages := newFakeTelegram(t)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), server.URL, fixedNow)

	result := cli.CommandResult{
		Command: "run",
		Err:     errors.New("pipeline step crawl: boom"),
		Started: fixedNow(),
	}
	code := cli.FinishCommandForTest(context.Background(), cfg, store, testLogger(), result, sender, fixedNow)
	if code != 1 {
		t.Errorf("expected exit code 1, got %d", code)
	}
	status, _, err := store.LoadRunStatus()
	if err != nil || status == nil {
		t.Fatalf("expected status file, got %+v err %v", status, err)
	}
	if status.OK || !strings.Contains(status.Error, "boom") {
		t.Errorf("unexpected status: %+v", status)
	}
	msg := receiveMessage(t, messages)
	if !strings.Contains(msg.Text, "fedimatch run failed") || !strings.Contains(msg.Text, "boom") {
		t.Errorf("unexpected alert text: %q", msg.Text)
	}
	if msg.ChatID != "test-chat" {
		t.Errorf("unexpected chat id: %q", msg.ChatID)
	}
}

func TestFinishCommandFailureAlertDisabled(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Telegram.AlertOnFailure = false
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	server, messages := newFakeTelegram(t)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), server.URL, fixedNow)

	result := cli.CommandResult{Command: "crawl", Err: errors.New("boom"), Started: fixedNow()}
	code := cli.FinishCommandForTest(context.Background(), cfg, store, testLogger(), result, sender, fixedNow)
	if code != 1 {
		t.Errorf("expected exit code 1, got %d", code)
	}
	assertNoMessage(t, messages)
	// The status file is still written.
	if status, _, err := store.LoadRunStatus(); err != nil || status == nil || status.OK {
		t.Errorf("expected failed status file, got %+v err %v", status, err)
	}
}

func TestFinishCommandFailureWithoutTelegram(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Telegram.Token = ""
	cfg.Telegram.ChatID = ""
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	// Nothing listens on this address: the alert must not even be attempted.
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), "http://127.0.0.1:1", fixedNow)

	result := cli.CommandResult{Command: "crawl", Err: errors.New("boom"), Started: fixedNow()}
	code := cli.FinishCommandForTest(context.Background(), cfg, store, testLogger(), result, sender, fixedNow)
	if code != 1 {
		t.Errorf("expected exit code 1, got %d", code)
	}
}

func TestFinishCommandUsageErrorSkipsStatusAndAlert(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := storage.NewWithClock(t.TempDir(), fixedNow)
	server, messages := newFakeTelegram(t)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), server.URL, fixedNow)

	result := cli.CommandResult{
		Command: "nope",
		Err:     &cli.UnknownCommandError{Command: "nope"},
		Started: fixedNow(),
	}
	code := cli.FinishCommandForTest(context.Background(), cfg, store, testLogger(), result, sender, fixedNow)
	if code != 2 {
		t.Errorf("expected exit code 2, got %d", code)
	}
	if status, _, err := store.LoadRunStatus(); err != nil || status != nil {
		t.Errorf("expected no status file for usage errors, got %+v err %v", status, err)
	}
	assertNoMessage(t, messages)
}
