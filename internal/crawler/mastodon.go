package crawler

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/textvec"
)

// Account is a Mastodon API account object.
type Account struct {
	ID             string         `json:"id"`
	Username       string         `json:"username"`
	Acct           string         `json:"acct"`
	URL            string         `json:"url"`
	Avatar         string         `json:"avatar"`
	DisplayName    string         `json:"display_name"`
	Note           string         `json:"note"`
	FollowersCount int            `json:"followers_count"`
	FollowingCount int            `json:"following_count"`
	StatusesCount  int            `json:"statuses_count"`
	Bot            bool           `json:"bot"`
	CreatedAt      string         `json:"created_at"`
	Fields         []AccountField `json:"fields"`
}

// AccountField is a profile metadata field.
type AccountField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Status is a Mastodon API status object (only the fields we need).
type Status struct {
	ID        string    `json:"id"`
	CreatedAt string    `json:"created_at"`
	Content   string    `json:"content"`
	Language  string    `json:"language"`
	Account   Account   `json:"account"`
	Reblog    *Status   `json:"reblog"`
	Mentions  []Mention `json:"mentions"`
	Tags      []Tag     `json:"tags"`
}

// Mention is an account mentioned in a status.
type Mention struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Acct     string `json:"acct"`
	URL      string `json:"url"`
}

// Tag is a hashtag attached to a status.
type Tag struct {
	Name string `json:"name"`
}

// StatusAccounts extracts the accounts a set of statuses interacts with:
// the authors of boosted statuses (reblogs) and the mentioned accounts.
// This is the discovery path for instances whose follow/follower API
// returns nothing (e.g. snac): the data is already inside the fetched
// statuses, so no extra requests are needed. Bare accts are resolved
// against homeDomain, the own account (selfAcct) is skipped and duplicates
// are removed, preserving order; a boosted account wins over a mention of
// the same account. Returns the boosted and mentioned acct lists.
func StatusAccounts(statuses []Status, homeDomain, selfAcct string) ([]string, []string) {
	boosted := make([]string, 0)
	mentioned := make([]string, 0)
	seen := make(map[string]bool)
	add := func(list *[]string, acct string) {
		resolved := model.ResolveAcct(acct, homeDomain)
		if resolved == selfAcct || seen[resolved] {
			return
		}
		seen[resolved] = true
		*list = append(*list, resolved)
	}
	for _, status := range statuses {
		if status.Reblog != nil {
			add(&boosted, status.Reblog.Account.Acct)
		}
		for _, mention := range status.Mentions {
			add(&mentioned, mention.Acct)
		}
	}
	return boosted, mentioned
}

// InstanceInfoV2 is the /api/v2/instance response (subset).
type InstanceInfoV2 struct {
	Domain      string `json:"domain"`
	Title       string `json:"title"`
	Version     string `json:"version"`
	Description string `json:"description"`
}

// InstanceInfoV1 is the /api/v1/instance response (subset).
type InstanceInfoV1 struct {
	URI              string `json:"uri"`
	Title            string `json:"title"`
	ShortDescription string `json:"short_description"`
	Description      string `json:"description"`
	Version          string `json:"version"`
}

// NodeInfoLinks is the /.well-known/nodeinfo response.
type NodeInfoLinks struct {
	Links []NodeInfoLink `json:"links"`
}

// NodeInfoLink is a single nodeinfo link relation.
type NodeInfoLink struct {
	Rel  string `json:"rel"`
	Href string `json:"href"`
}

// NodeInfoDoc is a nodeinfo document (subset).
type NodeInfoDoc struct {
	Software NodeInfoSoftware `json:"software"`
}

// NodeInfoSoftware names the software running an instance.
type NodeInfoSoftware struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// nodeinfo schema relations, newest first.
const (
	queryLimit    = "limit"
	nodeinfoRel21 = "http://nodeinfo.diaspora.software/ns/schema/2.1"
	nodeinfoRel20 = "http://nodeinfo.diaspora.software/ns/schema/2.0"
)

// isMastodonCompatible reports whether the nodeinfo software name implements
// the Mastodon-compatible API endpoints we use.
func isMastodonCompatible(software string) bool {
	switch strings.ToLower(software) {
	case softwareMastodon, "hometown", "pleroma", "akkoma", "gotosocial", "friendica", "mitra", "fedibird":
		return true
	default:
		return false
	}
}

// Mastodon is a minimal Mastodon-compatible API client for one instance.
// All list endpoints are used with a single page only - never paginated.
type Mastodon struct {
	client *Client
	base   string
}

// NewMastodon returns a Mastodon client for the given domain.
func NewMastodon(client *Client, domain string) *Mastodon {
	return &Mastodon{client: client, base: client.Scheme() + "://" + domain}
}

// Base returns the base URL of the instance.
func (m *Mastodon) Base() string {
	return m.base
}

// get performs a GET against the instance API and decodes JSON into target.
func (m *Mastodon) get(ctx context.Context, path string, target any) error {
	return m.client.GetJSON(ctx, m.base+path, target)
}

// getQuery performs a GET with query parameters.
func (m *Mastodon) getQuery(ctx context.Context, path string, params url.Values, target any) error {
	return m.client.GetJSON(ctx, m.base+path+"?"+params.Encode(), target)
}

// InstanceV2 fetches /api/v2/instance.
func (m *Mastodon) InstanceV2(ctx context.Context) (InstanceInfoV2, error) {
	var info InstanceInfoV2
	if err := m.get(ctx, "/api/v2/instance", &info); err != nil {
		return InstanceInfoV2{}, err
	}
	return info, nil
}

// InstanceV1 fetches /api/v1/instance.
func (m *Mastodon) InstanceV1(ctx context.Context) (InstanceInfoV1, error) {
	var info InstanceInfoV1
	if err := m.get(ctx, "/api/v1/instance", &info); err != nil {
		return InstanceInfoV1{}, err
	}
	return info, nil
}

// NodeInfo fetches the nodeinfo document via /.well-known/nodeinfo.
func (m *Mastodon) NodeInfo(ctx context.Context) (NodeInfoDoc, error) {
	var links NodeInfoLinks
	if err := m.get(ctx, "/.well-known/nodeinfo", &links); err != nil {
		return NodeInfoDoc{}, err
	}
	href := pickNodeInfoHref(links.Links)
	if href == "" {
		return NodeInfoDoc{}, errors.New("no supported nodeinfo schema link")
	}
	var info NodeInfoDoc
	if err := m.client.GetJSON(ctx, href, &info); err != nil {
		return NodeInfoDoc{}, err
	}
	return info, nil
}

// pickNodeInfoHref returns the href of the newest supported nodeinfo schema.
func pickNodeInfoHref(links []NodeInfoLink) string {
	for _, rel := range []string{nodeinfoRel21, nodeinfoRel20} {
		for _, link := range links {
			if link.Rel == rel {
				return link.Href
			}
		}
	}
	return ""
}

// Peers fetches /api/v1/instance/peers (single request, no pagination).
func (m *Mastodon) Peers(ctx context.Context) ([]string, error) {
	var peers []string
	if err := m.get(ctx, "/api/v1/instance/peers", &peers); err != nil {
		return nil, err
	}
	return peers, nil
}

// Directory fetches the public profile directory (single page, local users).
func (m *Mastodon) Directory(ctx context.Context, limit int) ([]Account, error) {
	params := url.Values{
		queryLimit: {strconv.Itoa(limit)},
		"order":    {"active"},
		"local":    {"true"},
	}
	var accounts []Account
	if err := m.getQuery(ctx, "/api/v1/directory", params, &accounts); err != nil {
		return nil, err
	}
	return accounts, nil
}

// Lookup resolves a local account by username via /api/v1/accounts/lookup.
func (m *Mastodon) Lookup(ctx context.Context, username string) (Account, error) {
	params := url.Values{"acct": {username}}
	var account Account
	if err := m.getQuery(ctx, "/api/v1/accounts/lookup", params, &account); err != nil {
		return Account{}, err
	}
	return account, nil
}

// Statuses fetches the newest statuses of an account (single page).
func (m *Mastodon) Statuses(ctx context.Context, accountID string, limit int) ([]Status, error) {
	params := url.Values{
		queryLimit:        {strconv.Itoa(limit)},
		"exclude_replies": {"true"},
	}
	var statuses []Status
	path := fmt.Sprintf("/api/v1/accounts/%s/statuses", url.PathEscape(accountID))
	if err := m.getQuery(ctx, path, params, &statuses); err != nil {
		return nil, err
	}
	return statuses, nil
}

// Following fetches the accounts an account follows (single page).
func (m *Mastodon) Following(ctx context.Context, accountID string, limit int) ([]Account, error) {
	return m.accountList(ctx, accountID, "following", limit)
}

// Followers fetches the accounts following an account (single page).
func (m *Mastodon) Followers(ctx context.Context, accountID string, limit int) ([]Account, error) {
	return m.accountList(ctx, accountID, "followers", limit)
}

// accountList fetches a following/followers list (single page).
func (m *Mastodon) accountList(ctx context.Context, accountID, kind string, limit int) ([]Account, error) {
	params := url.Values{queryLimit: {strconv.Itoa(limit)}}
	var accounts []Account
	path := fmt.Sprintf("/api/v1/accounts/%s/%s", url.PathEscape(accountID), kind)
	if err := m.getQuery(ctx, path, params, &accounts); err != nil {
		return nil, err
	}
	return accounts, nil
}

// accountToUser converts an API account into a model.User with all fields
// initialized. The acct is resolved against homeDomain for local accounts.
func accountToUser(account Account, homeDomain string) *model.User {
	acct := model.ResolveAcct(account.Acct, homeDomain)
	profileURL := account.URL
	if profileURL == "" {
		profileURL = model.ProfileURL(acct)
	}
	fields := make([]model.Field, 0, len(account.Fields))
	for _, field := range account.Fields {
		fields = append(fields, model.Field{
			Name:  textvec.StripHTML(field.Name),
			Value: textvec.StripHTML(field.Value),
		})
	}
	return &model.User{
		Type:            model.TypeUser,
		Acct:            acct,
		Username:        account.Username,
		Instance:        model.DomainOf(acct, homeDomain),
		URL:             profileURL,
		Avatar:          "",
		AvatarFetchedAt: "",
		DisplayName:     account.DisplayName,
		Bio:             textvec.StripHTML(ProfileNote(account.Note)),
		Fields:          fields,
		Hashtags:        nil,
		Keywords:        nil,
		ContentKeywords: nil,
		ProfileTags:     nil,
		FollowersCount:  account.FollowersCount,
		FollowingCount:  account.FollowingCount,
		StatusesCount:   account.StatusesCount,
		Bot:             account.Bot,
		CreatedAt:       account.CreatedAt,
		LastStatusAt:    "",
		LastCrawled:     "",
		FirstSeen:       "",
		FirstMatched:    "",
		Stub:            false,
		Source:          model.SourceDirectory,
		Following:       nil,
		Followers:       nil,
		Languages:       nil,
	}
}

// mergeStrings returns the union of two string slices, keeping order and
// capping the result at maxEntries.
func mergeStrings(existing, additional []string) []string {
	seen := make(map[string]bool, len(existing)+len(additional))
	merged := make([]string, 0, len(existing)+len(additional))
	for _, item := range append(append([]string{}, existing...), additional...) {
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		merged = append(merged, item)
		if len(merged) >= maxStoredConnections {
			break
		}
	}
	return merged
}

// Mastodon software name and connection storage cap shared by the API
// client and the crawl runner.
const (
	softwareMastodon     = "mastodon"
	maxStoredConnections = 50
)
