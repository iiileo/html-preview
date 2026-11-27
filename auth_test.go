package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) (*server, http.Handler) {
	t.Helper()
	srv, err := newServer(config{
		Port:          "0",
		APIKey:        "api-test-key",
		StorageDir:    t.TempDir(),
		BaseURL:       "http://example.test",
		ConsoleUser:   "admin",
		ConsolePass:   "console-secret",
		SessionSecret: "session-test-secret",
	})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	return srv, srv.routes()
}

func sessionCookie(srv *server) *http.Cookie {
	return &http.Cookie{Name: sessionCookieName, Value: srv.signSessionToken(srv.cfg.ConsoleUser)}
}

func TestConsoleRequiresLogin(t *testing.T) {
	srv, handler := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected redirect, got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Fatalf("unexpected login redirect %q", loc)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(sessionCookie(srv))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected console 200, got %d", rec.Code)
	}

	// Preview pages stay public for sharing.
	if _, _, _, err := srv.store.SaveFile("demo", "index", "", []byte("<html><title>Demo</title><body>ok</body></html>")); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	req = httptest.NewRequest(http.MethodGet, "/p/demo/index", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected public preview 200, got %d", rec.Code)
	}
}

func TestLoginFlow(t *testing.T) {
	srv, handler := newTestServer(t)
	if _, _, err := srv.store.CreateProject("demo", "Demo"); err != nil {
		t.Fatalf("create project: %v", err)
	}

	form := url.Values{"username": {"admin"}, "password": {"wrong"}, "next": {"/v/demo"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", rec.Code)
	}

	form.Set("password", "console-secret")
	req = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/v/demo" {
		t.Fatalf("unexpected login response: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	var session *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == sessionCookieName {
			session = cookie
		}
	}
	if session == nil || session.Value == "" {
		t.Fatal("session cookie was not set")
	}
	if !session.HttpOnly {
		t.Fatal("session cookie must be HttpOnly")
	}

	req = httptest.NewRequest(http.MethodGet, "/v/demo", nil)
	req.AddCookie(session)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected authenticated project page 200, got %d", rec.Code)
	}
}

func TestAPIAcceptsKeyOrSession(t *testing.T) {
	srv, handler := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without credentials, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	req.Header.Set("X-API-Key", srv.cfg.APIKey)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with API key, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/projects", strings.NewReader(`{"name":"Session Project","slug":"session-project"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(sessionCookie(srv))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected session-authenticated create 201, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/projects/session-project", nil)
	req.AddCookie(sessionCookie(srv))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected session-authenticated delete 204, got %d", rec.Code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	_, handler := newTestServer(t)

	for i := 0; i < loginMaxFailures; i++ {
		form := url.Values{"username": {"admin"}, "password": {"bad"}}
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "203.0.113.9:41000"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i+1, rec.Code)
		}
	}

	form := url.Values{"username": {"admin"}, "password": {"console-secret"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "203.0.113.9:41000"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after too many failures, got %d", rec.Code)
	}
}

func TestSessionRejectsTampering(t *testing.T) {
	srv, _ := newTestServer(t)
	token := srv.signSessionToken("admin")
	if _, ok := srv.verifySessionToken(token); !ok {
		t.Fatal("valid token did not verify")
	}
	if _, ok := srv.verifySessionToken(token + "x"); ok {
		t.Fatal("tampered token verified")
	}

	other := &server{cfg: config{ConsoleUser: "admin", ConsolePass: "x", SessionSecret: "different"}}
	if _, ok := other.verifySessionToken(token); ok {
		t.Fatal("token verified with another secret")
	}
}
