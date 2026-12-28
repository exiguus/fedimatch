package sitegen

import (
	"html/template"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
)

// pageBase is embedded in every page data struct: the shared header needs
// the title, the relative root prefix and the generation timestamp.
// OGTitle, OGImage and OGURL feed the OpenGraph meta tags that link
// previews (e.g. Telegram) read; they stay empty except on user profiles.
// Generator feeds the meta generator tag and comes from internal/version.
type pageBase struct {
	Title     string
	Root      string
	Generated string
	Generator string
	OGTitle   string
	OGImage   string
	OGURL     string
}

// mapFrontmatter mirrors the frontmatter of the generated map files.
type mapFrontmatter struct {
	Type      string `json:"type"      yaml:"type"`
	Kind      string `json:"kind"      yaml:"kind"`
	Generated string `json:"generated" yaml:"generated"`
}

// componentRow is one weighted similarity component (category x section)
// in the matches detail table.
type componentRow struct {
	Category     string
	Section      string
	Cosine       float64
	Weight       float64
	Contribution float64
}

// scoreRow is a user with its match score, used in ranking tables. The
// similarity fields carry the 2x2 breakdown (categories words/hashtags,
// sections profile/content) when a breakdown is available. Date is the
// candidate's first-matched date (when it was first scored as a match
// candidate); empty when the user was never stamped.
type scoreRow struct {
	Acct       string
	Name       string
	File       string
	Instance   string
	URL        string
	Date       string
	Score      float64
	HasScore   bool
	Similarity float64
	Words      float64
	Tags       float64
	Components []componentRow
}

// userRow is a user in the list and instance pages.
type userRow struct {
	Acct         string
	Name         string
	File         string
	Instance     string
	InstanceFile string
	URL          string
	Score        float64
	HasScore     bool
	Highlight    bool
	Stub         bool
	Bot          bool
	Keywords     []string
	Tags         []tagLink
}

// connectionRow is one entry of a following/followers list.
type connectionRow struct {
	Acct       string
	File       string
	URL        string
	HasProfile bool
}

// connectionList is a titled list of connections for the user page.
type connectionList struct {
	Title string
	Rows  []connectionRow
}

// instanceRow is an instance in the list page.
type instanceRow struct {
	Domain     string
	File       string
	Title      string
	Software   string
	UsersFound int
	Profiles   int
	Status     string
	Links      int
}

// linkRow is a link to another instance in the instance page.
type linkRow struct {
	Domain string
	File   string
	Via    string
	Count  int
	Local  bool
}

// tagLink is a hashtag with its tag-page URL on the user's instance.
type tagLink struct {
	Name string
	URL  string
}

// historyRow is a sent match in the matches page.
type historyRow struct {
	Date    string
	Acct    string
	File    string
	Score   float64
	Sent    bool
	Reasons string
}

// indexPage is the data of the overview page.
type indexPage struct {
	pageBase
	Owner         *model.Me
	OwnerBio      template.HTML
	UserCount     int
	InstanceCount int
	MatchCount    int
	Top           []scoreRow
}

// userListPage is the data of the users index page.
// pagination carries the navigation state of a paginated list page.
type pagination struct {
	Page       int    // Current page number, 1-based.
	TotalPages int    // Total number of pages.
	TotalItems int    // Total items across all pages.
	PageStart  int    // 1-based index of the first item on this page.
	PageEnd    int    // 1-based index of the last item on this page.
	PrevFile   string // Relative path of the previous page, empty on page 1.
	NextFile   string // Relative path of the next page, empty on the last page.
}

// userListPage is the data of the users index page.
type userListPage struct {
	pageBase
	Users        []userRow
	CrawledCount int
	Pagination   pagination
}

// userPage is the data of a single user profile page.
type userPage struct {
	pageBase
	Name         string
	User         *model.User
	AvatarWebP   string // WebP avatar file name, empty when no avatar.
	InstanceFile string
	Bio          template.HTML
	Score        float64
	HasScore     bool
	Highlight    bool
	Following    connectionList
	Followers    connectionList
	Tags         []tagLink
	ProfileTags  []tagLink
}

// instanceListPage is the data of the instances index page.
type instanceListPage struct {
	pageBase
	Instances    []instanceRow
	CrawledCount int
	Pagination   pagination
}

// instancePage is the data of a single instance page.
type instancePage struct {
	pageBase
	Instance    *model.Instance
	Description template.HTML
	Links       []linkRow
	Users       []userRow
}

// mapPartPage is the data of one per-entity map sub-page, named after the
// instance domain or user acct.
type mapPartPage struct {
	pageBase
	Name     string
	HTML     template.HTML
	PrevFile string
	PrevName string
	NextFile string
	NextName string
}

// mapsPage is the data of the fediverse maps page.
type mapsPage struct {
	pageBase
	InstanceMap template.HTML
	UserMap     template.HTML
}

// matchesPage is the data of the matches page.
type matchesPage struct {
	pageBase
	History []historyRow
	Top     []scoreRow
}

// countCrawledUsers returns the number of fully crawled (non-stub) user
// profiles.
func countCrawledUsers(users []*model.User) int {
	count := 0
	for _, user := range users {
		if !user.Stub {
			count++
		}
	}
	return count
}

// countCrawledInstances returns the number of instances the crawler actually
// visited (any crawl status beyond the discovered stub).
func countCrawledInstances(instances []*model.Instance) int {
	count := 0
	for _, instance := range instances {
		if instance.CrawlStatus != "" && instance.CrawlStatus != model.StatusDiscovered {
			count++
		}
	}
	return count
}

// displayName returns the display name of a user, falling back to the acct.
func displayName(user *model.User) string {
	if user.DisplayName != "" {
		return user.DisplayName
	}
	return user.Acct
}

// buildScoreRows builds the ranking rows for all users, sorted by score
// (highest first, acct as tie-break). breakdowns maps user accts to their
// similarity breakdown (may be nil).
func buildScoreRows(
	users []*model.User,
	scores map[string]float64,
	breakdowns map[string]model.Breakdown,
) []scoreRow {
	rows := make([]scoreRow, 0, len(users))
	for _, user := range users {
		score, found := scores[user.Acct]
		row := scoreRow{
			Acct:       user.Acct,
			Name:       displayName(user),
			File:       storage.SanitizeName(user.Acct),
			Instance:   user.Instance,
			URL:        user.URL,
			Date:       firstMatchedDate(user),
			Score:      score,
			HasScore:   found,
			Similarity: 0,
			Words:      0,
			Tags:       0,
			Components: nil,
		}
		if breakdown, ok := breakdowns[user.Acct]; ok {
			row.Similarity = breakdown.Similarity
			row.Words = breakdown.CategorySubtotal(model.CategoryWords)
			row.Tags = breakdown.CategorySubtotal(model.CategoryHashtags)
			row.Components = componentRows(breakdown.Components)
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(first, second int) bool {
		if rows[first].Score != rows[second].Score {
			return rows[first].Score > rows[second].Score
		}
		return rows[first].Acct < rows[second].Acct
	})
	return rows
}

// firstMatchedDate formats a user's first-matched timestamp as a date for
// the match tables; empty when the user was never stamped or the timestamp
// does not parse.
func firstMatchedDate(user *model.User) string {
	if user.FirstMatched == "" {
		return ""
	}
	parsed, err := time.Parse(time.RFC3339, user.FirstMatched)
	if err != nil {
		return ""
	}
	return parsed.Format(dateLayout)
}

// componentRows converts model components to template rows.
func componentRows(components []model.Component) []componentRow {
	rows := make([]componentRow, 0, len(components))
	for _, component := range components {
		rows = append(rows, componentRow{
			Category:     component.Category,
			Section:      component.Section,
			Cosine:       component.Cosine,
			Weight:       component.Weight,
			Contribution: component.Contribution(),
		})
	}
	return rows
}

// topScores returns the highest-scored rows with a score, up to limit.
func topScores(rows []scoreRow, limit int) []scoreRow {
	top := make([]scoreRow, 0, limit)
	for _, row := range rows {
		if !row.HasScore {
			continue
		}
		if len(top) >= limit {
			break
		}
		top = append(top, row)
	}
	return top
}

// keywordTerms returns the terms of the first limit keywords.
func keywordTerms(keywords []model.Keyword, limit int) []string {
	terms := make([]string, 0, len(keywords))
	for _, keyword := range keywords {
		if len(terms) >= limit {
			break
		}
		terms = append(terms, keyword.Term)
	}
	return terms
}

// buildUserRows builds the list rows for all users, sorted by acct. Rows
// with a score of at least highlightMinScore are marked for highlighting.
func buildUserRows(
	users []*model.User,
	scores map[string]float64,
	highlightMinScore float64,
) []userRow {
	rows := make([]userRow, 0, len(users))
	for _, user := range users {
		score, found := scores[user.Acct]
		rows = append(rows, userRow{
			Acct:         user.Acct,
			Name:         displayName(user),
			File:         storage.SanitizeName(user.Acct),
			Instance:     user.Instance,
			InstanceFile: storage.SanitizeName(user.Instance),
			URL:          user.URL,
			Score:        score,
			HasScore:     found,
			Highlight:    found && score >= highlightMinScore,
			Stub:         user.Stub,
			Bot:          user.Bot,
			Keywords:     keywordTerms(user.Keywords, maxListKeywords),
			Tags:         tagLinks(user.Hashtags, user.Instance, maxListTags),
		})
	}
	sort.Slice(rows, func(first, second int) bool {
		return rows[first].Acct < rows[second].Acct
	})
	return rows
}

// buildConnections builds a titled connection list; accounts with a local
// profile link to their generated page, others to their fediverse profile.
func buildConnections(title string, accts []string, existing map[string]bool) connectionList {
	rows := make([]connectionRow, 0, len(accts))
	for _, acct := range accts {
		rows = append(rows, connectionRow{
			Acct:       acct,
			File:       storage.SanitizeName(acct),
			URL:        model.ProfileURL(acct),
			HasProfile: existing[acct],
		})
	}
	return connectionList{Title: title, Rows: rows}
}

// buildInstanceRows builds the list rows for all instances, sorted by domain.
func buildInstanceRows(instances []*model.Instance) []instanceRow {
	rows := make([]instanceRow, 0, len(instances))
	for _, instance := range instances {
		title := instance.Title
		if title == "" {
			title = instance.Domain
		}
		rows = append(rows, instanceRow{
			Domain:     instance.Domain,
			File:       storage.SanitizeName(instance.Domain),
			Title:      title,
			Software:   instance.Software,
			UsersFound: instance.UsersFound,
			Profiles:   instance.ProfilesCreated,
			Status:     instance.CrawlStatus,
			Links:      len(instance.LinkedInstances),
		})
	}
	sort.Slice(rows, func(first, second int) bool {
		return rows[first].Domain < rows[second].Domain
	})
	return rows
}

// buildLinkRows builds the linked-instance rows of an instance page.
func buildLinkRows(instance *model.Instance, existing map[string]bool) []linkRow {
	rows := make([]linkRow, 0, len(instance.LinkedInstances))
	for _, link := range instance.LinkedInstances {
		rows = append(rows, linkRow{
			Domain: link.Domain,
			File:   storage.SanitizeName(link.Domain),
			Via:    link.Via,
			Count:  link.Count,
			Local:  existing[link.Domain],
		})
	}
	return rows
}

// buildHistory builds the sent-match rows, newest first.
func buildHistory(matches []*model.Match, existing map[string]bool) []historyRow {
	rows := make([]historyRow, 0, len(matches))
	for _, match := range matches {
		file := ""
		if existing[match.Acct] {
			file = storage.SanitizeName(match.Acct)
		}
		rows = append(rows, historyRow{
			Date:    match.Date,
			Acct:    match.Acct,
			File:    file,
			Score:   match.Score,
			Sent:    match.Sent,
			Reasons: strings.Join(match.Reasons, ", "),
		})
	}
	sort.Slice(rows, func(first, second int) bool {
		return rows[first].Date > rows[second].Date
	})
	return rows
}

// usersOnInstance returns the users whose home instance is the given domain.
func usersOnInstance(users []*model.User, domain string) []*model.User {
	selected := make([]*model.User, 0)
	for _, user := range users {
		if user.Instance == domain {
			selected = append(selected, user)
		}
	}
	return selected
}

// tagLinks builds the top-N hashtag links for a user profile, each pointing
// to the tag page on the user's home instance.
func tagLinks(hashtags []string, instance string, limit int) []tagLink {
	links := make([]tagLink, 0, len(hashtags))
	for idx, tag := range hashtags {
		if idx >= limit {
			break
		}
		links = append(links, tagLink{Name: tag, URL: model.TagURL(instance, tag)})
	}
	return links
}

// paginateRows splits rows into pages of listPageSize entries and returns
// the rows for the given 1-based page number together with the pagination
// navigation state. PrevFile and NextFile are plain file names relative to
// the list directory (e.g. "page-2.html"), since navigation links are
// resolved relative to the current page.
func paginateRows[T any](rows []T, page int) ([]T, pagination) {
	totalItems := len(rows)
	totalPages := max(1, (totalItems+listPageSize-1)/listPageSize)
	page = min(max(1, page), totalPages)

	start := (page - 1) * listPageSize
	end := min(start+listPageSize, totalItems)

	nav := pagination{
		Page:       page,
		TotalPages: totalPages,
		TotalItems: totalItems,
		PageStart:  start + 1,
		PageEnd:    end,
		PrevFile:   "",
		NextFile:   "",
	}
	if page > 1 {
		nav.PrevFile = pageLinkName(page - 1)
	}
	if page < totalPages {
		nav.NextFile = pageLinkName(page + 1)
	}
	return rows[start:end], nav
}

// pageLinkName returns the plain file name of a paginated list page for
// use in navigation links, relative to the list directory.
// Page 1 is index.html, later pages are page-N.html.
func pageLinkName(page int) string {
	if page <= 1 {
		return indexFileName
	}
	return "page-" + strconv.Itoa(page) + ".html"
}

// pageFileName returns the site-relative path of a paginated list page
// for writing the file. Page 1 is <dir>/index.html, later pages are
// <dir>/page-N.html.
func pageFileName(dirName string, page int) string {
	return dirName + "/" + pageLinkName(page)
}
