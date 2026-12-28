package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
)

// download fetches url, verifies the SHA256 checksum, and returns the raw
// bytes. A checksum mismatch aborts with a message pointing at the pinned
// checksum that needs deliberate review.
func download(url, wantSHA string) []byte {
	resp, err := http.Get(url) //nolint:gosec,noctx // build-time tool, pinned URL.
	must(err)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		must(fmt.Errorf("GET %s: %s", url, resp.Status))
	}
	data, err := io.ReadAll(resp.Body)
	must(err)
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	if got != wantSHA {
		msg := "checksum mismatch for %s:\n  want %s\n  got  %s\n" +
			"  review the upstream change, then update the pinned checksum in cmd/dict-gen"
		must(fmt.Errorf(msg, url, wantSHA, got))
	}
	fmt.Fprintf(os.Stderr, "downloaded %s (%d bytes, sha256 %.16s)\n", url, len(data), got)
	return data
}

// writeFile writes data to path with the standard generated-file
// permissions.
func writeFile(path string, data []byte) {
	must(os.WriteFile(path, data, filePermissions))
}
