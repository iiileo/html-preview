package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/url"
	"strconv"
	"time"
)

const defaultSignedURLTTL = 7 * 24 * time.Hour

func (s *server) signedURLTTL() time.Duration {
	if s.cfg.SignedURLTTL > 0 {
		return s.cfg.SignedURLTTL
	}
	return defaultSignedURLTTL
}

func (s *server) previewSignature(project, file string, exp int64) string {
	mac := hmac.New(sha256.New, []byte(s.cfg.SessionSecret))
	mac.Write([]byte("html-preview-signed-preview\x00"))
	mac.Write([]byte(project))
	mac.Write([]byte{0})
	mac.Write([]byte(file))
	mac.Write([]byte{0})
	mac.Write([]byte(strconv.FormatInt(exp, 10)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// signedPreviewPathAt returns a relative preview path signed for a specific
// project, file and expiry timestamp. Extra query parameters are preserved.
func (s *server) signedPreviewPathAt(project, file string, exp int64, extra url.Values) string {
	q := url.Values{}
	for key, values := range extra {
		for _, value := range values {
			q.Add(key, value)
		}
	}
	q.Set("exp", strconv.FormatInt(exp, 10))
	q.Set("sig", s.previewSignature(project, file, exp))
	return "/p/" + url.PathEscape(project) + "/" + url.PathEscape(file) + "?" + q.Encode()
}

func (s *server) signedPreviewPath(project, file string, ttl time.Duration, extra url.Values) string {
	return s.signedPreviewPathAt(project, file, time.Now().Add(ttl).Unix(), extra)
}

func (s *server) signedPreviewURL(base, project, file string, ttl time.Duration, extra url.Values) string {
	return base + s.signedPreviewPath(project, file, ttl, extra)
}

func (s *server) validPreviewSignature(project, file, expRaw, sig string) bool {
	if expRaw == "" || sig == "" {
		return false
	}
	exp, err := strconv.ParseInt(expRaw, 10, 64)
	if err != nil || exp < time.Now().Unix() {
		return false
	}
	expected := s.previewSignature(project, file, exp)
	return subtle.ConstantTimeCompare([]byte(sig), []byte(expected)) == 1
}
