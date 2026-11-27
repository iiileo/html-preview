package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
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
  POST   /api/upload?project={project}&name={name}
         请求体为 HTML 原文；项目不存在时自动创建。
  POST   /api/projects/{project}/files?name={name}
  POST   /api/projects                JSON {"name":"...","slug":"..."}
  DELETE /api/projects/{project}
  DELETE /api/projects/{project}/files/{name}

读取（需要 X-API-Key 或控制台登录态）
  GET    /api/projects
  GET    /api/projects/{project}

公开
  GET    /p/{project}/{name}         预览 HTML（追加 ?bare=1 隐藏文件导航）
  GET    /skill.md                   下载 SKILL.md
%s`, version, base, base, base, base, base)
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
		fillProjectURLs(p, base)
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
	fillProjectURLs(p, s.publicURL(r))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, p)
}

func (s *server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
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

	p, created, err := s.store.CreateProject(slug, name)
	if err != nil {
		if errors.Is(err, ErrInvalidSlug) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to create project")
		return
	}
	base := s.publicURL(r)
	fillProjectURLs(p, base)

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

	p, f, created, err := s.store.SaveFile(slug, name, title, body)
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
	fillProjectURLs(p, base)
	f.URL = base + f.Path

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{
		"created":     created,
		"project":     p.Slug,
		"projectName": p.Name,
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
	data, err := s.store.ReadFile(slug, name)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to read file")
		return
	}

	bare := r.URL.Query().Get("bare") == "1" || r.URL.Query().Get("embed") == "1"
	if !bare {
		if p, err := s.store.GetProject(slug); err == nil {
			data = injectProjectNav(data, p, name)
		}
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *server) handleLegacyPreview(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(r.PathValue("id"))
	if !legacyIDRe.MatchString(id) || !s.store.FileExists("legacy", id) {
		http.NotFound(w, r)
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

func fillProjectURLs(p *Project, base string) {
	for i := range p.Files {
		p.Files[i].URL = base + p.Files[i].Path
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
