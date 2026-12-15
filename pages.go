package main

import (
	"bytes"
	"fmt"
	stdhtml "html"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

type fileView struct {
	Name         string
	Title        string
	Path         string
	URL          string
	BarePath     string
	EmbedPath    string
	SizeLabel    string
	UpdatedLabel string
}

type projectView struct {
	Slug         string
	Name         string
	Initial      string
	Tone         int
	Private      bool
	FileCount    int
	More         int
	Files        []fileView
	UpdatedLabel string
	URL          string
}

type indexPageData struct {
	BaseURL      string
	User         string
	Projects     []projectView
	ProjectCount int
	FileCount    int
	UpdatedLabel string
}

type projectPageData struct {
	Project  projectView
	User     string
	Selected *fileView
	Prompt   string
}

type skillPageData struct {
	BaseURL string
	User    string
	Skill   string
}

type apiPageData struct {
	BaseURL      string
	User         string
	Version      string
	SignedURLTTL string
}

type loginPageData struct {
	Next     string
	Username string
	Error    string
}

type notFoundPageData struct {
	BaseURL string
	User    string
	Preview bool
}

func (s *server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		s.renderNotFound(w, r)
		return
	}
	if !s.requireConsolePage(w, r) {
		return
	}
	projects, err := s.store.ListProjects()
	if err != nil {
		http.Error(w, "failed to load projects", http.StatusInternalServerError)
		return
	}

	base := s.publicURL(r)
	data := indexPageData{BaseURL: base, User: s.currentUser(r)}
	var newest time.Time
	for _, p := range projects {
		s.fillProjectURLs(p, base)
		pv := s.buildProjectView(p, base)
		data.Projects = append(data.Projects, pv)
		data.FileCount += p.FileCount
		if p.UpdatedAt.After(newest) {
			newest = p.UpdatedAt
		}
	}
	data.ProjectCount = len(projects)
	data.UpdatedLabel = timeAgo(newest)
	s.render(w, r, "index.html", data)
}

func (s *server) handleProjectPage(w http.ResponseWriter, r *http.Request) {
	if !s.requireConsolePage(w, r) {
		return
	}
	slug := strings.ToLower(r.PathValue("project"))
	p, err := s.store.GetProject(slug)
	if err != nil {
		s.renderNotFound(w, r)
		return
	}

	base := s.publicURL(r)
	s.fillProjectURLs(p, base)
	pv := s.buildProjectView(p, base)

	var selected *fileView
	if requested := strings.TrimSpace(r.URL.Query().Get("file")); requested != "" {
		wanted := normalizeFileName(requested)
		for i := range pv.Files {
			if pv.Files[i].Name == wanted {
				selected = &pv.Files[i]
				break
			}
		}
	}
	if selected == nil && len(pv.Files) > 0 {
		for i := range pv.Files {
			if pv.Files[i].Name == "index" {
				selected = &pv.Files[i]
				break
			}
		}
	}
	if selected == nil && len(pv.Files) > 0 {
		selected = &pv.Files[0]
	}

	prompt := fmt.Sprintf(
		"帮我把这份文档发布到 html-preview 控制台：\n服务地址：%s\n项目：%s（%s%s）\n\n请生成自包含的 HTML 并上传到该项目，最后返回项目控制台链接和文件预览链接。\nAPI Key 从环境变量 HTML_PREVIEW_API_KEY 或当前项目 .env 的 API_KEY 读取。",
		base, p.Slug, p.Name, privacyPromptSuffix(p.Private),
	)

	data := projectPageData{
		Project:  pv,
		User:     s.currentUser(r),
		Selected: selected,
		Prompt:   prompt,
	}
	s.render(w, r, "project.html", data)
}

func (s *server) handleSkillPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "skill.html", skillPageData{
		BaseURL: s.publicURL(r),
		User:    s.currentUser(r),
		Skill:   s.skillFor(r),
	})
}

func (s *server) handleAPIPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "api.html", apiPageData{
		BaseURL:      s.publicURL(r),
		User:         s.currentUser(r),
		Version:      version,
		SignedURLTTL: s.signedURLTTL().String(),
	})
}

func privacyPromptSuffix(private bool) string {
	if private {
		return "，私有项目"
	}
	return ""
}

func (s *server) renderNotFound(w http.ResponseWriter, r *http.Request) {
	s.renderNotFoundPage(w, r, false)
}

// renderPreviewNotFound is used for missing or unauthorized preview URLs. It
// keeps the same generic 404 page and can be embedded in the console iframe.
func (s *server) renderPreviewNotFound(w http.ResponseWriter, r *http.Request) {
	s.renderNotFoundPage(w, r, true)
}

func (s *server) renderNotFoundPage(w http.ResponseWriter, r *http.Request, preview bool) {
	var buf bytes.Buffer
	data := notFoundPageData{
		BaseURL: s.publicURL(r),
		User:    s.currentUser(r),
		Preview: preview,
	}
	if err := s.templates.ExecuteTemplate(&buf, "404.html", data); err != nil {
		log.Printf("render 404.html: %v", err)
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if preview {
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "no-referrer")
	} else {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
	}
	w.WriteHeader(http.StatusNotFound)
	_, _ = buf.WriteTo(w)
}

func (s *server) render(w http.ResponseWriter, r *http.Request, name string, data any) {
	s.renderWithStatus(w, r, name, data, http.StatusOK)
}

func (s *server) renderWithStatus(w http.ResponseWriter, r *http.Request, name string, data any, status int) {
	var buf bytes.Buffer
	if err := s.templates.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("render %s: %v", name, err)
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func (s *server) buildProjectView(p *Project, base string) projectView {
	pv := projectView{
		Slug:         p.Slug,
		Name:         p.Name,
		Initial:      initialOf(p.Name),
		Tone:         toneOf(p.Slug),
		Private:      p.Private,
		FileCount:    p.FileCount,
		UpdatedLabel: timeAgo(p.UpdatedAt),
		URL:          base + "/v/" + p.Slug,
		Files:        make([]fileView, 0, p.FileCount),
	}
	if p.FileCount > 5 {
		pv.More = p.FileCount - 5
	}
	exp := time.Now().Add(s.signedURLTTL()).Unix()
	for _, f := range p.Files {
		barePath := f.Path + "?bare=1"
		embedPath := f.Path + "?embed=1"
		if p.Private {
			barePath = s.signedPreviewPathAt(p.Slug, f.Name, exp, url.Values{"bare": {"1"}})
			embedPath = s.signedPreviewPathAt(p.Slug, f.Name, exp, url.Values{"embed": {"1"}})
		}
		pv.Files = append(pv.Files, fileView{
			Name:         f.Name,
			Title:        f.Title,
			Path:         f.Path,
			URL:          f.URL,
			BarePath:     barePath,
			EmbedPath:    embedPath,
			SizeLabel:    humanSize(f.Size),
			UpdatedLabel: timeAgo(f.UpdatedAt),
		})
	}
	return pv
}

func initialOf(name string) string {
	for _, r := range strings.TrimSpace(name) {
		return string(unicode.ToUpper(r))
	}
	return "?"
}

func toneOf(slug string) int {
	var sum int
	for _, r := range slug {
		sum = (sum*31 + int(r)) % 997
	}
	return sum % 6
}

func timeAgo(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%d 天前", int(d.Hours()/24))
	default:
		return t.Local().Format("2006-01-02")
	}
}

func humanSize(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	div, exp := int64(unit), 0
	for n := size / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(size)/float64(div), "KMGTPE"[exp])
}

func injectProjectNav(content []byte, p *Project, current string) []byte {
	var b strings.Builder
	b.WriteString(previewNavStyle)
	b.WriteString(`<details id="hp-preview-nav">`)
	b.WriteString(`<summary><span class="hp-mark">◫</span><span class="hp-project">`)
	b.WriteString(stdhtml.EscapeString(p.Name))
	b.WriteString(`</span><span class="hp-count">`)
	b.WriteString(fmt.Sprintf("%d", p.FileCount))
	b.WriteString(`</span></summary>`)
	b.WriteString(`<div class="hp-panel">`)
	b.WriteString(`<div class="hp-head"><span>项目文件</span><a href="/v/`)
	b.WriteString(stdhtml.EscapeString(p.Slug))
	b.WriteString(`" target="_top">控制台 ↗</a></div>`)
	for _, f := range p.Files {
		b.WriteString(`<a class="hp-item`)
		if f.Name == current {
			b.WriteString(` is-current`)
		}
		b.WriteString(`" href="`)
		b.WriteString(stdhtml.EscapeString(f.Path))
		b.WriteString(`" title="`)
		b.WriteString(stdhtml.EscapeString(f.Title))
		b.WriteString(`"><span class="hp-name">`)
		b.WriteString(stdhtml.EscapeString(f.Title))
		b.WriteString(`</span>`)
		if f.Name == current {
			b.WriteString(`<span class="hp-tag">当前</span>`)
		}
		b.WriteString(`</a>`)
	}
	b.WriteString(`</div></details>`)
	snippet := []byte(b.String())

	lower := bytes.ToLower(content)
	if idx := bytes.LastIndex(lower, []byte("</body>")); idx >= 0 {
		out := make([]byte, 0, len(content)+len(snippet)+2)
		out = append(out, content[:idx]...)
		out = append(out, '\n')
		out = append(out, snippet...)
		out = append(out, '\n')
		out = append(out, content[idx:]...)
		return out
	}
	out := make([]byte, 0, len(content)+len(snippet)+1)
	out = append(out, content...)
	out = append(out, '\n')
	out = append(out, snippet...)
	return out
}

const previewNavStyle = `<style>
#hp-preview-nav{position:fixed;right:16px;bottom:16px;z-index:2147483647;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"PingFang SC","Microsoft YaHei",sans-serif;font-size:13px;line-height:1.45;color:#111827;text-align:left;direction:ltr}
#hp-preview-nav *{box-sizing:border-box}
#hp-preview-nav summary{list-style:none;cursor:pointer;display:flex;align-items:center;gap:8px;padding:9px 13px;background:rgba(17,24,39,.92);color:#fff;border-radius:999px;box-shadow:0 8px 28px rgba(0,0,0,.24);font-weight:600;user-select:none;max-width:76vw}
#hp-preview-nav summary::-webkit-details-marker{display:none}
#hp-preview-nav summary:hover{background:#111827}
#hp-preview-nav .hp-mark{font-size:14px;opacity:.9}
#hp-preview-nav .hp-project{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
#hp-preview-nav .hp-count{flex:none;background:rgba(255,255,255,.18);border-radius:999px;padding:1px 7px;font-size:11px}
#hp-preview-nav .hp-panel{position:absolute;right:0;bottom:calc(100% + 10px);width:300px;max-height:min(420px,60vh);overflow:auto;background:#fff;border:1px solid #e5e7eb;border-radius:14px;box-shadow:0 20px 60px rgba(0,0,0,.22);padding:8px}
#hp-preview-nav .hp-head{display:flex;align-items:center;justify-content:space-between;padding:6px 8px 8px;color:#6b7280;font-size:11px;letter-spacing:.04em;text-transform:uppercase}
#hp-preview-nav .hp-head a{color:#4f46e5;text-decoration:none;font-size:12px;letter-spacing:0;text-transform:none}
#hp-preview-nav .hp-item{display:flex;align-items:center;justify-content:space-between;gap:10px;padding:8px 10px;border-radius:9px;text-decoration:none;color:#111827}
#hp-preview-nav .hp-item:hover{background:#f3f4f6}
#hp-preview-nav .hp-item.is-current{background:#eef2ff;color:#3730a3}
#hp-preview-nav .hp-name{font-weight:600;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
#hp-preview-nav .hp-tag{flex:none;font-size:10px;color:#6b7280;background:#f3f4f6;border-radius:999px;padding:2px 7px}
</style>`
