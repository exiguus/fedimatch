package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestDownloadHappyPath covers the success path only: download calls must,
// which terminates the process on checksum mismatches and HTTP errors, so
// those paths cannot be tested in-process.
func TestDownloadHappyPath(t *testing.T) {
	t.Parallel()
	content := []byte("word one\nword two\n")
	sum := sha256.Sum256(content)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, werr := w.Write(content); werr != nil {
			t.Errorf("write response: %v", werr)
		}
	}))
	defer server.Close()

	got := download(server.URL, hex.EncodeToString(sum[:]))
	if !bytes.Equal(got, content) {
		t.Errorf("download = %q, want %q", got, content)
	}
}
