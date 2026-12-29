package sitegen

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"

	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
	"github.com/exiguus/fedimatch/internal/version"
)

const (
	dirPerm  = 0o755
	filePerm = 0o644

	styleFileName    = "style.css"
	robotsFileName   = "robots.txt"
	indexFileName    = "index.html"
	usersDirName     = "users"
	instancesDirName = "instances"
	avatarsDirName   = "avatars"
	mapsDirName      = "maps"
	mapsFileName     = "maps.html"
	matchesFileName  = "matches.html"

	topMatchesLimit = 10
	maxListKeywords = 5
	maxListTags     = 5
	maxProfileTags  = 10
	listPageSize    = 500
	generatedLayout = "2006-01-02 15:04 MST"
	dateLayout      = "2006-01-02"

	rootPrefixUp   = "../"
	followingTitle = "Following"
	followersTitle = "Followers"
)

// Generator builds the static website from the markdown data files.
type Generator struct {
	store             *storage.Store
	logger            *slog.Logger
	now               func() time.Time
	highlightMinScore float64
	baseURL           string
}

// siteData holds everything loaded from the markdown files for one build.
type siteData struct {
	owner             *model.Me
	users             []*model.User
	instances         []*model.Instance
	history           []*model.Match
	scores            map[string]float64
	breakdowns        map[string]model.Breakdown
	existingUsers     map[string]bool
	existingInstances map[string]bool
	generated         string
}

// NewGenerator returns a Generator using the current time. Users with a
// match score of at least highlightMinScore are highlighted on the site.
// baseURL is the public URL of the site, used for absolute OpenGraph URLs.
func NewGenerator(
	store *storage.Store,
	logger *slog.Logger,
	highlightMinScore float64,
	baseURL string,
) *Generator {
	return NewGeneratorWithClock(store, logger, time.Now, highlightMinScore, baseURL)
}

// NewGeneratorWithClock returns a Generator with a custom clock (used in
// tests).
func NewGeneratorWithClock(
	store *storage.Store,
	logger *slog.Logger,
	now func() time.Time,
	highlightMinScore float64,
	baseURL string,
) *Generator {
	if now == nil {
		now = time.Now
	}
	return &Generator{
		store: store, logger: logger, now: now,
		highlightMinScore: highlightMinScore, baseURL: baseURL,
	}
}

// Generate rebuilds the whole static website from the current markdown data.
// scores maps user accts to their latest match score, breakdowns to their
// similarity breakdown (both may be nil). The site directory is rebuilt from
// scratch so stale pages disappear.
func (g *Generator) Generate(scores map[string]float64, breakdowns map[string]model.Breakdown) error {
	data, err := g.loadData(scores, breakdowns)
	if err != nil {
		return err
	}
	if rerr := os.RemoveAll(g.store.SiteDir()); rerr != nil {
		return fmt.Errorf("clean site directory: %w", rerr)
	}
	if merr := os.MkdirAll(g.store.SiteDir(), dirPerm); merr != nil {
		return fmt.Errorf("create site directory: %w", merr)
	}
	tmpl, err := parseTemplates()
	if err != nil {
		return fmt.Errorf("parse templates: %w", err)
	}
	if werr := g.writeAll(tmpl, data); werr != nil {
		return werr
	}
	if g.logger != nil {
		g.logger.Info("generated static site",
			slog.String("dir", g.store.SiteDir()),
			slog.Int("users", len(data.users)),
			slog.Int("instances", len(data.instances)))
	}
	return nil
}

// loadData reads all markdown data files needed for the website.
func (g *Generator) loadData(scores map[string]float64, breakdowns map[string]model.Breakdown) (*siteData, error) {
	owner, _, err := g.store.LoadMe()
	if err != nil {
		return nil, fmt.Errorf("load owner profile: %w", err)
	}
	users, err := g.store.ListUsers()
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	instances, err := g.store.ListInstances()
	if err != nil {
		return nil, fmt.Errorf("list instances: %w", err)
	}
	history, err := g.store.ListMatchHistory()
	if err != nil {
		return nil, fmt.Errorf("list match history: %w", err)
	}
	existingUsers := make(map[string]bool, len(users))
	for _, user := range users {
		existingUsers[user.Acct] = true
	}
	existingInstances := make(map[string]bool, len(instances))
	for _, instance := range instances {
		existingInstances[instance.Domain] = true
	}
	return &siteData{
		owner:             owner,
		users:             users,
		instances:         instances,
		history:           history,
		scores:            scores,
		breakdowns:        breakdowns,
		existingUsers:     existingUsers,
		existingInstances: existingInstances,
		generated:         g.now().UTC().Format(generatedLayout),
	}, nil
}

// writeAll writes every page of the website.
func (g *Generator) writeAll(tmpl *template.Template, data *siteData) error {
	steps := []struct {
		name string
		run  func() error
	}{
		{name: "style", run: g.writeStyle},
		{name: "robots", run: g.writeRobots},
		{name: "icons", run: g.writeIcons},
		{name: "vendor", run: g.writeVendor},
		{name: "avatars", run: g.writeAvatars},
		{name: "index", run: func() error { return g.writeIndex(tmpl, data) }},
		{name: "users", run: func() error { return g.writeUsers(tmpl, data) }},
		{name: "instances", run: func() error { return g.writeInstances(tmpl, data) }},
		{name: "maps", run: func() error { return g.writeMaps(tmpl, data) }},
		{name: "matches", run: func() error { return g.writeMatches(tmpl, data) }},
	}
	for _, step := range steps {
		if err := step.run(); err != nil {
			return fmt.Errorf("write %s: %w", step.name, err)
		}
	}
	return nil
}

// writePage renders one template into a file below the site directory.
func (g *Generator) writePage(tmpl *template.Template, name, relPath string, data any) error {
	path := filepath.Join(g.store.SiteDir(), relPath)
	if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
		return fmt.Errorf("create directory for %s: %w", path, err)
	}
	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	defer func() { _ = file.Close() }()
	if terr := tmpl.ExecuteTemplate(file, name, data); terr != nil {
		return fmt.Errorf("render template %s into %s: %w", name, path, terr)
	}
	return nil
}

// writeStyle writes the shared stylesheet.
func (g *Generator) writeStyle() error {
	path := filepath.Join(g.store.SiteDir(), styleFileName)
	if err := os.WriteFile(path, []byte(styleCSS), filePerm); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// writeRobots writes the robots.txt that forbids all crawlers.
func (g *Generator) writeRobots() error {
	path := filepath.Join(g.store.SiteDir(), robotsFileName)
	if err := os.WriteFile(path, []byte(robotsTXT), filePerm); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// writeAvatars converts the downloaded user avatar images to WebP and copies
// them into the site so the profile pages can reference them locally. Images
// larger than maxAvatarDimension are downscaled preserving aspect ratio.
// Source files in the data directory are never modified. Undecodable files
// are copied unchanged with their original name.
func (g *Generator) writeAvatars() error {
	source := g.store.AvatarsDir()
	entries, err := os.ReadDir(source)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read avatars directory: %w", err)
	}
	if len(entries) == 0 {
		return nil
	}
	target := filepath.Join(g.store.SiteDir(), avatarsDirName)
	if merr := os.MkdirAll(target, dirPerm); merr != nil {
		return fmt.Errorf("create avatars directory: %w", merr)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || name != filepath.Base(name) {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(source, name))
		if rerr != nil {
			return fmt.Errorf("read avatar %s: %w", name, rerr)
		}
		processed := processAvatar(data)
		outName := avatarWebPName(name)
		//nolint:gosec // ReadDir names are base names; the guard above skips anything else.
		if werr := os.WriteFile(filepath.Join(target, outName), processed, filePerm); werr != nil {
			return fmt.Errorf("write avatar %s: %w", outName, werr)
		}
	}
	return nil
}

// writeIndex writes the overview page.
func (g *Generator) writeIndex(tmpl *template.Template, data *siteData) error {
	ownerBio := ""
	if data.owner != nil {
		ownerBio = data.owner.Bio
	}
	page := indexPage{
		pageBase: pageBase{
			Title:     "Overview",
			Root:      "",
			Generated: data.generated,
			Generator: version.Generator,
			OGTitle:   "",
			OGImage:   "",
			OGURL:     "",
		},
		Owner:         data.owner,
		OwnerBio:      renderMarkdown(ownerBio),
		UserCount:     len(data.users),
		InstanceCount: len(data.instances),
		MatchCount:    len(data.history),
		Top:           topScores(buildScoreRows(data.users, data.scores, data.breakdowns), topMatchesLimit),
	}
	if err := g.writePage(tmpl, "index", indexFileName, page); err != nil {
		return fmt.Errorf("write index page: %w", err)
	}
	return nil
}

// writeUsers writes the paginated user list pages and one page per user.
func (g *Generator) writeUsers(tmpl *template.Template, data *siteData) error {
	rows := buildUserRows(data.users, data.scores, g.highlightMinScore)
	crawledCount := countCrawledUsers(data.users)
	totalPages := max(1, (len(rows)+listPageSize-1)/listPageSize)

	for page := 1; page <= totalPages; page++ {
		pageRows, pageNav := paginateRows(rows, page)
		listPage := userListPage{
			pageBase: pageBase{
				Title:     "Users",
				Root:      rootPrefixUp,
				Generated: data.generated,
				Generator: version.Generator,
				OGTitle:   "",
				OGImage:   "",
				OGURL:     "",
			},
			Users:        pageRows,
			CrawledCount: crawledCount,
			Pagination:   pageNav,
		}
		relPath := pageFileName(usersDirName, page)
		if err := g.writePage(tmpl, "userlist", relPath, listPage); err != nil {
			return fmt.Errorf("write user list page %d: %w", page, err)
		}
	}
	for _, user := range data.users {
		if err := g.writeUserPage(tmpl, data, user); err != nil {
			return err
		}
	}
	return nil
}

// writeUserPage writes the profile page of a single user.
func (g *Generator) writeUserPage(tmpl *template.Template, data *siteData, user *model.User) error {
	score, found := data.scores[user.Acct]
	relPath := usersDirName + "/" + storage.SanitizeName(user.Acct) + ".html"
	avatarWebP := ""
	avatarPath := ""
	if user.Avatar != "" {
		avatarWebP = avatarWebPName(user.Avatar)
		avatarPath = avatarsDirName + "/" + avatarWebP
	}
	page := userPage{
		pageBase: pageBase{
			Title:     displayName(user),
			Root:      rootPrefixUp,
			Generated: data.generated,
			Generator: version.Generator,
			OGTitle:   displayName(user),
			OGImage:   g.absoluteURL(avatarPath),
			OGURL:     g.absoluteURL(relPath),
		},
		Name:         displayName(user),
		User:         user,
		AvatarWebP:   avatarWebP,
		InstanceFile: storage.SanitizeName(user.Instance),
		Bio:          renderMarkdown(user.Bio),
		Score:        score,
		HasScore:     found,
		Highlight:    found && score >= g.highlightMinScore,
		Following:    buildConnections(followingTitle, user.Following, data.existingUsers),
		Followers:    buildConnections(followersTitle, user.Followers, data.existingUsers),
		Tags:         tagLinks(user.Hashtags, user.Instance, maxProfileTags),
		ProfileTags:  tagLinks(user.ProfileTags, user.Instance, maxProfileTags),
	}
	if err := g.writePage(tmpl, "user", relPath, page); err != nil {
		return fmt.Errorf("write user page %s: %w", user.Acct, err)
	}
	return nil
}

// absoluteURL prefixes a site-relative path with the configured public base
// URL so link previews (e.g. Telegram) can fetch it. It returns an empty
// string when no base URL is configured or the path is empty.
func (g *Generator) absoluteURL(path string) string {
	if g.baseURL == "" || path == "" {
		return ""
	}
	return g.baseURL + "/" + path
}

// writeInstances writes the paginated instance list pages and one page per
// instance.
func (g *Generator) writeInstances(tmpl *template.Template, data *siteData) error {
	rows := buildInstanceRows(data.instances)
	crawledCount := countCrawledInstances(data.instances)
	totalPages := max(1, (len(rows)+listPageSize-1)/listPageSize)

	for page := 1; page <= totalPages; page++ {
		pageRows, pageNav := paginateRows(rows, page)
		listPage := instanceListPage{
			pageBase: pageBase{
				Title:     "Instances",
				Root:      rootPrefixUp,
				Generated: data.generated,
				Generator: version.Generator,
				OGTitle:   "",
				OGImage:   "",
				OGURL:     "",
			},
			Instances:    pageRows,
			CrawledCount: crawledCount,
			Pagination:   pageNav,
		}
		relPath := pageFileName(instancesDirName, page)
		if err := g.writePage(tmpl, "instancelist", relPath, listPage); err != nil {
			return fmt.Errorf("write instance list page %d: %w", page, err)
		}
	}
	for _, instance := range data.instances {
		if err := g.writeInstancePage(tmpl, data, instance); err != nil {
			return err
		}
	}
	return nil
}

// writeInstancePage writes the profile page of a single instance.
func (g *Generator) writeInstancePage(
	tmpl *template.Template,
	data *siteData,
	instance *model.Instance,
) error {
	page := instancePage{
		pageBase: pageBase{
			Title:     instance.Domain,
			Root:      rootPrefixUp,
			Generated: data.generated,
			Generator: version.Generator,
			OGTitle:   "",
			OGImage:   "",
			OGURL:     "",
		},
		Instance:    instance,
		Description: renderMarkdown(instance.Description),
		Links:       buildLinkRows(instance, data.existingInstances),
		Users:       buildUserRows(usersOnInstance(data.users, instance.Domain), data.scores, g.highlightMinScore),
	}
	relPath := instancesDirName + "/" + storage.SanitizeName(instance.Domain) + ".html"
	if err := g.writePage(tmpl, "instance", relPath, page); err != nil {
		return fmt.Errorf("write instance page %s: %w", instance.Domain, err)
	}
	return nil
}

// writeMaps writes the fediverse maps page and one sub-page per sub-map
// file in the maps directory, named after the instance domain or user acct.
// Markdown file links in the map bodies are rewritten to the generated HTML
// pages.
func (g *Generator) writeMaps(tmpl *template.Template, data *siteData) error {
	instanceMap, err := g.readMapBody(g.store.MapInstancesPath())
	if err != nil {
		return err
	}
	userMap, err := g.readMapBody(g.store.MapUsersPath())
	if err != nil {
		return err
	}
	names, err := g.store.ListMapSubNames()
	if err != nil {
		return fmt.Errorf("list sub-maps: %w", err)
	}
	// User sub-map names contain an @ (user@domain), instance names are
	// plain domains; navigation neighbours stay within one kind.
	var instanceNames, userNames []string
	for _, name := range names {
		if strings.Contains(name, "@") {
			userNames = append(userNames, name)
		} else {
			instanceNames = append(instanceNames, name)
		}
	}
	for _, group := range [][]string{instanceNames, userNames} {
		for idx, name := range group {
			if werr := g.writeMapSubPage(tmpl, data, name, group, idx); werr != nil {
				return werr
			}
		}
	}
	page := mapsPage{
		pageBase: pageBase{
			Title:     "Maps",
			Root:      "",
			Generated: data.generated,
			Generator: version.Generator,
			OGTitle:   "",
			OGImage:   "",
			OGURL:     "",
		},
		InstanceMap: renderMapHTML(instanceMap),
		UserMap:     renderMapHTML(userMap),
	}
	if werr := g.writePage(tmpl, "maps", mapsFileName, page); werr != nil {
		return fmt.Errorf("write maps page: %w", werr)
	}
	return nil
}

// writeMapSubPage writes the sub-page of one per-entity sub-map, with links
// back to the maps page and to the neighbouring sub-maps of the same kind.
func (g *Generator) writeMapSubPage(
	tmpl *template.Template,
	data *siteData,
	name string,
	group []string,
	idx int,
) error {
	body, err := g.readMapBody(g.store.MapSubPath(name))
	if err != nil {
		return err
	}
	title := "Instance map — " + name
	if strings.Contains(name, "@") {
		title = "User map — " + name
	}
	page := mapPartPage{
		pageBase: pageBase{
			Title:     title,
			Root:      rootPrefixUp,
			Generated: data.generated,
			Generator: version.Generator,
			OGTitle:   "",
			OGImage:   "",
			OGURL:     "",
		},
		Name:     name,
		HTML:     renderMapHTML(body),
		PrevFile: "",
		PrevName: "",
		NextFile: "",
		NextName: "",
	}
	if idx > 0 {
		page.PrevFile = group[idx-1] + ".html"
		page.PrevName = group[idx-1]
	}
	if idx < len(group)-1 {
		page.NextFile = group[idx+1] + ".html"
		page.NextName = group[idx+1]
	}
	if werr := g.writePage(tmpl, "mappart", mapSubPagePath(name), page); werr != nil {
		return fmt.Errorf("write map sub-page %s: %w", name, werr)
	}
	return nil
}

// mapSubPagePath returns the site-relative path of a sub-map page:
// maps/<name>.html.
func mapSubPagePath(name string) string {
	return mapsDirName + "/" + name + ".html"
}

// renderMapHTML renders a map markdown body and points its markdown file
// links at the generated HTML pages.
func renderMapHTML(body string) template.HTML {
	//nolint:gosec // goldmark omits raw HTML; only local file links are rewritten.
	return template.HTML(rewriteMapLinks(renderMarkdownString(body)))
}

// rewriteMapLinks rewrites relative markdown file links (instances/x.md,
// users/y.md, maps/z.md) to the generated HTML pages. External
// links are left untouched.
func rewriteMapLinks(rendered string) string {
	pattern := regexp.MustCompile(`href="([^"]+)\.md"`)
	return pattern.ReplaceAllStringFunc(rendered, func(match string) string {
		if strings.HasPrefix(match, `href="http`) {
			return match
		}
		return strings.TrimSuffix(match, `.md"`) + `.html"`
	})
}

// readMapBody reads a generated map markdown file; a missing or quarantined
// (corrupt) file yields an empty body because the maps command may not have
// run yet or regenerates the file.
func (g *Generator) readMapBody(path string) (string, error) {
	var doc mapFrontmatter
	body, err := g.store.ReadMarkdown(path, &doc)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		var corrupt *storage.CorruptError
		if errors.As(err, &corrupt) {
			return "", nil
		}
		return "", fmt.Errorf("read map %s: %w", path, err)
	}
	return body, nil
}

// writeMatches writes the match history and top candidates page.
func (g *Generator) writeMatches(tmpl *template.Template, data *siteData) error {
	page := matchesPage{
		pageBase: pageBase{
			Title:     "Matches",
			Root:      "",
			Generated: data.generated,
			Generator: version.Generator,
			OGTitle:   "",
			OGImage:   "",
			OGURL:     "",
		},
		History: buildHistory(data.history, data.existingUsers),
		Top:     topScores(buildScoreRows(data.users, data.scores, data.breakdowns), topMatchesLimit),
	}
	if err := g.writePage(tmpl, "matches", matchesFileName, page); err != nil {
		return fmt.Errorf("write matches page: %w", err)
	}
	return nil
}

// renderMarkdown converts markdown to HTML. Raw HTML in the source is
// omitted by goldmark's default (safe) renderer, so user-controlled bios
// cannot inject markup into the generated pages.
func renderMarkdown(source string) template.HTML {
	//nolint:gosec // goldmark's default renderer omits raw HTML, so the output is sanitized.
	return template.HTML(renderMarkdownString(source))
}

// renderMarkdownString is renderMarkdown returning a plain string for
// callers that post-process the HTML (e.g. link rewriting). GFM extensions
// (tables, strikethrough, linkify) are enabled so markdown tables in map
// files and bios render as real tables; raw HTML stays omitted.
func renderMarkdownString(source string) string {
	if strings.TrimSpace(source) == "" {
		return ""
	}
	var buf bytes.Buffer
	md := goldmark.New(goldmark.WithExtensions(extension.GFM))
	if err := md.Convert([]byte(source), &buf); err != nil {
		return ""
	}
	return buf.String()
}
