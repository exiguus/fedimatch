// Package model defines the data types stored as markdown files with YAML
// frontmatter. All persistent state of fedimatch lives in these structures.
package model

import (
	"strings"
)

// Document types stored in the data directory.
const (
	TypeMe        = "me"
	TypeUser      = "user"
	TypeInstance  = "instance"
	TypeMatch     = "match"
	TypeMatches   = "matches"
	TypeMap       = "map"
	TypeRunStatus = "run_status"
)

// Instance crawl statuses.
const (
	StatusDiscovered   = "discovered"
	StatusOK           = "ok"
	StatusRobotsDenied = "robots_denied"
	StatusRateLimited  = "rate_limited"
	StatusError        = "error"
	StatusUnsupported  = "unsupported"
)

// Link origins describing how two instances are connected.
const (
	ViaPeers      = "peers"
	ViaUserHome   = "user_home"
	ViaConnection = "connection"
	ViaMeList     = "me_list"
	ViaMe         = "me"
	ViaStatus     = "status"
)

// User profile sources.
const (
	SourceDirectory  = "directory"
	SourceConnection = "connection"
	SourceMeList     = "me_list"
	SourceBoost      = "boost"
	SourceMention    = "mention"
)

// Keyword is a single interest term with a normalized weight (0..1).
type Keyword struct {
	Term   string  `json:"term"   yaml:"term"`
	Weight float64 `json:"weight" yaml:"weight"`
}

// Field is a profile metadata field (name/value pair).
type Field struct {
	Name  string `json:"name"  yaml:"name"`
	Value string `json:"value" yaml:"value"`
}

// Link describes a connection from one instance to another instance.
type Link struct {
	Domain string `json:"domain" yaml:"domain"`
	Via    string `json:"via"    yaml:"via"`
	Count  int    `json:"count"  yaml:"count"`
}

// User is a fediverse account profile, stored in users/<acct>.md.
// Interest data is split into two categories (words, hashtags) and two
// sections (profile = self-description, content = toots): Keywords and
// ProfileTags describe the profile section, ContentKeywords and Hashtags
// the content section.
type User struct {
	Type            string    `json:"type"                        yaml:"type"`
	Acct            string    `json:"acct"                        yaml:"acct"`
	Username        string    `json:"username"                    yaml:"username"`
	Instance        string    `json:"instance"                    yaml:"instance"`
	URL             string    `json:"url"                         yaml:"url"`
	Avatar          string    `json:"avatar,omitempty"            yaml:"avatar,omitempty"`
	AvatarFetchedAt string    `json:"avatar_fetched_at,omitempty" yaml:"avatar_fetched_at,omitempty"`
	DisplayName     string    `json:"display_name"                yaml:"display_name"`
	Bio             string    `json:"bio"                         yaml:"bio"`
	Fields          []Field   `json:"fields,omitempty"            yaml:"fields,omitempty"`
	Hashtags        []string  `json:"hashtags,omitempty"          yaml:"hashtags,omitempty"`
	Keywords        []Keyword `json:"keywords,omitempty"          yaml:"keywords,omitempty"`
	ContentKeywords []Keyword `json:"content_keywords,omitempty"  yaml:"content_keywords,omitempty"`
	ProfileTags     []string  `json:"profile_tags,omitempty"      yaml:"profile_tags,omitempty"`
	FollowersCount  int       `json:"followers_count"             yaml:"followers_count"`
	FollowingCount  int       `json:"following_count"             yaml:"following_count"`
	StatusesCount   int       `json:"statuses_count"              yaml:"statuses_count"`
	Bot             bool      `json:"bot"                         yaml:"bot"`
	CreatedAt       string    `json:"created_at,omitempty"        yaml:"created_at,omitempty"`
	LastStatusAt    string    `json:"last_status_at,omitempty"    yaml:"last_status_at,omitempty"`
	LastCrawled     string    `json:"last_crawled,omitempty"      yaml:"last_crawled,omitempty"`
	FirstSeen       string    `json:"first_seen,omitempty"        yaml:"first_seen,omitempty"`
	FirstMatched    string    `json:"first_matched,omitempty"     yaml:"first_matched,omitempty"`
	Stub            bool      `json:"stub,omitempty"              yaml:"stub,omitempty"`
	Source          string    `json:"source,omitempty"            yaml:"source,omitempty"`
	Following       []string  `json:"following,omitempty"         yaml:"following,omitempty"`
	Followers       []string  `json:"followers,omitempty"         yaml:"followers,omitempty"`
	Languages       []string  `json:"languages,omitempty"         yaml:"languages,omitempty"`
}

// Instance is a fediverse instance profile, stored in instances/<domain>.md.
type Instance struct {
	Type             string `json:"type"                       yaml:"type"`
	Domain           string `json:"domain"                     yaml:"domain"`
	URL              string `json:"url"                        yaml:"url"`
	Software         string `json:"software,omitempty"         yaml:"software,omitempty"`
	Version          string `json:"version,omitempty"          yaml:"version,omitempty"`
	Title            string `json:"title,omitempty"            yaml:"title,omitempty"`
	Description      string `json:"description,omitempty"      yaml:"description,omitempty"`
	UsersFound       int    `json:"users_found"                yaml:"users_found"`
	ProfilesCreated  int    `json:"profiles_created"           yaml:"profiles_created"`
	PeersCount       int    `json:"peers_count,omitempty"      yaml:"peers_count,omitempty"`
	LinkedInstances  []Link `json:"linked_instances,omitempty" yaml:"linked_instances,omitempty"`
	FirstSeen        string `json:"first_seen,omitempty"       yaml:"first_seen,omitempty"`
	LastCrawled      string `json:"last_crawled,omitempty"     yaml:"last_crawled,omitempty"`
	CrawlStatus      string `json:"crawl_status"               yaml:"crawl_status"`
	RobotsAllowed    bool   `json:"robots_allowed"             yaml:"robots_allowed"`
	DirectoryEnabled bool   `json:"directory_enabled"          yaml:"directory_enabled"`
	Notes            string `json:"notes,omitempty"            yaml:"notes,omitempty"`
}

// Me is the profile of the account owner, stored in me.md. Like User, the
// interest data is split into categories (words, hashtags) and sections
// (profile = self-description, content = toots including boosts).
type Me struct {
	Type            string    `json:"type"                       yaml:"type"`
	Handle          string    `json:"handle"                     yaml:"handle"`
	Username        string    `json:"username"                   yaml:"username"`
	Instance        string    `json:"instance"                   yaml:"instance"`
	URL             string    `json:"url"                        yaml:"url"`
	DisplayName     string    `json:"display_name"               yaml:"display_name"`
	Bio             string    `json:"bio"                        yaml:"bio"`
	Updated         string    `json:"updated"                    yaml:"updated"`
	FollowingCount  int       `json:"following_count"            yaml:"following_count"`
	FollowersCount  int       `json:"followers_count"            yaml:"followers_count"`
	Keywords        []Keyword `json:"keywords,omitempty"         yaml:"keywords,omitempty"`
	ContentKeywords []Keyword `json:"content_keywords,omitempty" yaml:"content_keywords,omitempty"`
	Following       []string  `json:"following,omitempty"        yaml:"following,omitempty"`
	Followers       []string  `json:"followers,omitempty"        yaml:"followers,omitempty"`
	Boosted         []string  `json:"boosted,omitempty"          yaml:"boosted,omitempty"`
	Mentioned       []string  `json:"mentioned,omitempty"        yaml:"mentioned,omitempty"`
	Hashtags        []string  `json:"hashtags,omitempty"         yaml:"hashtags,omitempty"`
	ProfileTags     []string  `json:"profile_tags,omitempty"     yaml:"profile_tags,omitempty"`
}

// Match category and section names used in Breakdown components.
const (
	CategoryWords    = "words"
	CategoryHashtags = "hashtags"
	SectionProfile   = "profile"
	SectionContent   = "content"
)

// Component is one weighted similarity component of a match breakdown:
// the cosine similarity of one category/section vector pair and the weight
// it carries in the total similarity.
type Component struct {
	Category string  `json:"category" yaml:"category"`
	Section  string  `json:"section"  yaml:"section"`
	Cosine   float64 `json:"cosine"   yaml:"cosine"`
	Weight   float64 `json:"weight"   yaml:"weight"`
}

// Contribution returns the weighted share of this component in the total
// similarity (Cosine * Weight).
func (c Component) Contribution() float64 {
	return c.Cosine * c.Weight
}

// Breakdown is the per-component similarity detail of a match: four
// components (words/hashtags x profile/content) and the total similarity.
type Breakdown struct {
	Components []Component `json:"components,omitempty" yaml:"components,omitempty"`
	Similarity float64     `json:"similarity"           yaml:"similarity"`
}

// CategorySubtotal sums the contributions of all components of one category.
func (b Breakdown) CategorySubtotal(category string) float64 {
	total := 0.0
	for _, component := range b.Components {
		if component.Category == category {
			total += component.Contribution()
		}
	}
	return total
}

// Match is a single sent match record, stored in matches/.
type Match struct {
	Type    string   `json:"type"              yaml:"type"`
	Date    string   `json:"date"              yaml:"date"`
	Acct    string   `json:"acct"              yaml:"acct"`
	Score   float64  `json:"score"             yaml:"score"`
	Sent    bool     `json:"sent"              yaml:"sent"`
	Reasons []string `json:"reasons,omitempty" yaml:"reasons,omitempty"`
}

// RunStatus records the outcome of the last executed command (status.md in
// the data directory) so failed cron runs stay visible after the fact.
type RunStatus struct {
	Type     string `json:"type"     yaml:"type"`
	Command  string `json:"command"  yaml:"command"`
	Started  string `json:"started"  yaml:"started"`
	Finished string `json:"finished" yaml:"finished"`
	OK       bool   `json:"ok"       yaml:"ok"`
	Error    string `json:"error"    yaml:"error"`
}

// HandleError is returned when a handle cannot be parsed.
type HandleError struct {
	Handle string
}

func (e *HandleError) Error() string {
	return "invalid fediverse handle: " + e.Handle + " (expected @user@domain)"
}

// ParseHandle splits "@user@domain" or "user@domain" into user and domain.
func ParseHandle(handle string) (string, string, error) {
	h := strings.TrimSpace(handle)
	h = strings.TrimPrefix(h, "@")
	parts := strings.Split(h, "@")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", &HandleError{Handle: handle}
	}
	return parts[0], parts[1], nil
}

// DomainOf returns the instance domain of an acct ("user@domain").
// Bare usernames are resolved against homeDomain.
func DomainOf(acct, homeDomain string) string {
	if i := strings.LastIndex(acct, "@"); i >= 0 {
		return acct[i+1:]
	}
	return homeDomain
}

// ResolveAcct returns a fully qualified acct ("user@domain"), appending
// homeDomain when the acct is a bare local username.
func ResolveAcct(acct, homeDomain string) string {
	if strings.Contains(acct, "@") {
		return acct
	}
	return acct + "@" + homeDomain
}

// UsernameOf returns the local part of an acct.
func UsernameOf(acct string) string {
	if i := strings.Index(acct, "@"); i >= 0 {
		return acct[:i]
	}
	return acct
}

// ProfileURL returns the conventional profile URL for an acct.
func ProfileURL(acct string) string {
	return "https://" + DomainOf(acct, "") + "/@" + UsernameOf(acct)
}

// TagURL returns the conventional hashtag page URL on an instance
// ("https://instance/tags/tag").
func TagURL(instance, tag string) string {
	return "https://" + instance + "/tags/" + tag
}

// AddLink merges a link to another instance into the instance profile: an
// existing link with the same domain and via has its count incremented,
// otherwise a new link is appended.
func (i *Instance) AddLink(domain, via string) {
	for idx := range i.LinkedInstances {
		if i.LinkedInstances[idx].Domain == domain && i.LinkedInstances[idx].Via == via {
			i.LinkedInstances[idx].Count++
			return
		}
	}
	i.LinkedInstances = append(i.LinkedInstances, Link{Domain: domain, Via: via, Count: 1})
}
