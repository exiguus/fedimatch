package crawler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/exiguus/fedimatch/internal/crawler"
	"github.com/exiguus/fedimatch/internal/model"
)

// Nodeinfo schema relations, newest first (mirrors the unexported constants
// in mastodon.go).
const (
	nodeinfoSchema21 = "http://nodeinfo.diaspora.software/ns/schema/2.1"
	nodeinfoSchema20 = "http://nodeinfo.diaspora.software/ns/schema/2.0"
)

// Lookup fixture counts for the alice account.
const (
	aliceFollowers = 10
	aliceFollowing = 5
	aliceStatuses  = 100
)

// nodeinfoLink describes one advertised nodeinfo schema link.
type nodeinfoLink struct {
	rel  string
	path string
}

// nodeinfoFixture is a fake instance that speaks only nodeinfo: the
// Mastodon instance endpoints answer 404, so crawls fall back to nodeinfo.
type nodeinfoFixture struct {
	server *httptest.Server
	hits21 *atomic.Int32
	hits20 *atomic.Int32
}

// newNodeinfoFixture returns a fake instance advertising the given nodeinfo
// schema links. Each served document names the given software; the version
// string identifies which schema document was fetched.
func newNodeinfoFixture(t *testing.T, links []nodeinfoLink, software string) *nodeinfoFixture {
	t.Helper()
	fixture := &nodeinfoFixture{
		server: nil,
		hits21: &atomic.Int32{},
		hits20: &atomic.Int32{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/robots.txt", func(writer http.ResponseWriter, req *http.Request) {
		_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
	})
	mux.HandleFunc("/api/v2/instance", func(writer http.ResponseWriter, req *http.Request) {
		writer.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/api/v1/instance", func(writer http.ResponseWriter, req *http.Request) {
		writer.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/.well-known/nodeinfo", func(writer http.ResponseWriter, req *http.Request) {
		advertised := make([]map[string]string, 0, len(links))
		for _, link := range links {
			advertised = append(advertised, map[string]string{
				"rel":  link.rel,
				"href": "http://" + req.Host + link.path,
			})
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"links": advertised})
	})
	mux.HandleFunc("/nodeinfo/2.1", func(writer http.ResponseWriter, req *http.Request) {
		fixture.hits21.Add(1)
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"software": map[string]string{"name": software, "version": "2.1-document"},
		})
	})
	mux.HandleFunc("/nodeinfo/2.0", func(writer http.ResponseWriter, req *http.Request) {
		fixture.hits20.Add(1)
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"software": map[string]string{"name": software, "version": "2.0-document"},
		})
	})
	mux.HandleFunc("/api/v1/instance/peers", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode([]string{})
	})
	mux.HandleFunc("/api/v1/directory", func(writer http.ResponseWriter, req *http.Request) {
		_ = json.NewEncoder(writer).Encode([]any{})
	})
	fixture.server = httptest.NewServer(mux)
	t.Cleanup(fixture.server.Close)
	return fixture
}

func TestNodeInfoHrefSelection(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		links       []nodeinfoLink
		wantVersion string
		wantErr     string
		wantHits21  int32
		wantHits20  int32
	}{
		{
			name: "newest schema wins even when listed last",
			links: []nodeinfoLink{
				{rel: nodeinfoSchema20, path: "/nodeinfo/2.0"},
				{rel: nodeinfoSchema21, path: "/nodeinfo/2.1"},
			},
			wantVersion: "2.1-document",
			wantErr:     "",
			wantHits21:  1,
			wantHits20:  0,
		},
		{
			name: "falls back to schema 2.0",
			links: []nodeinfoLink{
				{rel: nodeinfoSchema20, path: "/nodeinfo/2.0"},
			},
			wantVersion: "2.0-document",
			wantErr:     "",
			wantHits21:  0,
			wantHits20:  1,
		},
		{
			name: "no supported schema link",
			links: []nodeinfoLink{
				{rel: "http://nodeinfo.diaspora.software/ns/schema/1.0", path: "/nodeinfo/1.0"},
			},
			wantVersion: "",
			wantErr:     "no supported nodeinfo schema link",
			wantHits21:  0,
			wantHits20:  0,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			fixture := newNodeinfoFixture(t, test.links, "mastodon")
			client := newTestClient(t, nil)
			mastodon := crawler.NewMastodon(client, strings.TrimPrefix(fixture.server.URL, "http://"))
			doc, err := mastodon.NodeInfo(context.Background())
			if fixture.hits21.Load() != test.wantHits21 || fixture.hits20.Load() != test.wantHits20 {
				t.Errorf("expected document hits 2.1=%d 2.0=%d, got 2.1=%d 2.0=%d",
					test.wantHits21, test.wantHits20, fixture.hits21.Load(), fixture.hits20.Load())
			}
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("expected an error containing %q, got %v", test.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("NodeInfo failed: %v", err)
			}
			if doc.Software.Version != test.wantVersion {
				t.Errorf("expected document version %q, got %q", test.wantVersion, doc.Software.Version)
			}
		})
	}
}

// nodeinfoLinks21 returns the link list advertising only the newest
// nodeinfo schema.
func nodeinfoLinks21() []nodeinfoLink {
	return []nodeinfoLink{{rel: nodeinfoSchema21, path: "/nodeinfo/2.1"}}
}

func TestCrawlNodeInfoCompatibleSoftware(t *testing.T) {
	t.Parallel()
	// Instances whose instance endpoints fail but whose nodeinfo document
	// names a Mastodon-compatible software are crawled via the nodeinfo
	// fallback.
	tests := []struct {
		name     string
		software string
	}{
		{name: "mastodon", software: "mastodon"},
		{name: "pleroma case insensitive", software: "Pleroma"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			fixture := newNodeinfoFixture(t, nodeinfoLinks21(), test.software)
			report, store, domain := crawlAgainst(t, fixture.server, nil)
			inst, _, lerr := store.LoadInstance(domain)
			if lerr != nil || inst == nil {
				t.Fatalf("LoadInstance failed: %v", lerr)
			}
			if report.InstancesVisited != 1 {
				t.Errorf("expected the instance to be crawled, got %+v", report)
			}
			if inst.CrawlStatus != model.StatusOK {
				t.Errorf("expected status ok, got %q", inst.CrawlStatus)
			}
			if inst.Software != test.software {
				t.Errorf("expected software %q recorded, got %q", test.software, inst.Software)
			}
		})
	}
}

func TestCrawlNodeInfoUnsupportedSoftware(t *testing.T) {
	t.Parallel()
	// A nodeinfo software name outside the compatible set marks the
	// instance as unsupported and skips it gently.
	fixture := newNodeinfoFixture(t, nodeinfoLinks21(), "writefreely")
	report, store, domain := crawlAgainst(t, fixture.server, nil)
	if report.InstancesSkipped != 1 || report.InstancesVisited != 0 {
		t.Errorf("expected the instance to be skipped, got %+v", report)
	}
	inst, _, lerr := store.LoadInstance(domain)
	if lerr != nil || inst == nil {
		t.Fatalf("LoadInstance failed: %v", lerr)
	}
	if inst.CrawlStatus != model.StatusUnsupported {
		t.Errorf("expected status unsupported, got %q", inst.CrawlStatus)
	}
	if !strings.Contains(inst.Notes, "no Mastodon-compatible API") {
		t.Errorf("expected an unsupported note, got %q", inst.Notes)
	}
}

func TestMastodonLookup(t *testing.T) {
	t.Parallel()
	var lookedUpAcct atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/robots.txt":
			_, _ = writer.Write([]byte("User-agent: *\nAllow: /\n"))
		case "/api/v1/accounts/lookup":
			lookedUpAcct.Store(req.URL.Query().Get("acct"))
			if req.URL.Query().Get("acct") != "alice" {
				writer.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"id":              "1",
				"username":        "alice",
				"acct":            "alice",
				"url":             "https://test.example/@alice",
				"avatar":          "",
				"display_name":    "Alice",
				"note":            "<p>go and photography</p>",
				"followers_count": aliceFollowers,
				"following_count": aliceFollowing,
				"statuses_count":  aliceStatuses,
				"bot":             false,
				"created_at":      "2020-01-01T00:00:00Z",
				"fields":          []map[string]string{{"name": "Pronouns", "value": "she/her"}},
			})
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := newTestClient(t, nil)
	mastodon := crawler.NewMastodon(client, strings.TrimPrefix(server.URL, "http://"))

	account, err := mastodon.Lookup(context.Background(), "alice")
	if err != nil {
		t.Fatalf("Lookup failed: %v", err)
	}
	if got := lookedUpAcct.Load(); got != "alice" {
		t.Errorf("expected the acct query parameter alice, got %v", got)
	}
	if account.ID != "1" || account.Username != "alice" || account.Acct != "alice" {
		t.Errorf("unexpected account identity: %+v", account)
	}
	if account.DisplayName != "Alice" || account.URL != "https://test.example/@alice" {
		t.Errorf("unexpected account profile: %+v", account)
	}
	if account.FollowersCount != aliceFollowers ||
		account.FollowingCount != aliceFollowing ||
		account.StatusesCount != aliceStatuses {
		t.Errorf("unexpected account counts: %+v", account)
	}
	if account.Bot {
		t.Errorf("expected a human account: %+v", account)
	}
	if len(account.Fields) != 1 ||
		account.Fields[0].Name != "Pronouns" ||
		account.Fields[0].Value != "she/her" {
		t.Errorf("unexpected account metadata fields: %+v", account.Fields)
	}

	// An unknown account answers 404: Lookup must return the status error.
	_, lookupErr := mastodon.Lookup(context.Background(), "nobody")
	var statusErr *crawler.HTTPStatusError
	if !errors.As(lookupErr, &statusErr) {
		t.Fatalf("expected an HTTPStatusError for an unknown account, got %v", lookupErr)
	}
	if statusErr.Status != http.StatusNotFound {
		t.Errorf("expected status 404, got %d", statusErr.Status)
	}
}
