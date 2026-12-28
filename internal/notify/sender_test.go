package notify_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/notify"
)

// TestNewSenderNotConfigured covers NewSender, which wires the public
// Telegram API base and the real clock. Both calls return before any HTTP
// request is built, so the default API base is never dialed: SendAlert
// fails on the missing token and SendDaily finds no unsent match in an
// empty store.
func TestNewSenderNotConfigured(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Telegram.Token = ""
	cfg.Telegram.ChatID = ""
	store := setupStore(t)
	sender := notify.NewSender(cfg, store, testLogger())
	if sender == nil {
		t.Fatal("NewSender returned nil")
	}

	domainErr := sender.SendAlert(context.Background(), "crawl", errors.New("boom"))
	if domainErr == nil || !strings.Contains(domainErr.Error(), "telegram not configured") {
		t.Errorf("expected telegram configuration error, got %v", domainErr)
	}

	sent, dailyErr := sender.SendDaily(context.Background(), newTestScorer(cfg, store))
	if dailyErr != nil {
		t.Fatalf("SendDaily failed: %v", dailyErr)
	}
	if sent {
		t.Error("expected no match to be sent from an empty store")
	}
}

// TestSendAlertUnreachableAPI covers the empty telegram response returned
// when the HTTP call itself fails. The server is closed before the request,
// so the dial is refused on the loopback interface and no external host is
// contacted.
func TestSendAlertUnreachableAPI(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := setupStore(t)
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := server.URL
	server.Close()
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), closedURL, fixedNow)

	dialErr := sender.SendAlert(context.Background(), "crawl", errors.New("boom"))
	if dialErr == nil || !strings.Contains(dialErr.Error(), "send telegram request") {
		t.Errorf("expected telegram request error, got %v", dialErr)
	}
}

// TestSendAlertInvalidTokenURL covers the empty telegram response returned
// when the request cannot be built. The control character in the token
// makes the endpoint URL invalid, so the request fails before any dial.
func TestSendAlertInvalidTokenURL(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Telegram.Token = "bad\ntoken"
	store := setupStore(t)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), "http://127.0.0.1:1", fixedNow)

	buildErr := sender.SendAlert(context.Background(), "crawl", errors.New("boom"))
	if buildErr == nil || !strings.Contains(buildErr.Error(), "build telegram request") {
		t.Errorf("expected telegram request build error, got %v", buildErr)
	}
}

// TestSendAlertInvalidJSONResponse covers the empty telegram response
// returned when the response body cannot be decoded.
func TestSendAlertInvalidJSONResponse(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := setupStore(t)
	server, requests := newFakeTelegram(t, "this is not json")
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), server.URL, fixedNow)

	decodeErr := sender.SendAlert(context.Background(), "crawl", errors.New("boom"))
	if decodeErr == nil || !strings.Contains(decodeErr.Error(), "decode telegram response") {
		t.Errorf("expected telegram response decode error, got %v", decodeErr)
	}
	receiveRequest(t, requests)
}

// TestSendAlertTruncatedResponseBody covers the empty telegram response
// returned when reading the response body fails. The handler declares a
// larger Content-Length than it writes, so the server closes the connection
// mid-body and the client read fails with an unexpected EOF.
func TestSendAlertTruncatedResponseBody(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	store := setupStore(t)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Length", "100")
		_, _ = writer.Write([]byte("{}"))
	}))
	t.Cleanup(server.Close)
	sender := notify.NewSenderWithAPI(cfg, store, testLogger(), server.URL, fixedNow)

	readErr := sender.SendAlert(context.Background(), "crawl", errors.New("boom"))
	if readErr == nil || !strings.Contains(readErr.Error(), "read telegram response") {
		t.Errorf("expected telegram response read error, got %v", readErr)
	}
}
