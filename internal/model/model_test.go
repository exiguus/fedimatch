package model_test

import (
	"testing"

	"github.com/exiguus/fedimatch/internal/model"
)

func TestParseHandle(t *testing.T) {
	t.Parallel()
	user, domain, err := model.ParseHandle("@alice@example.social")
	if err != nil {
		t.Fatalf("ParseHandle failed: %v", err)
	}
	if user != "alice" || domain != "example.social" {
		t.Fatalf("expected alice/example.social, got %s/%s", user, domain)
	}

	if _, _, perr := model.ParseHandle("alice"); perr == nil {
		t.Fatalf("expected error for handle without domain")
	}
	if _, _, qerr := model.ParseHandle("@a@b@c"); qerr == nil {
		t.Fatalf("expected error for handle with too many parts")
	}
}

func TestAcctHelpers(t *testing.T) {
	t.Parallel()
	if got := model.ResolveAcct("alice", "example.social"); got != "alice@example.social" {
		t.Errorf("ResolveAcct bare: got %q", got)
	}
	if got := model.ResolveAcct("bob@other.example", "example.social"); got != "bob@other.example" {
		t.Errorf("ResolveAcct full: got %q", got)
	}
	if got := model.DomainOf("bob@other.example", "example.social"); got != "other.example" {
		t.Errorf("DomainOf: got %q", got)
	}
	if got := model.DomainOf("alice", "example.social"); got != "example.social" {
		t.Errorf("DomainOf bare: got %q", got)
	}
	if got := model.UsernameOf("bob@other.example"); got != "bob" {
		t.Errorf("UsernameOf: got %q", got)
	}
	if got := model.ProfileURL("bob@other.example"); got != "https://other.example/@bob" {
		t.Errorf("ProfileURL: got %q", got)
	}
}

func TestAddLink(t *testing.T) {
	t.Parallel()
	inst := &model.Instance{
		Type:             model.TypeInstance,
		Domain:           "example.social",
		URL:              "https://example.social",
		Software:         "",
		Version:          "",
		Title:            "",
		Description:      "",
		UsersFound:       0,
		ProfilesCreated:  0,
		PeersCount:       0,
		LinkedInstances:  nil,
		FirstSeen:        "",
		LastCrawled:      "",
		CrawlStatus:      model.StatusDiscovered,
		RobotsAllowed:    false,
		DirectoryEnabled: false,
		Notes:            "",
	}
	inst.AddLink("mas.example", model.ViaPeers)
	inst.AddLink("mas.example", model.ViaPeers)
	inst.AddLink("mas.example", model.ViaConnection)

	if len(inst.LinkedInstances) != 2 {
		t.Fatalf("expected 2 links, got %d", len(inst.LinkedInstances))
	}
	if inst.LinkedInstances[0].Count != 2 {
		t.Errorf("expected count 2 for merged peers link, got %d", inst.LinkedInstances[0].Count)
	}
	if inst.LinkedInstances[1].Via != model.ViaConnection {
		t.Errorf("expected second link via connection, got %q", inst.LinkedInstances[1].Via)
	}
}
