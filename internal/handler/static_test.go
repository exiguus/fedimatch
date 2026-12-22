package handler_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/handler"
)

// newStaticMux returns a mux with only the static site handler registered.
func newStaticMux(siteDir string) *http.ServeMux {
	mux := http.NewServeMux()
	handler.RegisterStatic(mux, siteDir)
	return mux
}

func TestStaticServesPlaceholderWithoutSite(t *testing.T) {
	mux := newStaticMux(t.TempDir())
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	mux.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "No static website has been generated yet") {
		t.Errorf("expected placeholder page, got: %s", recorder.Body.String())
	}
}

func TestStaticServesGeneratedSite(t *testing.T) {
	siteDir := t.TempDir()
	index := "<html><body><h1>fedimatch test site</h1></body></html>"
	if err := os.WriteFile(filepath.Join(siteDir, "index.html"), []byte(index), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "style.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatalf("write css: %v", err)
	}
	mux := newStaticMux(siteDir)

	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200 for /, got %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "fedimatch test site") {
		t.Errorf("expected index content, got: %s", recorder.Body.String())
	}

	cssRecorder := httptest.NewRecorder()
	mux.ServeHTTP(cssRecorder, httptest.NewRequest(http.MethodGet, "/style.css", nil))
	if cssRecorder.Code != http.StatusOK {
		t.Fatalf("expected 200 for /style.css, got %d", cssRecorder.Code)
	}
	if !strings.Contains(cssRecorder.Body.String(), "body{}") {
		t.Errorf("expected css content, got: %s", cssRecorder.Body.String())
	}
}

func TestStaticDoesNotServeParentDirectories(t *testing.T) {
	parent := t.TempDir()
	siteDir := filepath.Join(parent, "site")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatalf("mkdir site: %v", err)
	}
	secret := "top secret"
	if err := os.WriteFile(filepath.Join(parent, "secret.txt"), []byte(secret), 0o644); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "index.html"), []byte("site"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	mux := newStaticMux(siteDir)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/../secret.txt", nil))
	if strings.Contains(recorder.Body.String(), secret) {
		t.Errorf("path traversal leaked parent directory content: %s", recorder.Body.String())
	}
}
