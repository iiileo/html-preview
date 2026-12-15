# html-preview

给 AI 用的 HTML 文档中心：**按项目归档、统一控制台预览、一键安装 Skill**。

AI 生成 HTML 报告、方案、分析、原型后，可以直接发布到这里。一个项目可以包含多个 HTML 文件，文件之间可以互相跳转，所有项目和文档都会出现在控制台。

## 功能

- **按项目组织**：一个项目多个 HTML 文件，自动记录标题、大小、更新时间。
- **账号登录**：控制台使用环境变量配置的账号密码登录；登录后删除等操作不再输入 API Key。
- **公开 / 私有项目**：默认公开分享；创建时可指定 `private`，私有项目的预览链接只能通过控制台登录态或带签名的临时链接访问。
- **控制台**：`/` 查看所有项目和文档；`/v/{project}` 左侧文件列表 + 右侧实时预览，可切换项目私有/公开。
- **互相关联**：项目内文件可互相链接；独立预览页右下角自动带项目文件导航（`?bare=1` 可隐藏）。
- **自动建项目**：上传时项目不存在会自动创建。
- **Skill 复制**：`/skill` 页面一键复制 `SKILL.md`，或让 AI 直接安装，之后自动发布文档。
- **API 文档**：`/api` 提供带示例的接口文档，`/api.txt` 保留纯文本版本。
- **向后兼容**：旧版 `data/{id}.html` 会启动时自动迁移到 `legacy` 项目，旧链接 302 跳转。

## 快速启动

```bash
cp .env.example .env
# 编辑 .env：
# - API_KEY：AI / 脚本调用接口的密钥
# - CONSOLE_USERNAME / CONSOLE_PASSWORD：控制台登录账号密码
# - BASE_URL：对外访问地址

docker compose up -d --build
```

默认监听 `http://localhost:8080`。打开站点根路径会先进入登录页。

### 使用 GHCR 镜像

推送到 `main` 或打 `v*` tag 后，GitHub Actions 会自动构建并发布多架构镜像（`linux/amd64`、`linux/arm64`）到 GHCR：

```bash
docker pull ghcr.io/iiileo/html-preview:latest
```

或用 compose 直接拉镜像（不本地 build）：

```bash
cp .env.example .env
# 编辑 .env 后：
docker compose -f docker-compose.yml -f docker-compose.ghcr.yml up -d --no-build
```

发布版本时打 tag 即可，例如：

```bash
git tag v1.0.0
git push origin v1.0.0
```

本地开发：

```bash
export API_KEY=dev-key
export CONSOLE_USERNAME=admin
export CONSOLE_PASSWORD=dev-console-password
export BASE_URL=http://localhost:8080
go run .
```

## 控制台

| 路径 | 说明 |
|------|------|
| `/login` | 控制台登录 |
| `/` | 所有项目、文档数量、搜索、文件快捷入口（需登录） |
| `/v/{project}` | 项目工作区：文件列表 + iframe 预览（需登录） |
| `/p/{project}/{file}` | HTML 预览，自动注入项目文件导航（公开项目可分享；私有项目需登录控制台或带签名链接） |
| `/skill` | Skill 安装说明、复制完整 `SKILL.md` |
| `/api` | 带示例的 API 文档 |
| `/api.txt` | 纯文本 API 速查 |

控制台页面需要账号密码登录；登录后删除项目和文件直接使用会话，无需再次输入 API Key。API / AI 调用仍使用 `API_KEY`，列表接口也接受控制台登录态。HTML 内容会以同源方式渲染，请只发布可信内容，或把服务部署在受控环境中。

### 私有项目与签名链接

- 新项目默认公开；创建或上传时传 `private=1`（JSON 用 `"private": true` 或 `"visibility": "private"`）即可创建私有项目，已有项目会在显式传参时切换可见性。
- 私有项目的 `/p/{project}/{file}` 只接受两种访问方式：
  1. 控制台登录态（浏览器 Cookie）；
  2. 带 `exp` 和 `sig` 参数的签名链接，例如 `/p/internal-report/index?exp=1760000000&sig=...`。
- 未授权、签名错误、签名过期、签名与文件不匹配时均返回 `404`。
- 只要 URL 显式带有 `exp` 或 `sig` 参数，就会严格校验签名；篡改或过期的签名即使浏览器已登录控制台也会返回 `404`。不带签名参数的裸链接仍可用控制台登录态访问。
- 签名绑定项目、文件名和过期时间（HMAC-SHA256），默认有效期 7 天，可通过 `SIGNED_URL_TTL` 调整。
- API 的列表 / 项目详情 / 上传响应中，私有文件的 `url` 会自动是签名链接；控制台项目页的「复制链接」也会复制签名链接，并在 iframe/新窗口预览中使用签名地址。
- 私有项目预览页自动注入的项目导航链接也会带签名；托管 HTML 中自己写的 `/p/...` 互链若要在未登录状态打开，请使用签名链接或依赖控制台登录。

## Skill：让 AI 自动发布

Skill 源文件在 [`skills/html-preview/SKILL.md`](skills/html-preview/SKILL.md)，服务端也会在 `/skill.md` 输出一份（自动写入当前服务地址）。

控制台 `/skill` 页面优先提供 **「复制安装提示」**：一段直接发给 AI 的自然语言指令，包含当前服务地址，AI 会自己下载并安装 Skill。下方仍保留手动安装命令。

OpenCode：

```bash
mkdir -p ~/.config/opencode/skills/html-preview
curl -fsSL http://localhost:8080/skill.md -o ~/.config/opencode/skills/html-preview/SKILL.md
```

Claude Code：

```bash
mkdir -p ~/.claude/skills/html-preview
curl -fsSL http://localhost:8080/skill.md -o ~/.claude/skills/html-preview/SKILL.md
```

配置环境变量（AI 也会尝试从当前项目 `.env` 的 `API_KEY` 读取）：

```bash
export HTML_PREVIEW_URL=http://localhost:8080
export HTML_PREVIEW_API_KEY=<你的 API_KEY>
```

安装后直接对 AI 说：

> 把这份竞品分析做成 HTML 报告，放到 market-research 项目里。

AI 会生成页面、上传、返回项目链接和文件预览链接。

## API

API / AI 使用以下任一方式鉴权；控制台登录态也可以直接调用这些接口（浏览器自动携带会话 Cookie）：

- Header：`X-API-Key: <key>`
- Header：`Authorization: Bearer <key>`
- Query：`?api_key=<key>`

列表接口 `/api/projects`、`/api/projects/{project}` 同样需要凭据；公开项目的预览页 `/p/...` 公开方便分享，私有项目只接受控制台登录态或签名链接（不接受 API Key 直接访问预览页）。

### 发布 / 更新 HTML

`POST /api/upload?project={project}&name={file}`

请求体直接传 HTML 原文。项目不存在时自动创建；同名文件会覆盖更新。

```bash
curl -sS -X POST 'http://localhost:8080/api/upload?project=market-research&name=index' \
  -H 'X-API-Key: change-me' \
  -H 'Content-Type: text/html; charset=utf-8' \
  --data-binary @index.html
```

也可以把项目写在路径里：

```bash
curl -sS -X POST 'http://localhost:8080/api/projects/market-research/files?name=summary' \
  -H 'X-API-Key: change-me' \
  --data-binary @summary.html
```

成功响应：

```json
{
  "created": true,
  "project": "market-research",
  "projectName": "2026 竞品分析",
  "private": false,
  "name": "index",
  "title": "2026 竞品分析",
  "path": "/p/market-research/index",
  "url": "http://localhost:8080/p/market-research/index",
  "consoleUrl": "http://localhost:8080/v/market-research?file=index"
}
```

创建私有项目只需加 `&private=1`（或 `&visibility=private`）：

```bash
curl -sS -X POST 'http://localhost:8080/api/upload?project=internal-report&name=index&private=1' \
  -H 'X-API-Key: change-me' \
  -H 'Content-Type: text/html; charset=utf-8' \
  --data-binary @index.html
```

返回的 `url` 已经是带签名的临时链接，可直接交给用户；`consoleUrl` 仍需登录控制台。已有项目上传时不传 `private` 会保持原可见性。

### 创建 / 重命名项目

`POST /api/projects`

```bash
curl -sS -X POST 'http://localhost:8080/api/projects' \
  -H 'X-API-Key: change-me' \
  -H 'Content-Type: application/json' \
  -d '{"name":"竞品分析","slug":"market-research","private":true}'
```

`slug` 可省略，会自动从 `name` 生成；已存在时复用项目，传入新 `name` 可更新显示名。`private` 可省略（新项目默认公开；已存在项目保持原可见性），也支持 `"visibility":"private"` / `"public"`。

### 切换私有 / 公开

`PATCH /api/projects/{project}`

```bash
curl -sS -X PATCH 'http://localhost:8080/api/projects/market-research' \
  -H 'X-API-Key: change-me' \
  -H 'Content-Type: application/json' \
  -d '{"private":true}'
```

响应返回更新后的项目 JSON（私有项目的文件 `url` 为签名链接）。

### 查看

```bash
# 所有项目（含文件列表、绝对地址）
curl -sS http://localhost:8080/api/projects \
  -H 'X-API-Key: change-me'

# 单个项目
curl -sS http://localhost:8080/api/projects/market-research \
  -H 'X-API-Key: change-me'
```

### 删除

```bash
curl -sS -X DELETE http://localhost:8080/api/projects/market-research/files/summary \
  -H 'X-API-Key: change-me'

curl -sS -X DELETE http://localhost:8080/api/projects/market-research \
  -H 'X-API-Key: change-me'
```

### 其他

- `GET /p/{project}/{file}`：预览 HTML；`?bare=1` 隐藏导航；`?embed=1` 供控制台 iframe 使用；私有项目需登录控制台或带 `?exp=&sig=` 签名参数。
- `GET /skill.md` / `GET /api/skill`：下载当前服务对应的 `SKILL.md`。
- `GET /health`：健康检查。

## 命名规则

- 项目 slug / 文件名：小写英文、数字、`-`、`_`、`.`，项目不超过 64 字符，文件不超过 80 字符。
- 文件名无需 `.html`，默认 `index`，例如 `index`、`summary`、`architecture`。
- 控制台标题优先取 HTML 的 `<title>`，没有则使用文件名。
- 自动创建项目时，项目显示名优先取第一份文档的 `<title>`；也可以用 `POST /api/projects` 显式命名。
- 单文件上限 10 MiB。

## 数据目录

```text
data/
  market-research/
    project.json              # 项目名、私有标记、创建时间
    files/
      index.html
      summary.html
  legacy/
    files/
      d2d4327462ea49a1.html   # 旧版扁平文件自动迁移到这里
```

## 环境变量

| 变量 | 说明 | 默认 |
|------|------|------|
| `API_KEY` | API / AI 调用密钥（必填） | — |
| `CONSOLE_USERNAME` | 控制台登录账号（必填） | — |
| `CONSOLE_PASSWORD` | 控制台登录密码（必填） | — |
| `SESSION_SECRET` | 会话 Cookie 与签名链接的签名密钥，建议 32 字节以上随机值 | 空（从账号密码 + `API_KEY` 派生） |
| `SIGNED_URL_TTL` | 私有项目签名预览链接有效期（Go duration 或秒数） | `168h`（7 天） |
| `PORT` | 监听端口 | `8080` |
| `STORAGE_DIR` | 数据目录 | `./data` |
| `BASE_URL` | 对外访问地址，用于 API 返回绝对链接和 Skill 安装命令 | 空（按请求推断） |

## AI 调用速览

```text
POST {BASE_URL}/api/upload?project=my-project&name=index
X-API-Key: <key>
Content-Type: text/html

<!DOCTYPE html><html><head><title>文档标题</title></head>...</html>
```

返回 JSON 中的 `url` 是预览链接（私有项目为签名链接），`consoleUrl` 是项目控制台链接。页面中可以用 `/p/<project>/<file>` 互相链接。
