package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeFileName(t *testing.T) {
	cases := map[string]string{
		"":                 "index",
		"Index":            "index",
		"my report.html":   "my-report",
		"../../etc/passwd": "etcpasswd",
		"报告.html":          "index",
		"a b  c":           "a-b-c",
		"summary.HTML":     "summary",
	}
	for input, want := range cases {
		if got := normalizeFileName(input); got != want {
			t.Errorf("normalizeFileName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Market Research": "market-research",
		"  Q4 Plan  ":     "q4-plan",
		"product_demo":    "product-demo",
		"产品原型":            "",
		"a/b/c":           "abc",
	}
	for input, want := range cases {
		if got := slugify(input); got != want {
			t.Errorf("slugify(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestAutoProjectNameFromTitle(t *testing.T) {
	store := NewStore(t.TempDir())
	p, _, _, err := store.SaveFile("auto-title", "report", "", []byte("<html><head><title>季度复盘</title></head><body>x</body></html>"))
	if err != nil {
		t.Fatalf("save file: %v", err)
	}
	if p.Name != "季度复盘" {
		t.Fatalf("expected project name from title, got %q", p.Name)
	}

	// Later uploads must not rename an existing project.
	p, _, _, err = store.SaveFile("auto-title", "other", "", []byte("<html><head><title>另一个标题</title></head><body>x</body></html>"))
	if err != nil {
		t.Fatalf("second save: %v", err)
	}
	if p.Name != "季度复盘" {
		t.Fatalf("project was unexpectedly renamed to %q", p.Name)
	}
}

func TestStoreLifecycle(t *testing.T) {
	store := NewStore(t.TempDir())

	p, created, err := store.CreateProject("demo", "Demo Project")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	if !created || p.Name != "Demo Project" {
		t.Fatalf("unexpected project: created=%v name=%q", created, p.Name)
	}

	html := []byte(`<!DOCTYPE html><html><head><title>Quarterly Review</title></head><body>ok</body></html>`)
	p, file, created, err := store.SaveFile("demo", "Report Page", "", html)
	if err != nil {
		t.Fatalf("save file: %v", err)
	}
	if !created {
		t.Fatal("expected new file")
	}
	if file.Name != "report-page" || file.Title != "Quarterly Review" {
		t.Fatalf("unexpected file: %#v", file)
	}
	if file.Path != "/p/demo/report-page" {
		t.Fatalf("unexpected path %q", file.Path)
	}
	if p.FileCount != 1 {
		t.Fatalf("expected 1 file, got %d", p.FileCount)
	}

	// Uploading the same name updates instead of creating another file.
	p, file, created, err = store.SaveFile("demo", "report-page", "New Title", []byte("<h1>v2</h1>"))
	if err != nil {
		t.Fatalf("update file: %v", err)
	}
	if created {
		t.Fatal("expected update, not create")
	}
	if file.Title != "New Title" || p.FileCount != 1 {
		t.Fatalf("unexpected update result: title=%q count=%d", file.Title, p.FileCount)
	}

	data, err := store.ReadFile("demo", "report-page")
	if err != nil || string(data) != "<h1>v2</h1>" {
		t.Fatalf("read file: %v %q", err, data)
	}

	projects, err := store.ListProjects()
	if err != nil || len(projects) != 1 {
		t.Fatalf("list projects: %v len=%d", err, len(projects))
	}

	if err := store.DeleteFile("demo", "report-page"); err != nil {
		t.Fatalf("delete file: %v", err)
	}
	if err := store.DeleteFile("demo", "report-page"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if err := store.DeleteProject("demo"); err != nil {
		t.Fatalf("delete project: %v", err)
	}
	if _, err := store.GetProject("demo"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestSaveFileRejectsPathTraversalSlug(t *testing.T) {
	store := NewStore(t.TempDir())
	if _, _, _, err := store.SaveFile("../../escape", "index", "", []byte("<h1>x</h1>")); !errors.Is(err, ErrInvalidSlug) {
		t.Fatalf("expected ErrInvalidSlug, got %v", err)
	}
	// File names are normalized, never escaping the project directory.
	p, _, _, err := store.SaveFile("safe", "../../evil", "", []byte("<h1>x</h1>"))
	if err != nil {
		t.Fatalf("save file: %v", err)
	}
	if p.Files[0].Name != "evil" {
		t.Fatalf("unexpected normalized name %q", p.Files[0].Name)
	}
	path := store.filePath("safe", "evil")
	if !strings.HasPrefix(path, store.root) {
		t.Fatalf("file escaped root: %s", path)
	}
}

func TestMigrateLegacy(t *testing.T) {
	root := t.TempDir()
	legacyName := "d2d4327462ea49a1.html"
	if err := os.WriteFile(filepath.Join(root, legacyName), []byte("<h1>old</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := NewStore(root)
	migrated, err := store.MigrateLegacy()
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if len(migrated) != 1 {
		t.Fatalf("expected 1 migrated file, got %d", len(migrated))
	}
	if _, err := os.Stat(filepath.Join(root, legacyName)); !os.IsNotExist(err) {
		t.Fatalf("old file still exists: %v", err)
	}
	if !store.FileExists("legacy", "d2d4327462ea49a1") {
		t.Fatal("legacy file was not migrated")
	}
}

func TestInjectProjectNav(t *testing.T) {
	p := &Project{
		Slug:      "demo",
		Name:      "Demo <Project>",
		FileCount: 2,
		Files: []File{
			{Name: "index", Title: "Home", Path: "/p/demo/index"},
			{Name: "report", Title: "Report & Charts", Path: "/p/demo/report"},
		},
	}
	out := string(injectProjectNav([]byte("<html><body>hi</body></html>"), p, "index"))
	if !strings.Contains(out, `id="hp-preview-nav"`) {
		t.Fatal("nav was not injected")
	}
	if !strings.Contains(out, "Demo &lt;Project&gt;") {
		t.Fatal("project name was not escaped")
	}
	if !strings.Contains(out, "Report &amp; Charts") {
		t.Fatal("file title was not escaped")
	}
	if !strings.Contains(out, `class="hp-item is-current" href="/p/demo/index"`) {
		t.Fatal("current file was not marked")
	}
}
