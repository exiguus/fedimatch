// Package maps generates the markdown fediverse instance and user maps.
package maps

import (
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
)

const (
	maxUserMapEdges     = 30
	maxInstanceMapEdges = 80
	kindInstances       = "instances"
	kindUsers           = "users"
	emptyNodeID         = "_"
)

// frontmatter is the YAML frontmatter shared by all generated maps. Name is
// empty for the main maps and holds the instance domain or user acct for
// the per-entity sub-maps.
type frontmatter struct {
	Type      string `json:"type"           yaml:"type"`
	Kind      string `json:"kind"           yaml:"kind"`
	Generated string `json:"generated"      yaml:"generated"`
	Name      string `json:"name,omitempty" yaml:"name,omitempty"`
}

// Generate writes both fediverse maps using the current time. blacklisted
// (may be nil) excludes domains and their users from all maps. The instance
// map only contains instances that answered with HTTP 200 (possibly after
// a redirect), and chart edges only connect such instances.
func Generate(store *storage.Store, logger *slog.Logger, blacklisted func(string) bool) error {
	return GenerateWithClock(store, logger, time.Now, blacklisted)
}

// GenerateWithClock writes both fediverse maps using the supplied clock.
func GenerateWithClock(
	store *storage.Store,
	logger *slog.Logger,
	now func() time.Time,
	blacklisted func(string) bool,
) error {
	instances, err := store.ListInstances()
	if err != nil {
		return fmt.Errorf("list instances: %w", err)
	}
	users, err := store.ListUsers()
	if err != nil {
		return fmt.Errorf("list users: %w", err)
	}
	instances = filterInstances(instances, blacklisted)
	users = filterUsers(users, blacklisted)
	reachable := make(map[string]bool, len(instances))
	for _, instance := range instances {
		reachable[instance.Domain] = true
	}
	sort.Slice(instances, func(first, second int) bool {
		return instances[first].Domain < instances[second].Domain
	})
	sort.Slice(users, func(first, second int) bool {
		return users[first].Acct < users[second].Acct
	})
	generated := now().UTC().Format(time.RFC3339)
	if werr := writeInstanceMap(store, instances, generated, blacklisted, reachable); werr != nil {
		return fmt.Errorf("generate instance map: %w", werr)
	}
	if werr := writeUserMap(store, users, generated, blacklisted); werr != nil {
		return fmt.Errorf("generate user map: %w", werr)
	}
	if logger != nil {
		logger.Info("generated fediverse maps", "instances", len(instances), "users", len(users))
	}
	return nil
}

// filterInstances drops instances from the map that never answered with
// HTTP 200 (possibly after a redirect) or that are blacklisted.
func filterInstances(instances []*model.Instance, blacklisted func(string) bool) []*model.Instance {
	kept := make([]*model.Instance, 0, len(instances))
	for _, instance := range instances {
		if instance.CrawlStatus != model.StatusOK {
			continue
		}
		if blacklisted != nil && blacklisted(instance.Domain) {
			continue
		}
		kept = append(kept, instance)
	}
	return kept
}

// filterUsers drops users whose home instance is blacklisted from the map.
func filterUsers(users []*model.User, blacklisted func(string) bool) []*model.User {
	if blacklisted == nil {
		return users
	}
	kept := make([]*model.User, 0, len(users))
	for _, user := range users {
		if !blacklisted(user.Instance) {
			kept = append(kept, user)
		}
	}
	return kept
}

// writeInstanceMap writes the main instance map (overview links) and one
// sub-map file per instance, named after the instance domain, each holding
// that instance's small mermaid chart. Stale sub-map files from earlier
// runs are removed.
func writeInstanceMap(
	store *storage.Store,
	instances []*model.Instance,
	generated string,
	blacklisted func(string) bool,
	reachable map[string]bool,
) error {
	doc := frontmatter{Type: model.TypeMap, Kind: kindInstances, Generated: generated, Name: ""}
	if err := store.WriteMarkdown(store.MapInstancesPath(), doc, buildInstanceBody(instances)); err != nil {
		return fmt.Errorf("write instance map: %w", err)
	}
	current := make(map[string]bool, len(instances))
	for _, instance := range instances {
		name := storage.SanitizeName(instance.Domain)
		current[name] = true
		subDoc := frontmatter{Type: model.TypeMap, Kind: kindInstances, Generated: generated, Name: instance.Domain}
		if err := store.WriteMarkdown(store.MapSubPath(name), subDoc,
			buildInstanceSubMapBody(instance, blacklisted, reachable)); err != nil {
			return fmt.Errorf("write instance sub-map %s: %w", instance.Domain, err)
		}
	}
	return removeStaleSubMaps(store, current, false)
}

// removeStaleSubMaps deletes sub-map files of one kind that are no longer
// generated. Instance sub-map names are plain domains, user sub-map names
// contain an @ (user@domain); userMaps selects which kind to clean.
func removeStaleSubMaps(store *storage.Store, current map[string]bool, userMaps bool) error {
	names, err := store.ListMapSubNames()
	if err != nil {
		return fmt.Errorf("list sub-maps: %w", err)
	}
	for _, name := range names {
		if strings.Contains(name, "@") != userMaps {
			continue
		}
		if current[name] {
			continue
		}
		if rerr := os.Remove(store.MapSubPath(name)); rerr != nil {
			return fmt.Errorf("remove stale sub-map %s: %w", name, rerr)
		}
	}
	return nil
}

// buildInstanceBody renders the main instance map: one overview link per
// instance, named after the instance. The graphs live in the sub-map files,
// the browsable instance list on the instances page.
func buildInstanceBody(instances []*model.Instance) string {
	var body strings.Builder
	body.WriteString("# Fediverse instance map\n\n")
	if len(instances) > 0 {
		body.WriteString("One map per instance, named after the instance:\n\n")
		for _, instance := range instances {
			fmt.Fprintf(&body, "- [%s](%s)\n",
				instance.Domain, storage.MapSubName(storage.SanitizeName(instance.Domain)))
		}
		body.WriteString("\n")
	}
	return body.String()
}

// buildInstanceSubMapBody renders one instance sub-map: a mermaid chart
// with the instance and its links to other reachable instances (blacklisted
// and never-crawled targets excluded).
func buildInstanceSubMapBody(
	instance *model.Instance,
	blacklisted func(string) bool,
	reachable map[string]bool,
) string {
	var body strings.Builder
	fmt.Fprintf(&body, "# Instance map — %s\n\n", instance.Domain)
	body.WriteString("```mermaid\nflowchart LR\n")
	seen := make(map[string]bool)
	writeMermaidNode(&body, instance.Domain, seen)
	edgeCount := 0
	for _, link := range instance.LinkedInstances {
		if edgeCount >= maxInstanceMapEdges {
			break
		}
		if blacklisted != nil && blacklisted(link.Domain) {
			continue
		}
		if !reachable[link.Domain] {
			continue
		}
		writeMermaidNode(&body, link.Domain, seen)
		fmt.Fprintf(&body, "    %s -->|%s| %s\n",
			mermaidNodeID(instance.Domain), link.Via, mermaidNodeID(link.Domain))
		edgeCount++
	}
	body.WriteString("```\n")
	return body.String()
}

// writeUserMap writes the main user map (overview links) and one sub-map
// file per connected user, named after the user acct, each holding that
// user's small mermaid follow chart. Stale sub-map files from earlier runs
// are removed.
func writeUserMap(
	store *storage.Store,
	users []*model.User,
	generated string,
	blacklisted func(string) bool,
) error {
	connected := connectedUsers(users)
	doc := frontmatter{Type: model.TypeMap, Kind: kindUsers, Generated: generated, Name: ""}
	if err := store.WriteMarkdown(store.MapUsersPath(), doc, buildUserBody(connected)); err != nil {
		return fmt.Errorf("write user map: %w", err)
	}
	current := make(map[string]bool, len(connected))
	for _, user := range connected {
		name := storage.SanitizeName(user.Acct)
		current[name] = true
		subDoc := frontmatter{Type: model.TypeMap, Kind: kindUsers, Generated: generated, Name: user.Acct}
		if err := store.WriteMarkdown(store.MapSubPath(name), subDoc,
			buildUserSubMapBody(user, blacklisted)); err != nil {
			return fmt.Errorf("write user sub-map %s: %w", user.Acct, err)
		}
	}
	return removeStaleSubMaps(store, current, true)
}

// buildUserBody renders the main user map: one overview link per connected
// user, named after the user. The graphs live in the sub-map files, the
// browsable user list on the users page.
func buildUserBody(users []*model.User) string {
	var body strings.Builder
	body.WriteString("# Fediverse user map\n\n")
	if len(users) > 0 {
		body.WriteString("One map per connected user, named after the user:\n\n")
		for _, user := range users {
			// Accts stay in code spans: as plain text the markdown renderer
			// would turn them into mailto: links.
			fmt.Fprintf(&body, "- [`%s`](%s)\n",
				user.Acct, storage.MapSubName(storage.SanitizeName(user.Acct)))
		}
		body.WriteString("\n")
	}
	return body.String()
}

// buildUserSubMapBody renders one user sub-map: a mermaid chart with the
// follow edges of a single connected user. Blacklisted targets are excluded
// and only nodes that take part in a drawn edge are declared, so the chart
// stays compact and the layout does not flatten out.
func buildUserSubMapBody(user *model.User, blacklisted func(string) bool) string {
	type followEdge struct{ from, to string }
	var edges []followEdge
	seen := make(map[string]bool)
	var nodes []string
	for _, target := range user.Following {
		if len(edges) >= maxUserMapEdges {
			break
		}
		if blacklisted != nil && blacklisted(model.DomainOf(target, "")) {
			continue
		}
		for _, acct := range []string{user.Acct, target} {
			if !seen[acct] {
				seen[acct] = true
				nodes = append(nodes, acct)
			}
		}
		edges = append(edges, followEdge{from: user.Acct, to: target})
	}
	var body strings.Builder
	fmt.Fprintf(&body, "# User map — `%s`\n\n", user.Acct)
	body.WriteString("```mermaid\nflowchart LR\n")
	declared := make(map[string]bool)
	for _, acct := range nodes {
		writeMermaidNode(&body, acct, declared)
	}
	for _, edge := range edges {
		fmt.Fprintf(&body, "    %s -->|follows| %s\n",
			mermaidNodeID(edge.from), mermaidNodeID(edge.to))
	}
	body.WriteString("```\n")
	return body.String()
}

// connectedUsers returns all users with known follows or followers; they
// are the nodes of the user map graphs.
func connectedUsers(users []*model.User) []*model.User {
	selected := make([]*model.User, 0, len(users))
	for _, user := range users {
		if len(user.Following) == 0 && len(user.Followers) == 0 {
			continue
		}
		selected = append(selected, user)
	}
	return selected
}

func writeMermaidNode(body *strings.Builder, label string, seen map[string]bool) {
	nodeID := mermaidNodeID(label)
	if seen[nodeID] {
		return
	}
	seen[nodeID] = true
	fmt.Fprintf(body, "    %s[\"%s\"]\n", nodeID, label)
}

func mermaidNodeID(value string) string {
	var builder strings.Builder
	for _, char := range value {
		switch {
		case char >= 'a' && char <= 'z',
			char >= 'A' && char <= 'Z',
			char >= '0' && char <= '9':
			builder.WriteRune(char)
		default:
			builder.WriteRune('_')
		}
	}
	if builder.Len() == 0 {
		return emptyNodeID
	}
	return builder.String()
}
