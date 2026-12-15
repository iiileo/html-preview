package main

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	version       = "2.2.0"
	maxUploadSize = 10 << 20 // 10 MiB
)

//go:embed web
var webContent embed.FS

//go:embed skills/html-preview/SKILL.md
var skillMarkdown string

type config struct {
	Port          string
	APIKey        string
	StorageDir    string
	BaseURL       string
	ConsoleUser   string
	ConsolePass   string
	SessionSecret string
	SignedURLTTL  time.Duration
}

type server struct {
	cfg        config
	store      *Store
	templates  *template.Template
	static     http.Handler
	skillGuide string

	loginMu       sync.Mutex
	loginAttempts map[string]*loginAttempt
}

func main() {
	cfg := loadConfig()

	if err := os.MkdirAll(cfg.StorageDir, 0o755); err != nil {
		log.Fatalf("create storage dir: %v", err)
	}

	srv, err := newServer(cfg)
	if err != nil {
		log.Fatalf("init server: %v", err)
	}

	migrated, err := srv.store.MigrateLegacy()
	if err != nil {
		log.Printf("legacy migration: %v", err)
	}
	for _, item := range migrated {
		log.Printf("migrated legacy file: %s", item)
	}

	addr := ":" + cfg.Port
	log.Printf("html-preview %s listening on %s (storage=%s)", version, addr, cfg.StorageDir)
	if err := http.ListenAndServe(addr, withLogging(withRecovery(srv.routes()))); err != nil {
		log.Fatal(err)
	}
}

func loadConfig() config {
	cfg := config{
		Port:          envOr("PORT", "8080"),
		APIKey:        os.Getenv("API_KEY"),
		StorageDir:    envOr("STORAGE_DIR", "./data"),
		BaseURL:       strings.TrimRight(os.Getenv("BASE_URL"), "/"),
		ConsoleUser:   strings.TrimSpace(os.Getenv("CONSOLE_USERNAME")),
		ConsolePass:   os.Getenv("CONSOLE_PASSWORD"),
		SessionSecret: os.Getenv("SESSION_SECRET"),
		SignedURLTTL:  parseDurationEnv("SIGNED_URL_TTL", defaultSignedURLTTL),
	}
	if cfg.APIKey == "" {
		log.Fatal("API_KEY is required")
	}
	if cfg.ConsoleUser == "" || cfg.ConsolePass == "" {
		log.Fatal("CONSOLE_USERNAME and CONSOLE_PASSWORD are required")
	}
	if cfg.SessionSecret == "" {
		cfg.SessionSecret = deriveSessionSecret(cfg)
		log.Printf("SESSION_SECRET is not set; deriving one from console credentials and API_KEY")
	}
	return cfg
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func parseDurationEnv(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		return d
	}
	if seconds, err := strconv.Atoi(raw); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	log.Printf("invalid %s=%q; using default %s", key, raw, fallback)
	return fallback
}

func newServer(cfg config) (*server, error) {
	assets := assetVersion()
	templates, err := template.New("").Funcs(template.FuncMap{
		"consoleAuth": func() bool {
			return cfg.ConsoleUser != "" && cfg.ConsolePass != ""
		},
		"assetVersion": func() string { return assets },
	}).ParseFS(webContent, "web/*.html")
	if err != nil {
		return nil, err
	}

	staticFS, err := fs.Sub(webContent, "web/static")
	if err != nil {
		return nil, err
	}

	return &server{
		cfg:           cfg,
		store:         NewStore(cfg.StorageDir),
		templates:     templates,
		static:        http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))),
		skillGuide:    skillMarkdown,
		loginAttempts: make(map[string]*loginAttempt),
	}, nil
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", s.handleHealth)
	mux.Handle("GET /static/", cacheStatic(s.static))

	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /login", s.handleLogin)
	mux.HandleFunc("POST /logout", s.handleLogout)

	mux.HandleFunc("GET /", s.handleIndex)
	mux.HandleFunc("GET /v/{project}", s.handleProjectPage)
	mux.HandleFunc("GET /skill", s.handleSkillPage)
	mux.HandleFunc("GET /skill.md", s.handleSkillDownload)
	mux.HandleFunc("GET /api/skill", s.handleSkillDownload)
	mux.HandleFunc("GET /api", s.handleAPIPage)
	mux.HandleFunc("GET /api.txt", s.handleAPIDoc)

	mux.HandleFunc("GET /p/{id}", s.handleLegacyPreview)
	mux.HandleFunc("GET /p/{project}/{file}", s.handlePreview)

	mux.HandleFunc("GET /api/projects", s.requireAPIOrSession(s.handleListProjects))
	mux.HandleFunc("POST /api/projects", s.requireAPIOrSession(s.handleCreateProject))
	mux.HandleFunc("GET /api/projects/{project}", s.requireAPIOrSession(s.handleGetProject))
	mux.HandleFunc("PATCH /api/projects/{project}", s.requireAPIOrSession(s.handleUpdateProject))
	mux.HandleFunc("DELETE /api/projects/{project}", s.requireAPIOrSession(s.handleDeleteProject))
	mux.HandleFunc("POST /api/projects/{project}/files", s.requireAPIOrSession(s.handleProjectUpload))
	mux.HandleFunc("DELETE /api/projects/{project}/files/{file}", s.requireAPIOrSession(s.handleDeleteFile))
	mux.HandleFunc("POST /api/upload", s.requireAPIOrSession(s.handleUpload))

	return mux
}

func cacheStatic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Always revalidate. Console HTML is never cached, and a stale stylesheet
		// after an upgrade would otherwise make the whole UI look broken.
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

func assetVersion() string {
	h := sha256.New()
	for _, name := range []string{"web/static/app.css", "web/static/app.js", "web/static/favicon.svg"} {
		if data, err := fs.ReadFile(webContent, name); err == nil {
			h.Write(data)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		log.Printf("%s %s %d %s", r.Method, r.URL.Path, rw.status, time.Since(start).Round(time.Millisecond))
	})
}

func withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("panic serving %s %s: %v", r.Method, r.URL.Path, rec)
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func (s *server) publicURL(r *http.Request) string {
	if s.cfg.BaseURL != "" {
		return s.cfg.BaseURL
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "localhost:" + s.cfg.Port
	}
	return scheme + "://" + host
}
