package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

var (
	// ErrNotFound is returned when a project or file does not exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalidSlug is returned for project slugs that could not be used as a path segment.
	ErrInvalidSlug = errors.New("invalid project slug: use lowercase letters, numbers, - _ . (max 64 chars)")
	// ErrInvalidFileName is returned for file names that could not be used as a path segment.
	ErrInvalidFileName = errors.New("invalid file name")
)

var (
	slugRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	fileRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,79}$`)
	titleRe    = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	legacyIDRe = regexp.MustCompile(`^[a-f0-9]{16}$`)
)

// Project is a named collection of HTML documents.
type Project struct {
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	Private   bool      `json:"private"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	FileCount int       `json:"fileCount"`
	Files     []File    `json:"files"`
}

// File is one HTML document inside a project.
type File struct {
	Name      string    `json:"name"`
	Title     string    `json:"title"`
	Size      int64     `json:"size"`
	UpdatedAt time.Time `json:"updatedAt"`
	Path      string    `json:"path"`
	URL       string    `json:"url,omitempty"`
}

type projectMeta struct {
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	Private   bool      `json:"private,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

type titleCacheEntry struct {
	modTime time.Time
	size    int64
	title   string
}

// Store persists projects as directories under root:
//
//	<root>/<project>/project.json
//	<root>/<project>/files/<file>.html
type Store struct {
	root string

	mu       sync.RWMutex
	cacheMu  sync.Mutex
	titleMap map[string]titleCacheEntry
}

func NewStore(root string) *Store {
	return &Store{root: root, titleMap: make(map[string]titleCacheEntry)}
}

func (s *Store) projectDir(slug string) string {
	return filepath.Join(s.root, slug)
}

func (s *Store) filesDir(slug string) string {
	return filepath.Join(s.root, slug, "files")
}

func (s *Store) filePath(slug, name string) string {
	return filepath.Join(s.filesDir(slug), name+".html")
}

func isValidSlug(slug string) bool {
	return slugRe.MatchString(slug)
}

func isValidFileName(name string) bool {
	return fileRe.MatchString(name)
}

// ListProjects returns every project, most recently updated first.
func (s *Store) ListProjects() ([]*Project, error) {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if os.IsNotExist(err) {
			return []*Project{}, nil
		}
		return nil, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	projects := make([]*Project, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !isValidSlug(entry.Name()) {
			continue
		}
		p, err := s.getProjectLocked(entry.Name())
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue
			}
			return nil, err
		}
		projects = append(projects, p)
	}

	sort.Slice(projects, func(i, j int) bool {
		if projects[i].UpdatedAt.Equal(projects[j].UpdatedAt) {
			return projects[i].Slug < projects[j].Slug
		}
		return projects[i].UpdatedAt.After(projects[j].UpdatedAt)
	})
	return projects, nil
}

// GetProject loads one project and all of its files.
func (s *Store) GetProject(slug string) (*Project, error) {
	if !isValidSlug(slug) {
		return nil, ErrNotFound
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.getProjectLocked(slug)
}

func (s *Store) getProjectLocked(slug string) (*Project, error) {
	dir := s.projectDir(slug)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		return nil, ErrNotFound
	}

	p := &Project{
		Slug:      slug,
		Name:      slug,
		CreatedAt: info.ModTime(),
		UpdatedAt: info.ModTime(),
		Files:     []File{},
	}

	if data, err := os.ReadFile(filepath.Join(dir, "project.json")); err == nil {
		var meta projectMeta
		if json.Unmarshal(data, &meta) == nil {
			if meta.Name != "" {
				p.Name = meta.Name
			}
			p.Private = meta.Private
			if !meta.CreatedAt.IsZero() {
				p.CreatedAt = meta.CreatedAt
			}
			p.UpdatedAt = p.CreatedAt
		}
	}

	entries, err := os.ReadDir(s.filesDir(slug))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		fileName := entry.Name()
		if !strings.HasSuffix(strings.ToLower(fileName), ".html") {
			continue
		}
		name := strings.TrimSuffix(fileName, filepath.Ext(fileName))
		if !isValidFileName(name) {
			continue
		}
		fileInfo, err := entry.Info()
		if err != nil {
			continue
		}
		title := s.titleFor(s.filePath(slug, name), fileInfo)
		if title == "" {
			title = name
		}
		f := File{
			Name:      name,
			Title:     title,
			Size:      fileInfo.Size(),
			UpdatedAt: fileInfo.ModTime(),
			Path:      fmt.Sprintf("/p/%s/%s", slug, name),
		}
		p.Files = append(p.Files, f)
		if fileInfo.ModTime().After(p.UpdatedAt) {
			p.UpdatedAt = fileInfo.ModTime()
		}
	}

	sort.Slice(p.Files, func(i, j int) bool {
		if p.Files[i].UpdatedAt.Equal(p.Files[j].UpdatedAt) {
			return p.Files[i].Name < p.Files[j].Name
		}
		return p.Files[i].UpdatedAt.After(p.Files[j].UpdatedAt)
	})
	p.FileCount = len(p.Files)
	return p, nil
}

// CreateProject creates a project, or updates its display name when it already exists.
// Existing projects keep their privacy setting.
func (s *Store) CreateProject(slug, name string) (*Project, bool, error) {
	return s.createProject(slug, name, nil)
}

// CreateProjectWithPrivacy creates a project with an explicit privacy setting, or
// updates the display name and privacy when it already exists.
func (s *Store) CreateProjectWithPrivacy(slug, name string, private bool) (*Project, bool, error) {
	return s.createProject(slug, name, &private)
}

func (s *Store) createProject(slug, name string, private *bool) (*Project, bool, error) {
	if !isValidSlug(slug) {
		return nil, false, ErrInvalidSlug
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	created, err := s.ensureProjectLocked(slug, name, private)
	if err != nil {
		return nil, false, err
	}
	p, err := s.getProjectLocked(slug)
	if err != nil {
		return nil, false, err
	}
	return p, created, nil
}

// SetProjectPrivate switches a project between public and private.
func (s *Store) SetProjectPrivate(slug string, private bool) (*Project, error) {
	if !isValidSlug(slug) {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	dir := s.projectDir(slug)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		return nil, ErrNotFound
	}

	metaPath := filepath.Join(dir, "project.json")
	var meta projectMeta
	if data, err := os.ReadFile(metaPath); err == nil {
		_ = json.Unmarshal(data, &meta)
	}
	if meta.Slug == "" {
		meta.Slug = slug
	}
	if meta.Name == "" {
		meta.Name = slug
	}
	if meta.CreatedAt.IsZero() {
		meta.CreatedAt = info.ModTime()
	}
	meta.Private = private
	if err := writeJSONAtomic(metaPath, meta); err != nil {
		return nil, err
	}
	return s.getProjectLocked(slug)
}

func (s *Store) ensureProjectLocked(slug, name string, private *bool) (bool, error) {
	dir := s.projectDir(slug)
	metaPath := filepath.Join(dir, "project.json")

	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		if err := os.MkdirAll(s.filesDir(slug), 0o755); err != nil {
			return false, err
		}
		var meta projectMeta
		hasMeta := false
		if data, err := os.ReadFile(metaPath); err == nil {
			if json.Unmarshal(data, &meta) == nil {
				hasMeta = true
			}
		}
		if !hasMeta {
			meta = projectMeta{Slug: slug, CreatedAt: info.ModTime()}
		}
		changed := !hasMeta
		if meta.Slug == "" {
			meta.Slug = slug
			changed = true
		}
		if meta.CreatedAt.IsZero() {
			meta.CreatedAt = info.ModTime()
			changed = true
		}
		if name != "" && meta.Name != name {
			meta.Name = name
			changed = true
		}
		if private != nil && meta.Private != *private {
			meta.Private = *private
			changed = true
		}
		if changed {
			if meta.Name == "" {
				meta.Name = slug
			}
			if err := writeJSONAtomic(metaPath, meta); err != nil {
				return false, err
			}
		}
		return false, nil
	}

	if err := os.MkdirAll(s.filesDir(slug), 0o755); err != nil {
		return false, err
	}
	if name == "" {
		name = slug
	}
	meta := projectMeta{Slug: slug, Name: name, CreatedAt: time.Now().UTC()}
	if private != nil {
		meta.Private = *private
	}
	if err := writeJSONAtomic(metaPath, meta); err != nil {
		return false, err
	}
	return true, nil
}

// SaveFile writes (or overwrites) an HTML document in a project.
// Existing projects keep their privacy setting.
func (s *Store) SaveFile(projectSlug, rawName, title string, content []byte) (*Project, *File, bool, error) {
	return s.saveFile(projectSlug, rawName, title, content, nil)
}

// SaveFileWithPrivacy is SaveFile with an explicit project privacy setting.
// When the project already exists, its privacy is updated; when it is created
// by this upload, it is created with the given privacy.
func (s *Store) SaveFileWithPrivacy(projectSlug, rawName, title string, content []byte, private bool) (*Project, *File, bool, error) {
	return s.saveFile(projectSlug, rawName, title, content, &private)
}

func (s *Store) saveFile(projectSlug, rawName, title string, content []byte, private *bool) (*Project, *File, bool, error) {
	slug := strings.ToLower(strings.TrimSpace(projectSlug))
	if !isValidSlug(slug) {
		return nil, nil, false, ErrInvalidSlug
	}
	name := normalizeFileName(rawName)
	if !isValidFileName(name) {
		return nil, nil, false, ErrInvalidFileName
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if title == "" {
		title = extractDocTitle(content)
	}
	title = cleanTitle(title)
	if title == "" {
		title = name
	}

	// When an upload creates a new project, use the document title as the
	// project display name so the console shows something human friendly.
	projectName := ""
	if _, err := os.Stat(s.projectDir(slug)); os.IsNotExist(err) && title != name {
		projectName = title
	}
	if _, err := s.ensureProjectLocked(slug, projectName, private); err != nil {
		return nil, nil, false, err
	}

	path := s.filePath(slug, name)
	_, statErr := os.Stat(path)
	existed := statErr == nil

	if err := writeFileAtomic(path, content, 0o644); err != nil {
		return nil, nil, false, err
	}

	if info, err := os.Stat(path); err == nil {
		s.cacheMu.Lock()
		s.titleMap[path] = titleCacheEntry{modTime: info.ModTime(), size: info.Size(), title: title}
		s.cacheMu.Unlock()
	} else {
		s.cacheMu.Lock()
		delete(s.titleMap, path)
		s.cacheMu.Unlock()
	}

	p, err := s.getProjectLocked(slug)
	if err != nil {
		return nil, nil, false, err
	}
	for i := range p.Files {
		if p.Files[i].Name == name {
			f := p.Files[i]
			return p, &f, !existed, nil
		}
	}
	return nil, nil, false, ErrNotFound
}

// ReadFile returns the raw HTML of one document.
func (s *Store) ReadFile(slug, name string) ([]byte, error) {
	if !isValidSlug(slug) || !isValidFileName(name) {
		return nil, ErrNotFound
	}
	data, err := os.ReadFile(s.filePath(slug, name))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return data, nil
}

// FileExists reports whether a specific document exists.
func (s *Store) FileExists(slug, name string) bool {
	if !isValidSlug(slug) || !isValidFileName(name) {
		return false
	}
	info, err := os.Stat(s.filePath(slug, name))
	return err == nil && !info.IsDir()
}

// DeleteFile removes one document.
func (s *Store) DeleteFile(slug, name string) error {
	if !isValidSlug(slug) || !isValidFileName(name) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.filePath(slug, name)
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return ErrNotFound
		}
		return err
	}
	s.cacheMu.Lock()
	delete(s.titleMap, path)
	s.cacheMu.Unlock()
	return nil
}

// DeleteProject removes a project and every document inside it.
func (s *Store) DeleteProject(slug string) error {
	if !isValidSlug(slug) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := s.projectDir(slug)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return ErrNotFound
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	prefix := dir + string(os.PathSeparator)
	s.cacheMu.Lock()
	for key := range s.titleMap {
		if strings.HasPrefix(key, prefix) {
			delete(s.titleMap, key)
		}
	}
	s.cacheMu.Unlock()
	return nil
}

// MigrateLegacy moves old flat data/<id>.html uploads into the "legacy" project.
func (s *Store) MigrateLegacy() ([]string, error) {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	migrated := make([]string, 0)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".html") {
			continue
		}
		base := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		name := normalizeFileName(base)

		s.mu.Lock()
		if _, err := s.ensureProjectLocked("legacy", "Legacy", nil); err != nil {
			s.mu.Unlock()
			return migrated, err
		}
		targetName := name
		for i := 2; s.FileExists("legacy", targetName); i++ {
			targetName = fmt.Sprintf("%s-%d", name, i)
		}
		target := s.filePath("legacy", targetName)
		err := os.Rename(filepath.Join(s.root, entry.Name()), target)
		s.mu.Unlock()
		if err != nil {
			return migrated, err
		}
		migrated = append(migrated, fmt.Sprintf("%s -> legacy/%s", entry.Name(), targetName))
	}
	return migrated, nil
}

func (s *Store) titleFor(path string, info os.FileInfo) string {
	s.cacheMu.Lock()
	entry, ok := s.titleMap[path]
	s.cacheMu.Unlock()
	if ok && entry.modTime.Equal(info.ModTime()) && entry.size == info.Size() {
		return entry.title
	}

	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	const maxTitleScan = 256 << 10
	buf := make([]byte, maxTitleScan)
	n, _ := f.Read(buf)
	title := extractDocTitle(buf[:n])

	s.cacheMu.Lock()
	s.titleMap[path] = titleCacheEntry{modTime: info.ModTime(), size: info.Size(), title: title}
	s.cacheMu.Unlock()
	return title
}

func extractDocTitle(content []byte) string {
	if len(content) > 256<<10 {
		content = content[:256<<10]
	}
	match := titleRe.FindSubmatch(content)
	if len(match) < 2 {
		return ""
	}
	return cleanTitle(html.UnescapeString(string(match[1])))
}

func cleanTitle(title string) string {
	title = strings.Join(strings.Fields(title), " ")
	return truncateRunes(title, 120)
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

// Slugify turns a human readable name into a safe project slug. It returns "" when
// the name has no ASCII letters or digits.
func slugify(value string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == '.' || unicode.IsSpace(r):
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-._")
	if len(out) > 64 {
		out = strings.Trim(out[:64], "-._")
	}
	return out
}

func normalizeFileName(raw string) string {
	name := strings.ToLower(strings.TrimSpace(raw))
	for strings.HasSuffix(name, ".html") {
		name = strings.TrimSuffix(name, ".html")
	}

	var b strings.Builder
	lastDash := false
	for _, r := range name {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == '.':
			b.WriteRune(r)
			lastDash = false
		case unicode.IsSpace(r):
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-_.")
	for strings.HasSuffix(out, ".html") {
		out = strings.TrimSuffix(out, ".html")
	}
	out = strings.Trim(out, "-_.")
	if len(out) > 80 {
		out = strings.TrimRight(out[:80], "-_.")
	}
	if out == "" {
		out = "index"
	}
	return out
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func writeJSONAtomic(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(path, data, 0o644)
}

func randomSuffix(n int) string {
	b := make([]byte, (n+1)/2)
	if _, err := rand.Read(b); err != nil {
		return "unknown"
	}
	return hex.EncodeToString(b)[:n]
}
