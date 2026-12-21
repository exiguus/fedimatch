package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/exiguus/fedimatch/internal/api"
	"github.com/exiguus/fedimatch/internal/handler"
	"github.com/exiguus/fedimatch/internal/ratelimit"
)

// newTestServer registers the handlers on a fresh mux and returns a test server.
func newTestServer(limiter *ratelimit.Manager) *httptest.Server {
	mux := http.NewServeMux()
	handler.Register(mux, limiter, nil, nil)
	return httptest.NewServer(mux)
}

func TestHealthz(t *testing.T) {
	t.Parallel()
	srv := newTestServer(nil)
	defer srv.Close()

	res, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatalf("get failed: %v", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", res.StatusCode)
	}
	var body map[string]string
	if decErr := json.NewDecoder(res.Body).Decode(&body); decErr != nil {
		t.Fatalf("decode failed: %v", decErr)
	}
	if body["status"] != "ok" {
		t.Fatalf("unexpected body: %v", body)
	}
}

func TestStatus(t *testing.T) {
	t.Parallel()
	srv := newTestServer(nil)
	defer srv.Close()

	res, err := http.Get(srv.URL + "/api/v1/status")
	if err != nil {
		t.Fatalf("get failed: %v", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", res.StatusCode)
	}
	var got api.StatusResponse
	if decErr := json.NewDecoder(res.Body).Decode(&got); decErr != nil {
		t.Fatalf("decode failed: %v", decErr)
	}
	if got.Status != "ok" || got.Service != handler.ServiceName {
		t.Fatalf("unexpected response: %+v", got)
	}
}

func TestStatusMethodNotAllowed(t *testing.T) {
	t.Parallel()
	srv := newTestServer(nil)
	defer srv.Close()

	res, err := http.Post(srv.URL+"/api/v1/status", "application/json", nil)
	if err != nil {
		t.Fatalf("post failed: %v", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected status 405, got %d", res.StatusCode)
	}
}

func TestStatusRateLimited(t *testing.T) {
	t.Parallel()
	// Very low refill rate with burst 1: first request passes, the immediate
	// second one is denied.
	srv := newTestServer(ratelimit.NewManager(0.0001, 1))
	defer srv.Close()

	first, err := http.Get(srv.URL + "/api/v1/status")
	if err != nil {
		t.Fatalf("first get failed: %v", err)
	}
	first.Body.Close()
	if first.StatusCode != http.StatusOK {
		t.Fatalf("expected first status 200, got %d", first.StatusCode)
	}

	second, err := http.Get(srv.URL + "/api/v1/status")
	if err != nil {
		t.Fatalf("second get failed: %v", err)
	}
	defer second.Body.Close()
	if second.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected second status 429, got %d", second.StatusCode)
	}
	if second.Header.Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 429")
	}
}
