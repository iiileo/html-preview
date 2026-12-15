package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": version,
	})
}

func (s *server) handleAPIDoc(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	base := s.publicURL(r)
	fmt.Fprintf(w, `html-preview v%s

控制台（账号密码登录）
  GET    %s/                         所有项目与 HTML
  GET    %s/v/{project}               项目详情 / 预览
  GET    %s/skill                    安装与复制 Skill
  GET    %s/api                      可读版 API 文档

发布（需要 X-API-Key）
  POST   /api/upload?project={project}&name={name}[&private=1]
         请求体为 HTML 原文；项目不存在时自动创建。private=1 会创建/切换为私有项目。
  POST   /api/projects/{project}/files?name={name}[&private=1]
  POST   /api/projects                JSON {"name":"...","slug":"...","private":true}
  PATCH  /api/projects/{project}      JSON {"private":true|false} 切换私有/公开
  DELETE /api/projects/{project}
  DELETE /api/projects/{project}/files/{name}

读取（需要 X-API-Key 或控制台登录态）
  GET    /api/projects
  GET    /api/projects/{project}
         私有项目的文件 url 会自动带上签名参数，有效期默认 %s（SIGNED_URL_TTL）。

预览
  GET    /p/{project}/{name}         公开项目可直接访问；私有项目仅支持控制台登录态
                                     或带 ?exp=&sig= 的签名链接，否则返回 404。
                                     追加 ?bare=1 隐藏文件导航，?embed=1 供控制台 iframe 使用。
  GET    /skill.md                   下载 SKILL.md
%s`, version, base, base, base, base, s.signedURLTTL(), base)
}

func requestAPIKey(r *http.Request) string {
	if key := r.Header.Get("X-API-Key"); key != "" {
		return key
	}
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return r.URL.Query().Get("api_key")
}

func (s *server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.store.ListProjects()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list projects")
		return
	}

	base := s.publicURL(r)
	totalFiles := 0
	for _, p := range projects {
		s.fillProjectURLs(p, base)
		totalFiles += p.FileCount
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"projects": projects,
		"total":    len(projects),
		"files":    totalFiles,
	})
}

func (s *server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	slug := strings.ToLower(r.PathValue("project"))
	p, err := s.store.GetProject(slug)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "project not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load project")
		return
	}
	s.fillProjectURLs(p, s.publicURL(r))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, p)
}

func (s *server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		Name       string `json:"name"`
		Slug       string `json:"slug"`
		Private    *bool  `json:"private"`
		Visibility string `json:"visibility"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	private, err := parsePrivacy(req.Private, req.Visibility)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	name := strings.TrimSpace(req.Name)
	slug := strings.ToLower(strings.TrimSpace(req.Slug))
	if slug == "" {
		slug = slugify(name)
		if slug == "" {
			slug = "project-" + randomSuffix(6)
		}
	}
	if !isValidSlug(slug) {
		writeError(w, http.StatusBadRequest, ErrInvalidSlug.Error())
		return
	}
	if name == "" {
		name = slug
	}

	var p *Project
	var created bool
	if private != nil {
		p, created, err = s.store.CreateProjectWithPrivacy(slug, name, *private)
	} else {
		p, created, err = s.store.CreateProject(slug, name)
	}
	if err != nil {
		if errors.Is(err, ErrInvalidSlug) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to create project")
		return
	}
	base := s.publicURL(r)
	s.fillProjectURLs(p, base)

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{
		"created":    created,
		"project":    p,
		"consoleUrl": base + "/v/" + p.Slug,
	})
}

func (s *server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		Private    *bool  `json:"private"`
		Visibility string `json:"visibility"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		if errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	private, err := parsePrivacy(req.Private, req.Visibility)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if private == nil {
		writeError(w, http.StatusBadRequest, "private or visibility is required")
		return
	}

	slug := strings.ToLower(r.PathValue("project"))
	p, err := s.store.SetProjectPrivate(slug, *private)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "project not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to update project")
		return
	}
	s.fillProjectURLs(p, s.publicURL(r))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, p)
}

func (s *server) handleUpload(w http.ResponseWriter, r *http.Request) {
	slug := strings.ToLower(strings.TrimSpace(firstNonEmpty(
		r.URL.Query().Get("project"),
		r.Header.Get("X-Project"),
	)))
	if slug == "" {
		writeError(w, http.StatusBadRequest, "project is required: POST /api/upload?project=my-project&name=index")
		return
	}
	s.saveUpload(w, r, slug)
}

func (s *server) handleProjectUpload(w http.ResponseWriter, r *http.Request) {
	slug := strings.ToLower(r.PathValue("project"))
	s.saveUpload(w, r, slug)
}

func (s *server) saveUpload(w http.ResponseWriter, r *http.Request, slug string) {
	private, err := requestPrivacy(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := firstNonEmpty(
		r.URL.Query().Get("name"),
		r.URL.Query().Get("filename"),
		r.URL.Query().Get("file"),
		r.Header.Get("X-File-Name"),
		r.Header.Get("X-Filename"),
	)
	title := firstNonEmpty(
		r.URL.Query().Get("title"),
		r.Header.Get("X-Title"),
	)

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("html content is too large (max %d MiB)", maxUploadSize>>20))
			return
		}
		writeError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		writeError(w, http.StatusBadRequest, "html content is empty")
		return
	}

	var p *Project
	var f *File
	var created bool
	if private != nil {
		p, f, created, err = s.store.SaveFileWithPrivacy(slug, name, title, body, *private)
	} else {
		p, f, created, err = s.store.SaveFile(slug, name, title, body)
	}
	switch {
	case errors.Is(err, ErrInvalidSlug):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case errors.Is(err, ErrInvalidFileName):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "failed to save file")
		return
	}

	base := s.publicURL(r)
	s.fillProjectURLs(p, base)
	if p.Private {
		f.URL = base + s.signedPreviewPath(p.Slug, f.Name, s.signedURLTTL(), nil)
	} else {
		f.URL = base + f.Path
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{
		"created":     created,
		"project":     p.Slug,
		"projectName": p.Name,
		"private":     p.Private,
		"name":        f.Name,
		"title":       f.Title,
		"path":        f.Path,
		"url":         f.URL,
		"consoleUrl":  base + "/v/" + p.Slug + "?file=" + f.Name,
	})
}

func (s *server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	slug := strings.ToLower(r.PathValue("project"))
	if err := s.store.DeleteProject(slug); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "project not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to delete project")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	slug := strings.ToLower(r.PathValue("project"))
	name := normalizeFileName(r.PathValue("file"))
	if err := s.store.DeleteFile(slug, name); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "file not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to delete file")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handlePreview(w http.ResponseWriter, r *http.Request) {
	slug := strings.ToLower(r.PathValue("project"))
	name := normalizeFileName(r.PathValue("file"))

	p, err := s.store.GetProject(slug)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			s.renderPreviewNotFound(w, r)
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load project")
		return
	}
	if p.Private && !s.canViewPrivatePreview(r, slug, name) {
		s.renderPreviewNotFound(w, r)
		return
	}

	data, err := s.store.ReadFile(slug, name)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			s.renderPreviewNotFound(w, r)
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to read file")
		return
	}

	bare := r.URL.Query().Get("bare") == "1" || r.URL.Query().Get("embed") == "1"
	if !bare {
		pNav := *p
		if p.Private {
			// Signed viewers are not logged in, so every project nav link
			// needs its own signature to keep working across files.
			exp := time.Now().Add(s.signedURLTTL()).Unix()
			pNav.Files = append([]File(nil), p.Files...)
			for i := range pNav.Files {
				pNav.Files[i].Path = s.signedPreviewPathAt(p.Slug, pNav.Files[i].Name, exp, nil)
			}
		}
		data = injectProjectNav(data, &pNav, name)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *server) canViewPrivatePreview(r *http.Request, project, file string) bool {
	// Open mode (no console credentials) has no login gate anywhere, so keep
	// local setups working.
	if !s.consoleAuthEnabled() {
		return true
	}
	expRaw := r.URL.Query().Get("exp")
	sig := r.URL.Query().Get("sig")
	// When a request explicitly carries signature parameters, validate them
	// strictly instead of falling back to the console session. That way a
	// tampered or expired signed link fails even in a logged-in browser.
	if expRaw != "" || sig != "" {
		return s.validPreviewSignature(project, file, expRaw, sig)
	}
	_, ok := s.sessionUser(r)
	return ok
}

func requestPrivacy(r *http.Request) (*bool, error) {
	return parsePrivacyRaw(
		firstNonEmpty(r.URL.Query().Get("private"), r.Header.Get("X-Private")),
		firstNonEmpty(r.URL.Query().Get("visibility"), r.Header.Get("X-Visibility")),
	)
}

func parsePrivacyRaw(privateRaw, visibilityRaw string) (*bool, error) {
	var private *bool
	if raw := strings.ToLower(strings.TrimSpace(privateRaw)); raw != "" {
		switch raw {
		case "1", "true", "yes", "on", "private":
			v := true
			private = &v
		case "0", "false", "no", "off", "public":
			v := false
			private = &v
		default:
			return nil, errors.New("invalid private value: use 1 or 0")
		}
	}
	return parsePrivacy(private, visibilityRaw)
}

func parsePrivacy(private *bool, visibility string) (*bool, error) {
	var fromVisibility *bool
	switch strings.ToLower(strings.TrimSpace(visibility)) {
	case "":
	case "private":
		v := true
		fromVisibility = &v
	case "public":
		v := false
		fromVisibility = &v
	default:
		return nil, errors.New("invalid visibility: use private or public")
	}
	if private != nil && fromVisibility != nil && *private != *fromVisibility {
		return nil, errors.New("private and visibility conflict")
	}
	if private != nil {
		return private, nil
	}
	return fromVisibility, nil
}

func (s *server) handleLegacyPreview(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(r.PathValue("id"))
	if !legacyIDRe.MatchString(id) || !s.store.FileExists("legacy", id) {
		s.renderNotFound(w, r)
		return
	}
	http.Redirect(w, r, "/p/legacy/"+id+querySuffix(r.URL.RawQuery), http.StatusFound)
}

func (s *server) handleSkillDownload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="SKILL.md"`)
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, s.skillFor(r))
}

func (s *server) skillFor(r *http.Request) string {
	return strings.ReplaceAll(s.skillGuide, "{{BASE_URL}}", s.publicURL(r))
}

func (s *server) fillProjectURLs(p *Project, base string) {
	ttl := s.signedURLTTL()
	exp := time.Now().Add(ttl).Unix()
	for i := range p.Files {
		if p.Private {
			p.Files[i].URL = base + s.signedPreviewPathAt(p.Slug, p.Files[i].Name, exp, nil)
		} else {
			p.Files[i].URL = base + p.Files[i].Path
		}
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func querySuffix(raw string) string {
	if raw == "" {
		return ""
	}
	return "?" + raw
}
