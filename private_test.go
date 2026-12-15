package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreProjectPrivacyLifecycle(t *testing.T) {
	store := NewStore(t.TempDir())

	p, created, err := store.CreateProjectWithPrivacy("secret", "Secret Project", true)
	if err != nil || !created {
		t.Fatalf("create private project: created=%v err=%v", created, err)
	}
	if !p.Private {
		t.Fatal("expected private project")
	}
	metaData, err := os.ReadFile(filepath.Join(store.root, "secret", "project.json"))
	if err != nil {
		t.Fatalf("read meta: %v", err)
	}
	if !strings.Contains(string(metaData), `"private": true`) {
		t.Fatalf("expected private flag persisted, got %s", metaData)
	}

	// Creating without an explicit privacy flag preserves existing privacy.
	p, created, err = store.CreateProject("secret", "Renamed")
	if err != nil || created {
		t.Fatalf("update existing project: created=%v err=%v", created, err)
	}
	if !p.Private || p.Name != "Renamed" {
		t.Fatalf("expected private preserved and renamed, got private=%v name=%q", p.Private, p.Name)
	}

	p, err = store.SetProjectPrivate("secret", false)
	if err != nil {
		t.Fatalf("set public: %v", err)
	}
	if p.Private {
		t.Fatal("expected public project")
	}
	stored, err := store.GetProject("secret")
	if err != nil || stored.Private {
		t.Fatalf("expected persisted public flag, got %v %v", stored, err)
	}

	if _, err := store.SetProjectPrivate("missing", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// Auto-created projects from uploads support explicit privacy, and later
	// uploads without a flag keep the existing setting.
	p, _, _, err = store.SaveFileWithPrivacy("auto-private", "index", "", []byte("<h1>x</h1>"), true)
	if err != nil {
		t.Fatalf("save private file: %v", err)
	}
	if !p.Private {
		t.Fatal("expected auto-created project to be private")
	}
	p, _, _, err = store.SaveFile("auto-private", "other", "", []byte("<h1>y</h1>"))
	if err != nil {
		t.Fatalf("second save: %v", err)
	}
	if !p.Private {
		t.Fatal("later upload unexpectedly made project public")
	}
	p, _, _, err = store.SaveFileWithPrivacy("auto-private", "other", "", []byte("<h1>z</h1>"), false)
	if err != nil {
		t.Fatalf("save public flag: %v", err)
	}
	if p.Private {
		t.Fatal("explicit public flag was ignored")
	}
}

func TestPrivatePreviewAccessAndSignedURL(t *testing.T) {
	srv, handler := newTestServer(t)

	// Create a private project through the API.
	req := httptest.NewRequest(http.MethodPost, "/api/projects", strings.NewReader(`{"name":"Secret","slug":"secret","private":true}`))
	req.Header.Set("X-API-Key", srv.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create private project: %d %s", rec.Code, rec.Body.String())
	}

	// Upload into it. The URL in the response must be a working signed URL.
	req = httptest.NewRequest(http.MethodPost, "/api/upload?project=secret&name=index", strings.NewReader("<html><head><title>Secret</title></head><body>top secret</body></html>"))
	req.Header.Set("X-API-Key", srv.cfg.APIKey)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var uploadResp struct {
		Private bool   `json:"private"`
		URL     string `json:"url"`
		Path    string `json:"path"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &uploadResp); err != nil {
		t.Fatalf("decode upload response: %v", err)
	}
	if !uploadResp.Private || !strings.Contains(uploadResp.URL, "exp=") || !strings.Contains(uploadResp.URL, "sig=") {
		t.Fatalf("expected signed private URL, got %+v", uploadResp)
	}

	// Add a second file so project navigation has sibling links to sign.
	if _, _, _, err := srv.store.SaveFile("secret", "other", "", []byte("<html><body>other secret</body></html>")); err != nil {
		t.Fatalf("save second file: %v", err)
	}

	// Direct unsigned preview is hidden without a session.
	req = httptest.NewRequest(http.MethodGet, "/p/secret/index", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 without auth, got %d", rec.Code)
	}

	// Console session can view it.
	req = httptest.NewRequest(http.MethodGet, "/p/secret/index", nil)
	req.AddCookie(sessionCookie(srv))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "top secret") {
		t.Fatalf("expected session preview 200, got %d", rec.Code)
	}

	// Signed URL works without a session and signs nav links for sibling files.
	u, err := url.Parse(uploadResp.URL)
	if err != nil {
		t.Fatalf("parse signed url: %v", err)
	}
	req = httptest.NewRequest(http.MethodGet, u.RequestURI(), nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "top secret") {
		t.Fatalf("expected signed preview 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "/p/secret/other?") || strings.Count(rec.Body.String(), "sig=") < 2 {
		t.Fatalf("expected signed sibling nav links, got %s", rec.Body.String())
	}

	// Tampering or expiry is rejected.
	exp := u.Query().Get("exp")
	sig := u.Query().Get("sig")
	tampered := "/p/secret/index?exp=" + exp + "&sig=x" + sig
	req = httptest.NewRequest(http.MethodGet, tampered, nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected tampered signature 404, got %d", rec.Code)
	}
	// Tampered signature parameters are rejected even with a console session;
	// a plain URL without signature parameters still works via the session.
	req = httptest.NewRequest(http.MethodGet, tampered, nil)
	req.AddCookie(sessionCookie(srv))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected tampered signature 404 even with session, got %d", rec.Code)
	}
	expiredPath := srv.signedPreviewPathAt("secret", "index", time.Now().Add(-time.Minute).Unix(), nil)
	req = httptest.NewRequest(http.MethodGet, expiredPath, nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected expired signature 404, got %d", rec.Code)
	}
	// A valid signature for one file cannot be replayed on another file.
	replayed := "/p/secret/other?exp=" + url.QueryEscape(exp) + "&sig=" + url.QueryEscape(sig)
	req = httptest.NewRequest(http.MethodGet, replayed, nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected cross-file signature replay 404, got %d", rec.Code)
	}
	// API keys do not bypass private preview auth.
	req = httptest.NewRequest(http.MethodGet, "/p/secret/index?api_key="+url.QueryEscape(srv.cfg.APIKey), nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected API key to be rejected on private preview, got %d", rec.Code)
	}

	// Project list exposes private flag and signed URLs.
	req = httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	req.Header.Set("X-API-Key", srv.cfg.APIKey)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list projects: %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"private":true`) || !strings.Contains(rec.Body.String(), "sig=") {
		t.Fatalf("expected private flag and signed url in list, got %s", rec.Body.String())
	}

	// Public projects keep working unsigned.
	if _, _, _, err := srv.store.SaveFile("public-doc", "index", "", []byte("<html><body>public</body></html>")); err != nil {
		t.Fatalf("save public file: %v", err)
	}
	req = httptest.NewRequest(http.MethodGet, "/p/public-doc/index", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected public preview 200, got %d", rec.Code)
	}
}

func TestPATCHProjectVisibilityAndUploadPrivate(t *testing.T) {
	srv, handler := newTestServer(t)

	req := httptest.NewRequest(http.MethodPost, "/api/upload?project=via-upload&name=index&private=1", strings.NewReader("<html><title>Private upload</title><body>hidden</body></html>"))
	req.Header.Set("X-API-Key", srv.cfg.APIKey)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("private upload: %d %s", rec.Code, rec.Body.String())
	}
	var uploadResp struct {
		Private bool   `json:"private"`
		URL     string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &uploadResp); err != nil {
		t.Fatalf("decode upload response: %v", err)
	}
	if !uploadResp.Private {
		t.Fatal("expected upload-created project to be private")
	}
	u, err := url.Parse(uploadResp.URL)
	if err != nil {
		t.Fatalf("parse signed url: %v", err)
	}
	req = httptest.NewRequest(http.MethodGet, u.RequestURI(), nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected signed upload url 200, got %d", rec.Code)
	}

	// Invalid privacy values are rejected.
	req = httptest.NewRequest(http.MethodPost, "/api/upload?project=bad&name=index&private=maybe", strings.NewReader("<h1>x</h1>"))
	req.Header.Set("X-API-Key", srv.cfg.APIKey)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid private value, got %d", rec.Code)
	}

	// PATCH requires auth.
	req = httptest.NewRequest(http.MethodPatch, "/api/projects/via-upload", strings.NewReader(`{"private":false}`))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected PATCH without auth 401, got %d", rec.Code)
	}

	// Console session toggles the project public.
	req = httptest.NewRequest(http.MethodPatch, "/api/projects/via-upload", strings.NewReader(`{"private":false}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(sessionCookie(srv))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch to public: %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/p/via-upload/index", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected public preview after PATCH, got %d", rec.Code)
	}

	// Toggle back to private with API key.
	req = httptest.NewRequest(http.MethodPatch, "/api/projects/via-upload", strings.NewReader(`{"visibility":"private"}`))
	req.Header.Set("X-API-Key", srv.cfg.APIKey)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch to private: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"private":true`) || !strings.Contains(rec.Body.String(), "sig=") {
		t.Fatalf("expected private project with signed urls, got %s", rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/p/via-upload/index", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected private preview 404 after PATCH, got %d", rec.Code)
	}
}

func TestPrivatePagesAndDocsRender(t *testing.T) {
	srv, handler := newTestServer(t)
	if _, _, _, err := srv.store.SaveFileWithPrivacy("internal", "index", "", []byte("<html><title>Internal</title><body>private</body></html>"), true); err != nil {
		t.Fatalf("save private file: %v", err)
	}

	for _, path := range []string{"/", "/v/internal", "/api", "/api.txt", "/skill"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(sessionCookie(srv))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d", path, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "template error") {
			t.Fatalf("%s: template error", path)
		}
	}
}

func TestCustomNotFoundPage(t *testing.T) {
	srv, handler := newTestServer(t)
	if _, _, _, err := srv.store.SaveFileWithPrivacy("internal", "index", "", []byte("<html><title>Internal</title><body>very-secret-body</body></html>"), true); err != nil {
		t.Fatalf("save private file: %v", err)
	}

	cases := []struct {
		name    string
		target  string
		cookie  bool
		private bool
	}{
		{name: "console route", target: "/missing-page"},
		{name: "missing preview", target: "/p/missing/index"},
		{name: "private preview unauthorized", target: "/p/internal/index", private: true},
		{name: "private preview tampered", target: "/p/internal/index?exp=9999999999&sig=bad", cookie: true, private: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			if tc.cookie {
				req.AddCookie(sessionCookie(srv))
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("expected 404, got %d", rec.Code)
			}
			body := rec.Body.String()
			if !strings.Contains(body, "这页文档不在这里") || !strings.Contains(body, "返回控制台") {
				t.Fatalf("expected custom 404 page, got %s", body)
			}
			if tc.private && strings.Contains(body, "very-secret-body") {
				t.Fatal("private preview content leaked into 404 page")
			}
		})
	}

	// Preview 404s must stay embeddable in the console iframe.
	req := httptest.NewRequest(http.MethodGet, "/p/internal/index", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Fatalf("expected SAMEORIGIN for preview 404, got %q", got)
	}
	if !strings.Contains(rec.Body.String(), "is-preview") {
		t.Fatal("expected preview 404 mode")
	}
}

func TestConsoleProjectPageUsesSignedPreviewPaths(t *testing.T) {
	srv, handler := newTestServer(t)
	if _, _, _, err := srv.store.SaveFileWithPrivacy("internal", "index", "", []byte("<html><head><title>Internal</title></head><body>private</body></html>"), true); err != nil {
		t.Fatalf("save private file: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v/internal", nil)
	req.AddCookie(sessionCookie(srv))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("project page: %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "data-toggle-private") || !strings.Contains(body, "设为公开") {
		t.Fatal("private project page is missing visibility toggle")
	}
	if !strings.Contains(body, "embed=1") || strings.Count(body, "sig=") < 2 {
		t.Fatalf("expected signed embed/bare preview paths in console, got %s", body)
	}
}
