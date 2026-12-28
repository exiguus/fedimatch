// Package storage reads and writes the markdown files with YAML frontmatter
// that hold all persistent fedimatch state.
package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/exiguus/fedimatch/internal/model"
)

const (
	dirPerm          = 0o755
	filePerm         = 0o644
	frontmatterDelim = "---"
	// corruptDirName is the subdirectory below the data root into which
	// unparseable markdown files are moved (quarantined).
	corruptDirName = "corrupt"
)

// FormatError is returned for malformed markdown documents.
type FormatError struct {
	Path string
}

func (e *FormatError) Error() string {
	return "invalid markdown frontmatter in " + e.Path
}

// CorruptError reports a markdown file whose frontmatter could not be
// parsed. The store has moved the file below the corrupt directory
// (quarantine) and recorded the incident; callers may treat the file like
// a missing one.
type CorruptError struct {
	Path string
	Err  error
}

func (e *CorruptError) Error() string {
	return "corrupt markdown file " + e.Path + ": " + e.Err.Error()
}

// Unwrap returns the underlying parse error.
func (e *CorruptError) Unwrap() error {
	return e.Err
}

// CorruptFile records one markdown file that failed to parse during this
// process run.
type CorruptFile struct {
	Path string
	Err  error
}

// Store provides access to the markdown data files below a root directory.
type Store struct {
	root string
	now  func() time.Time

	mu          sync.Mutex
	quarantined []CorruptFile
}

// New returns a Store rooted at the given data directory.
func New(root string) *Store {
	return &Store{root: root, now: time.Now, mu: sync.Mutex{}, quarantined: nil}
}

// NewWithClock returns a Store with a custom clock (used in tests).
func NewWithClock(root string, now func() time.Time) *Store {
	return &Store{root: root, now: now, mu: sync.Mutex{}, quarantined: nil}
}

// Root returns the data directory of the store.
func (s *Store) Root() string {
	return s.root
}

// MePath returns the path of the owner profile file.
func (s *Store) MePath() string {
	return filepath.Join(s.root, "me.md")
}

// StatusPath returns the path of the last-run status file.
func (s *Store) StatusPath() string {
	return filepath.Join(s.root, "status.md")
}

// UsersDir returns the directory holding user profile files.
func (s *Store) UsersDir() string {
	return filepath.Join(s.root, "users")
}

// AvatarsDir returns the directory holding downloaded user avatar images.
func (s *Store) AvatarsDir() string {
	return filepath.Join(s.root, "avatars")
}

// RobotsCachePath returns the path of the persistent robots.txt cache entry
// for a host (markdown with frontmatter, body is the raw robots.txt).
func (s *Store) RobotsCachePath(host string) string {
	return filepath.Join(s.root, "cache", "robots", SanitizeName(host)+".md")
}

// HasAvatar reports whether a downloaded avatar file exists. Names with
// directory components are rejected.
func (s *Store) HasAvatar(name string) bool {
	if name == "" || name != filepath.Base(name) {
		return false
	}
	info, err := os.Stat(filepath.Join(s.AvatarsDir(), name))
	return err == nil && !info.IsDir()
}

// SaveAvatar writes a downloaded avatar image into the avatars directory.
// The name must be a sanitized file name without directory components.
func (s *Store) SaveAvatar(name string, data []byte) error {
	if err := os.MkdirAll(s.AvatarsDir(), dirPerm); err != nil {
		return fmt.Errorf("create avatars directory: %w", err)
	}
	if err := os.WriteFile(filepath.Join(s.AvatarsDir(), name), data, filePerm); err != nil {
		return fmt.Errorf("write avatar %s: %w", name, err)
	}
	return nil
}

// InstancesDir returns the directory holding instance profile files.
func (s *Store) InstancesDir() string {
	return filepath.Join(s.root, "instances")
}

// MatchesDir returns the directory holding match files.
func (s *Store) MatchesDir() string {
	return filepath.Join(s.root, "matches")
}

// SiteDir returns the directory the static website is generated into.
func (s *Store) SiteDir() string {
	return filepath.Join(s.root, "site")
}

// MapInstancesPath returns the path of the generated instance map.
func (s *Store) MapInstancesPath() string {
	return filepath.Join(s.root, "map-instances.md")
}

// MapUsersPath returns the path of the generated user map.
func (s *Store) MapUsersPath() string {
	return filepath.Join(s.root, "map-users.md")
}

// mapsDirName is the subdirectory holding the per-entity sub-maps, named
// after the instance domain or user acct (sanitized).
const mapsDirName = "maps"

// MapSubName returns the relative file name of a sub-map,
// maps/<name>.md, where name is the sanitized instance domain or user acct.
// Used for markdown links between the main maps and their sub-maps.
func MapSubName(name string) string {
	return filepath.Join(mapsDirName, name+".md")
}

// MapSubPath returns the path of a sub-map file.
func (s *Store) MapSubPath(name string) string {
	return filepath.Join(s.root, MapSubName(name))
}

// ListMapSubNames returns the base names (without .md) of all sub-map files
// in the maps directory, sorted ascending. User map names contain an @
// (user@domain), instance map names are plain domains.
func (s *Store) ListMapSubNames() ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(s.root, mapsDirName, "*.md"))
	if err != nil {
		return nil, fmt.Errorf("glob sub-maps: %w", err)
	}
	names := make([]string, 0, len(matches))
	for _, match := range matches {
		names = append(names, strings.TrimSuffix(filepath.Base(match), ".md"))
	}
	sort.Strings(names)
	return names, nil
}

// LatestMatchesPath returns the path of the latest matches file.
func (s *Store) LatestMatchesPath() string {
	return filepath.Join(s.MatchesDir(), "latest.md")
}

// RenderDatesTable renders a markdown "Dates" section with a label/value
// table from the given pairs, skipping empty values. It is appended at the
// very bottom of profile bodies. An empty string is returned when no rows
// remain.
func RenderDatesTable(rows [][2]string) string {
	var buf strings.Builder
	buf.WriteString("\n## Dates\n\n")
	buf.WriteString("| Field | Value |\n")
	buf.WriteString("|---|---|\n")
	written := 0
	for _, row := range rows {
		if row[1] == "" {
			continue
		}
		fmt.Fprintf(&buf, "| %s | %s |\n", row[0], row[1])
		written++
	}
	if written == 0 {
		return ""
	}
	return buf.String()
}

// SanitizeName makes a string safe for use as a file name.
func SanitizeName(name string) string {
	var buf strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '@', r == '-', r == '_':
			buf.WriteRune(r)
		default:
			buf.WriteRune('_')
		}
	}
	out := buf.String()
	if out == "" || out == "." || out == ".." {
		return "_"
	}
	return out
}

// UserPath returns the file path for a user acct.
func (s *Store) UserPath(acct string) string {
	return filepath.Join(s.UsersDir(), SanitizeName(acct)+".md")
}

// InstancePath returns the file path for an instance domain.
func (s *Store) InstancePath(domain string) string {
	return filepath.Join(s.InstancesDir(), SanitizeName(domain)+".md")
}

// SplitMarkdown splits a markdown document into frontmatter YAML and body.
func SplitMarkdown(data []byte) ([]byte, string, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, frontmatterDelim+"\n") {
		return nil, "", &FormatError{Path: "<memory>"}
	}
	rest := text[len(frontmatterDelim)+1:]
	idx := strings.Index(rest, "\n"+frontmatterDelim+"\n")
	if idx < 0 {
		return nil, "", &FormatError{Path: "<memory>"}
	}
	fm := []byte(rest[:idx])
	body := rest[idx+len("\n"+frontmatterDelim+"\n"):]
	return fm, strings.TrimPrefix(body, "\n"), nil
}

// ReadMarkdown reads a markdown file and unmarshals its frontmatter into fm.
// It returns the markdown body. os.ErrNotExist is wrapped and can be checked
// with errors.Is. A file whose frontmatter does not parse is quarantined
// (moved below the corrupt directory) and reported as *CorruptError.
func (s *Store) ReadMarkdown(path string, target any) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	raw, body, err := SplitMarkdown(data)
	if err != nil {
		return "", s.quarantine(path, err)
	}
	if len(raw) > 0 {
		if uerr := yaml.Unmarshal(raw, target); uerr != nil {
			return "", s.quarantine(path, uerr)
		}
	}
	return body, nil
}

// quarantine moves an unparseable markdown file below the corrupt directory
// (preserving its path relative to the data root), records the incident and
// returns a *CorruptError. The move is best effort: when it fails the file
// stays in place and is detected again on the next read, while the
// CorruptError still keeps the current run going.
func (s *Store) quarantine(path string, parseErr error) error {
	// SplitMarkdown reports in-memory documents with the placeholder
	// <memory> path; for a file on disk the real path is the useful one.
	var ferr *FormatError
	if errors.As(parseErr, &ferr) {
		ferr.Path = path
	}
	rel, relerr := filepath.Rel(s.root, path)
	if relerr == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		dest := filepath.Join(s.root, corruptDirName, rel)
		if mderr := os.MkdirAll(filepath.Dir(dest), dirPerm); mderr == nil {
			_ = os.Rename(path, dest)
		}
	}
	s.mu.Lock()
	s.quarantined = append(s.quarantined, CorruptFile{Path: path, Err: parseErr})
	s.mu.Unlock()
	return &CorruptError{Path: path, Err: parseErr}
}

// CorruptFiles returns the markdown files that failed to parse during this
// process run and were quarantined below the corrupt directory.
func (s *Store) CorruptFiles() []CorruptFile {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]CorruptFile, len(s.quarantined))
	copy(out, s.quarantined)
	return out
}

// isCorrupt reports whether err is a *CorruptError.
func isCorrupt(err error) bool {
	var corrupt *CorruptError
	return errors.As(err, &corrupt)
}

// isAbsent reports whether err means the file does not exist or was
// quarantined as corrupt — both are treated as "no profile yet".
func isAbsent(err error) bool {
	return errors.Is(err, os.ErrNotExist) || isCorrupt(err)
}

// WriteMarkdown writes a markdown file with frontmatter atomically
// (temporary file + rename).
func (s *Store) WriteMarkdown(path string, target any, body string) error {
	raw, err := yaml.Marshal(target)
	if err != nil {
		return fmt.Errorf("marshal frontmatter %s: %w", path, err)
	}
	var buf strings.Builder
	buf.WriteString(frontmatterDelim + "\n")
	buf.Write(raw)
	buf.WriteString(frontmatterDelim + "\n\n")
	buf.WriteString(strings.TrimSpace(body))
	buf.WriteString("\n")
	if mkdirErr := os.MkdirAll(filepath.Dir(path), dirPerm); mkdirErr != nil {
		return fmt.Errorf("mkdir for %s: %w", path, mkdirErr)
	}
	// Unique temp file per write: concurrent writers to the same path (e.g.
	// two workers creating the same stub) cannot collide; the atomic rename
	// keeps readers on complete files only.
	tmp, terr := os.CreateTemp(filepath.Dir(path), ".fedimatch-*.tmp")
	if terr != nil {
		return fmt.Errorf("create temp for %s: %w", path, terr)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, werr := tmp.WriteString(buf.String()); werr != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", tmpName, werr)
	}
	if cerr := tmp.Chmod(filePerm); cerr != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod %s: %w", tmpName, cerr)
	}
	if cerr := tmp.Close(); cerr != nil {
		return fmt.Errorf("close %s: %w", tmpName, cerr)
	}
	if rerr := os.Rename(tmpName, path); rerr != nil {
		return fmt.Errorf("rename %s: %w", tmpName, rerr)
	}
	return nil
}

// LoadMe loads the owner profile. It returns nil (without error) when the
// file does not exist yet or was quarantined as corrupt.
func (s *Store) LoadMe() (*model.Me, string, error) {
	var owner model.Me
	body, err := s.ReadMarkdown(s.MePath(), &owner)
	if err != nil {
		if isAbsent(err) {
			return nil, "", nil
		}
		return nil, "", err
	}
	return &owner, body, nil
}

// SaveMe writes the owner profile.
func (s *Store) SaveMe(owner *model.Me, body string) error {
	return s.WriteMarkdown(s.MePath(), owner, body)
}

// LoadRunStatus loads the last-run status file. It returns nil (without
// error) when the file does not exist yet or was quarantined as corrupt.
func (s *Store) LoadRunStatus() (*model.RunStatus, string, error) {
	var status model.RunStatus
	body, err := s.ReadMarkdown(s.StatusPath(), &status)
	if err != nil {
		if isAbsent(err) {
			return nil, "", nil
		}
		return nil, "", err
	}
	return &status, body, nil
}

// SaveRunStatus writes the last-run status file.
func (s *Store) SaveRunStatus(status *model.RunStatus, body string) error {
	return s.WriteMarkdown(s.StatusPath(), status, body)
}

// LoadUser loads a user profile by acct. It returns nil (without error) when
// the file does not exist yet or was quarantined as corrupt, so a fresh
// profile can be rebuilt.
func (s *Store) LoadUser(acct string) (*model.User, string, error) {
	var user model.User
	body, err := s.ReadMarkdown(s.UserPath(acct), &user)
	if err != nil {
		if isAbsent(err) {
			return nil, "", nil
		}
		return nil, "", err
	}
	return &user, body, nil
}

// SaveUser writes a user profile.
func (s *Store) SaveUser(user *model.User, body string) error {
	return s.WriteMarkdown(s.UserPath(user.Acct), user, body)
}

// ListUsers loads all user profiles from the users directory. Files that
// fail to parse are quarantined and skipped (see CorruptFiles); other read
// errors abort the list.
func (s *Store) ListUsers() ([]*model.User, error) {
	entries, err := os.ReadDir(s.UsersDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read users dir: %w", err)
	}
	users := make([]*model.User, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		var user model.User
		if _, lerr := s.ReadMarkdown(filepath.Join(s.UsersDir(), entry.Name()), &user); lerr != nil {
			if isCorrupt(lerr) {
				continue
			}
			return nil, lerr
		}
		users = append(users, &user)
	}
	return users, nil
}

// LoadInstance loads an instance profile by domain. It returns nil (without
// error) when the file does not exist yet or was quarantined as corrupt.
func (s *Store) LoadInstance(domain string) (*model.Instance, string, error) {
	var inst model.Instance
	body, err := s.ReadMarkdown(s.InstancePath(domain), &inst)
	if err != nil {
		if isAbsent(err) {
			return nil, "", nil
		}
		return nil, "", err
	}
	return &inst, body, nil
}

// SaveInstance writes an instance profile.
func (s *Store) SaveInstance(inst *model.Instance, body string) error {
	return s.WriteMarkdown(s.InstancePath(inst.Domain), inst, body)
}

// ListInstances loads all instance profiles from the instances directory.
// Files that fail to parse are quarantined and skipped (see CorruptFiles);
// other read errors abort the list.
func (s *Store) ListInstances() ([]*model.Instance, error) {
	entries, err := os.ReadDir(s.InstancesDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read instances dir: %w", err)
	}
	instances := make([]*model.Instance, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		var inst model.Instance
		if _, lerr := s.ReadMarkdown(filepath.Join(s.InstancesDir(), entry.Name()), &inst); lerr != nil {
			if isCorrupt(lerr) {
				continue
			}
			return nil, lerr
		}
		instances = append(instances, &inst)
	}
	return instances, nil
}

// EnsureUserStub returns the existing user profile or creates a stub profile
// for an account that was only seen in a connection list. The second return
// value reports whether a new stub was created.
func (s *Store) EnsureUserStub(acct, source string) (*model.User, bool, error) {
	existing, _, err := s.LoadUser(acct)
	if err != nil {
		return nil, false, err
	}
	if existing != nil {
		return existing, false, nil
	}
	stub := &model.User{
		Type:            model.TypeUser,
		Acct:            acct,
		Username:        model.UsernameOf(acct),
		Instance:        model.DomainOf(acct, ""),
		URL:             model.ProfileURL(acct),
		Avatar:          "",
		AvatarFetchedAt: "",
		DisplayName:     "",
		Bio:             "",
		Fields:          nil,
		Hashtags:        nil,
		Keywords:        nil,
		ContentKeywords: nil,
		ProfileTags:     nil,
		FollowersCount:  0,
		FollowingCount:  0,
		StatusesCount:   0,
		Bot:             false,
		CreatedAt:       "",
		LastStatusAt:    "",
		LastCrawled:     "",
		FirstSeen:       s.now().UTC().Format(time.RFC3339),
		FirstMatched:    "",
		Stub:            true,
		Source:          source,
		Following:       nil,
		Followers:       nil,
		Languages:       nil,
	}
	body := "# " + acct + "\n\nStub profile (seen via " + source + "), not yet crawled.\n"
	if serr := s.SaveUser(stub, body); serr != nil {
		return nil, false, serr
	}
	return stub, true, nil
}

// EnsureInstanceStub returns the existing instance profile or creates a stub
// for a newly discovered domain. The second return value reports whether a
// new stub was created.
func (s *Store) EnsureInstanceStub(domain, via string) (*model.Instance, bool, error) {
	existing, _, err := s.LoadInstance(domain)
	if err != nil {
		return nil, false, err
	}
	if existing != nil {
		return existing, false, nil
	}
	stub := &model.Instance{
		Type:             model.TypeInstance,
		Domain:           domain,
		URL:              "https://" + domain,
		Software:         "",
		Version:          "",
		Title:            "",
		Description:      "",
		UsersFound:       0,
		ProfilesCreated:  0,
		PeersCount:       0,
		LinkedInstances:  nil,
		FirstSeen:        s.now().UTC().Format(time.RFC3339),
		LastCrawled:      "",
		CrawlStatus:      model.StatusDiscovered,
		RobotsAllowed:    false,
		DirectoryEnabled: false,
		Notes:            "discovered via " + via,
	}
	body := "# " + domain + "\n\nDiscovered via " + via + ", not yet crawled.\n"
	if serr := s.SaveInstance(stub, body); serr != nil {
		return nil, false, serr
	}
	return stub, true, nil
}

// PruneExpiredStubs deletes never-crawled stub profiles older than ttl:
// user stubs (Stub set) and instance stubs (crawl status "discovered") whose
// first-seen timestamp lies ttl or more in the past. Crawled profiles are
// never touched, and stubs with a missing or unparseable first-seen date are
// kept. A ttl <= 0 disables pruning. It returns the number of deleted user
// and instance profiles.
func (s *Store) PruneExpiredStubs(now time.Time, ttl time.Duration) (int, int, error) {
	if ttl <= 0 {
		return 0, 0, nil
	}
	users, err := s.ListUsers()
	if err != nil {
		return 0, 0, fmt.Errorf("list users: %w", err)
	}
	prunedUsers := 0
	for _, user := range users {
		if !user.Stub || !stubExpired(user.FirstSeen, now, ttl) {
			continue
		}
		if rerr := os.Remove(s.UserPath(user.Acct)); rerr != nil {
			return prunedUsers, 0, fmt.Errorf("remove user stub %s: %w", user.Acct, rerr)
		}
		prunedUsers++
	}
	instances, err := s.ListInstances()
	if err != nil {
		return prunedUsers, 0, fmt.Errorf("list instances: %w", err)
	}
	prunedInstances := 0
	for _, inst := range instances {
		if inst.CrawlStatus != model.StatusDiscovered || !stubExpired(inst.FirstSeen, now, ttl) {
			continue
		}
		if rerr := os.Remove(s.InstancePath(inst.Domain)); rerr != nil {
			return prunedUsers, prunedInstances, fmt.Errorf("remove instance stub %s: %w", inst.Domain, rerr)
		}
		prunedInstances++
	}
	return prunedUsers, prunedInstances, nil
}

// stubExpired reports whether the RFC3339 first-seen timestamp lies ttl or
// more before now. Missing or unparseable timestamps are kept (false).
func stubExpired(firstSeen string, now time.Time, ttl time.Duration) bool {
	seen, err := time.Parse(time.RFC3339, firstSeen)
	if err != nil {
		return false
	}
	return now.Sub(seen) >= ttl
}

// ListMatchHistory loads all sent-match records from the matches directory
// (the latest.md candidates file is skipped). Files that fail to parse are
// quarantined and skipped (see CorruptFiles); other read errors abort the
// list.
func (s *Store) ListMatchHistory() ([]*model.Match, error) {
	entries, err := os.ReadDir(s.MatchesDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read matches dir: %w", err)
	}
	matches := make([]*model.Match, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") || entry.Name() == "latest.md" {
			continue
		}
		var match model.Match
		if _, lerr := s.ReadMarkdown(filepath.Join(s.MatchesDir(), entry.Name()), &match); lerr != nil {
			if isCorrupt(lerr) {
				continue
			}
			return nil, lerr
		}
		matches = append(matches, &match)
	}
	return matches, nil
}

// SaveMatch writes a sent-match record into the matches directory.
func (s *Store) SaveMatch(match *model.Match) error {
	name := match.Date + "_" + SanitizeName(match.Acct) + ".md"
	body := "# Match " + match.Date + ": " + match.Acct + "\n\nScore: " +
		fmt.Sprintf("%.3f", match.Score) + "\n"
	return s.WriteMarkdown(filepath.Join(s.MatchesDir(), name), match, body)
}
