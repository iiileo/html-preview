package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	sessionCookieName = "hp_console"
	sessionTTL        = 7 * 24 * time.Hour
	loginWindow       = 10 * time.Minute
	loginMaxFailures  = 8
)

type loginAttempt struct {
	count int
	since time.Time
}

type sessionPayload struct {
	User string `json:"u"`
	Exp  int64  `json:"e"`
}

func deriveSessionSecret(cfg config) string {
	sum := sha256.Sum256([]byte("html-preview-session\x00" + cfg.ConsoleUser + "\x00" + cfg.ConsolePass + "\x00" + cfg.APIKey))
	return hex.EncodeToString(sum[:])
}

func (s *server) consoleAuthEnabled() bool {
	return s.cfg.ConsoleUser != "" && s.cfg.ConsolePass != ""
}

func (s *server) validAPIKey(r *http.Request) bool {
	key := requestAPIKey(r)
	return subtle.ConstantTimeCompare([]byte(key), []byte(s.cfg.APIKey)) == 1
}

// requireAPIOrSession lets agents in with an API key, and lets a logged-in
// console user perform the same operations without typing the key again.
func (s *server) requireAPIOrSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Open mode: no console credentials configured. This keeps local/legacy
		// setups working; production deployments should always configure login.
		if !s.consoleAuthEnabled() {
			next(w, r)
			return
		}
		if s.validAPIKey(r) {
			next(w, r)
			return
		}
		if _, ok := s.sessionUser(r); ok {
			next(w, r)
			return
		}
		writeError(w, http.StatusUnauthorized, "authentication required")
	}
}

// requireConsolePage returns false after redirecting to the login page.
func (s *server) requireConsolePage(w http.ResponseWriter, r *http.Request) bool {
	if !s.consoleAuthEnabled() {
		return true
	}
	if _, ok := s.sessionUser(r); ok {
		return true
	}
	target := "/login"
	if next := r.URL.RequestURI(); next != "" && next != "/" {
		target += "?next=" + url.QueryEscape(next)
	}
	http.Redirect(w, r, target, http.StatusFound)
	return false
}

func (s *server) currentUser(r *http.Request) string {
	user, ok := s.sessionUser(r)
	if !ok {
		return ""
	}
	return user
}

func (s *server) sessionUser(r *http.Request) (string, bool) {
	if !s.consoleAuthEnabled() {
		return "", false
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || cookie.Value == "" {
		return "", false
	}
	payload, ok := s.verifySessionToken(cookie.Value)
	if !ok {
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(payload.User), []byte(s.cfg.ConsoleUser)) != 1 {
		return "", false
	}
	if payload.Exp < time.Now().Unix() {
		return "", false
	}
	return payload.User, true
}

func (s *server) signSessionToken(user string) string {
	payload := sessionPayload{User: user, Exp: time.Now().Add(sessionTTL).Unix()}
	data, _ := json.Marshal(payload)
	body := base64.RawURLEncoding.EncodeToString(data)
	mac := hmac.New(sha256.New, []byte(s.cfg.SessionSecret))
	mac.Write([]byte(body))
	signature := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return body + "." + signature
}

func (s *server) verifySessionToken(token string) (sessionPayload, bool) {
	var payload sessionPayload
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return payload, false
	}
	mac := hmac.New(sha256.New, []byte(s.cfg.SessionSecret))
	mac.Write([]byte(parts[0]))
	expected := mac.Sum(nil)
	actual, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || subtle.ConstantTimeCompare(expected, actual) != 1 {
		return payload, false
	}
	data, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(data, &payload) != nil {
		return payload, false
	}
	if payload.User == "" || payload.Exp < time.Now().Unix() {
		return payload, false
	}
	return payload, true
}

func (s *server) setSessionCookie(w http.ResponseWriter, r *http.Request, user string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    s.signSessionToken(user),
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		Expires:  time.Now().Add(sessionTTL),
		HttpOnly: true,
		Secure:   s.requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   s.requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *server) requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto := r.Header.Get("X-Forwarded-Proto")
	if i := strings.Index(proto, ","); i >= 0 {
		proto = proto[:i]
	}
	if strings.EqualFold(strings.TrimSpace(proto), "https") {
		return true
	}
	if strings.HasPrefix(s.cfg.BaseURL, "https://") {
		baseHost := strings.TrimPrefix(s.cfg.BaseURL, "https://")
		if i := strings.IndexByte(baseHost, '/'); i >= 0 {
			baseHost = baseHost[:i]
		}
		return strings.EqualFold(baseHost, r.Host)
	}
	return false
}

func safeNext(next string) string {
	next = strings.TrimSpace(next)
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/login") {
		return "/"
	}
	if strings.ContainsAny(next, "\\\r\n") {
		return "/"
	}
	return next
}

func clientIP(r *http.Request) string {
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		if first := strings.TrimSpace(strings.Split(forwarded, ",")[0]); first != "" {
			return first
		}
	}
	if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
		return realIP
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func (s *server) loginAllowed(ip string) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	now := time.Now()
	for key, attempt := range s.loginAttempts {
		if now.Sub(attempt.since) > loginWindow {
			delete(s.loginAttempts, key)
		}
	}
	attempt, ok := s.loginAttempts[ip]
	if !ok {
		return true
	}
	return attempt.count < loginMaxFailures
}

func (s *server) recordLoginFailure(ip string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	now := time.Now()
	attempt, ok := s.loginAttempts[ip]
	if !ok || now.Sub(attempt.since) > loginWindow {
		s.loginAttempts[ip] = &loginAttempt{count: 1, since: now}
		return
	}
	attempt.count++
}

func (s *server) clearLoginFailure(ip string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	delete(s.loginAttempts, ip)
}

func (s *server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if !s.consoleAuthEnabled() {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	next := safeNext(r.URL.Query().Get("next"))
	if _, ok := s.sessionUser(r); ok {
		http.Redirect(w, r, next, http.StatusFound)
		return
	}
	s.renderWithStatus(w, r, "login.html", loginPageData{Next: next}, http.StatusOK)
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.consoleAuthEnabled() {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		s.renderLoginError(w, r, http.StatusBadRequest, "请求格式不正确", "", "/")
		return
	}

	username := strings.TrimSpace(r.PostForm.Get("username"))
	password := r.PostForm.Get("password")
	next := safeNext(r.PostForm.Get("next"))
	ip := clientIP(r)

	if !s.loginAllowed(ip) {
		s.renderLoginError(w, r, http.StatusTooManyRequests, "尝试次数过多，请稍后再试", username, next)
		return
	}

	userOK := subtle.ConstantTimeCompare([]byte(username), []byte(s.cfg.ConsoleUser)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(password), []byte(s.cfg.ConsolePass)) == 1
	if !userOK || !passOK {
		s.recordLoginFailure(ip)
		s.renderLoginError(w, r, http.StatusUnauthorized, "账号或密码不正确", username, next)
		return
	}

	s.clearLoginFailure(ip)
	s.setSessionCookie(w, r, s.cfg.ConsoleUser)
	http.Redirect(w, r, next, http.StatusFound)
}

func (s *server) renderLoginError(w http.ResponseWriter, r *http.Request, status int, message, username, next string) {
	s.renderWithStatus(w, r, "login.html", loginPageData{
		Next:     next,
		Username: username,
		Error:    message,
	}, status)
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.clearSessionCookie(w, r)
	if s.consoleAuthEnabled() {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}
