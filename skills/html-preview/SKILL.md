---
name: html-preview
description: 把 AI 生成的 HTML 文档发布到 html-preview 控制台，按项目归档并返回可访问的预览链接。当用户要求生成、保存、发布或分享 HTML 报告、方案、分析、原型、说明文档、仪表盘，或提到 html-preview / 预览链接 / 文档控制台时，使用这个 skill。
---

# html-preview：把 HTML 文档发布到控制台

html-preview 是一个按项目归档的 HTML 文档中心。每个项目可以包含多个 HTML 文件，所有文件会出现在控制台，并且可以在预览页右下角互相跳转。

## 何时使用

满足以下任一情况时使用：

- 用户要求把报告、方案、分析、原型、说明、复盘等做成 HTML 页面。
- 用户要求把已生成的 HTML 保存、发布、上线、分享或生成预览链接。
- 用户提到 html-preview、文档控制台、预览服务。
- 你需要交付一个可点击浏览的网页，而不只是聊天里的代码块。

## 连接信息

- 服务地址（安装时写入）：`{{BASE_URL}}`
- 写操作鉴权：请求头 `X-API-Key: <API Key>`
- API Key 的获取顺序：
  1. 环境变量 `HTML_PREVIEW_API_KEY`
  2. 当前项目 `.env` 中的 `API_KEY`
  3. 询问用户
- 服务地址优先使用环境变量 `HTML_PREVIEW_URL`，否则使用上面的服务地址。
- 不要在输出中打印 API Key，也不要写进 HTML。

如果环境变量缺失，可以先尝试从当前目录的 `.env` 读取（仅当文件存在）：

```bash
export HTML_PREVIEW_URL="${HTML_PREVIEW_URL:-{{BASE_URL}}}"
export HTML_PREVIEW_API_KEY="${HTML_PREVIEW_API_KEY:-$(grep -E '^API_KEY=' .env 2>/dev/null | head -n1 | cut -d= -f2- | tr -d '\"')}"
test -n "$HTML_PREVIEW_API_KEY" || echo "缺少 HTML_PREVIEW_API_KEY"
```

## 核心流程

### 1. 决定项目和文件名

- 一个项目 = 一个主题 / 一个任务 / 一套文档。用户的同一主题应复用同一个项目，不要每次新建。
- 项目 slug 使用小写英文、数字、`-`、`_`、`.`，不超过 64 个字符，例如：
  - `market-research`
  - `q4-plan`
  - `product-demo`
- 文件名使用小写英文、数字、`-`、`_`，不需要 `.html` 后缀，例如 `index`、`summary`、`architecture`。
- 同一项目里的多个页面：通常用 `index` 作为入口，其他页面用有意义的名字，例如 `report`、`timeline`、`risks`、`appendix`。
- 如果用户没有指定项目名，根据任务内容自行取一个稳定的 slug，并在最终回复里说明。

### 2. 生成 HTML

- 优先输出单文件、自包含的 HTML：CSS 和 JS 内联，不依赖本地资源。
- 必须在 `<head>` 中写 `<title>`，控制台用它作为文档标题。
- 页面之间可以直接互链，使用服务路径：
  - `/p/<project>/<file>`：预览某个文件
  - `/v/<project>`：打开项目控制台
  - 例如：`<a href="/p/market-research/summary">查看摘要</a>`
- 需要干净预览（不显示右下角文件导航）时，在链接后加 `?bare=1`。
- 不要把 API Key、密码、内部密钥写进 HTML。
- 单文件大小上限 10 MiB。
- 私有需求：用户要求“私有 / 不要公开 / 内部”时，在上传或创建项目时加 `private=1`（或 JSON `"private": true`）。私有项目只能通过控制台登录态或带 `exp` + `sig` 的签名链接访问；API 返回的 `url` 已经是签名链接，直接交给用户即可。

### 3. 上传发布

把 HTML 写成本地文件，再用 `--data-binary` 上传。项目不存在会自动创建：

```bash
curl -sS -X POST "${HTML_PREVIEW_URL:-{{BASE_URL}}}/api/upload?project=market-research&name=index" \
  -H "X-API-Key: ${HTML_PREVIEW_API_KEY:?缺少 API Key}" \
  -H "Content-Type: text/html; charset=utf-8" \
  --data-binary @index.html
```

创建私有项目只需加 `private=1`：

```bash
curl -sS -X POST "${HTML_PREVIEW_URL:-{{BASE_URL}}}/api/upload?project=internal-report&name=index&private=1" \
  -H "X-API-Key: ${HTML_PREVIEW_API_KEY:?缺少 API Key}" \
  -H "Content-Type: text/html; charset=utf-8" \
  --data-binary @index.html
```

也可以把项目写在路径里：

```bash
curl -sS -X POST "${HTML_PREVIEW_URL:-{{BASE_URL}}}/api/projects/market-research/files?name=summary" \
  -H "X-API-Key: ${HTML_PREVIEW_API_KEY:?缺少 API Key}" \
  -H "Content-Type: text/html; charset=utf-8" \
  --data-binary @summary.html
```

成功响应示例：

```json
{
  "created": true,
  "project": "market-research",
  "projectName": "2026 竞品分析",
  "private": false,
  "name": "index",
  "title": "2026 竞品分析",
  "path": "/p/market-research/index",
  "url": "{{BASE_URL}}/p/market-research/index",
  "consoleUrl": "{{BASE_URL}}/v/market-research?file=index"
}
```

用 `url` 给用户预览，用 `consoleUrl` 给用户打开项目。若用户需要整个项目的入口，返回 `{{BASE_URL}}/v/<project>`。项目首次创建时，显示名会自动取文档 `<title>`。

### 4. 更新文件

同名文件再次上传会直接覆盖（更新），不需要先删除。更新后用响应里的 `url` 提醒用户刷新预览（预览接口不缓存）。

## 其他操作

### 创建或重命名项目

```bash
curl -sS -X POST "${HTML_PREVIEW_URL:-{{BASE_URL}}}/api/projects" \
  -H "X-API-Key: ${HTML_PREVIEW_API_KEY:?缺少 API Key}" \
  -H "Content-Type: application/json" \
  -d '{"name":"竞品分析","slug":"market-research","private":true}'
```

`slug` 可省略，会自动从 `name` 生成。同名项目会复用。需要私有项目时传 `"private": true`（已存在项目会同步切换为私有）；切换可见性用 `PATCH /api/projects/{project}`，请求体 `{"private":true}` 或 `{"private":false}`。

### 私有项目与签名链接

- 私有项目的预览链接必须登录控制台，或使用带 `?exp=<时间戳>&sig=<签名>` 的签名链接才能访问，否则返回 404。
- API 返回私有项目的 `url` 时已经自动带上签名参数，签名绑定项目、文件名和过期时间，默认有效期由服务端 `SIGNED_URL_TTL` 控制（默认 7 天）。
- 不要把私有项目的裸链接 `/p/<project>/<file>`（不带 `exp`/`sig`）当成可分享链接；直接返回 API 响应里的 `url`，或重新调用 `GET /api/projects/{project}` 获取新的签名链接。

### 查看已有项目和文件

```bash
curl -sS "${HTML_PREVIEW_URL:-{{BASE_URL}}}/api/projects" \
  -H "X-API-Key: ${HTML_PREVIEW_API_KEY:?缺少 API Key}"
```

`/api/projects` 需要凭据；公开项目的预览链接 `/p/...` 可以直接分享，私有项目请使用响应里带签名的 `url`。

先查看再决定复用哪个项目，避免创建重复项目。

### 删除文件或项目

只有用户明确要求删除时才执行，并先确认目标：

```bash
curl -sS -X DELETE "${HTML_PREVIEW_URL:-{{BASE_URL}}}/api/projects/market-research/files/old-page" \
  -H "X-API-Key: ${HTML_PREVIEW_API_KEY:?缺少 API Key}"

curl -sS -X DELETE "${HTML_PREVIEW_URL:-{{BASE_URL}}}/api/projects/market-research" \
  -H "X-API-Key: ${HTML_PREVIEW_API_KEY:?缺少 API Key}"
```

## 多页面约定

- 每个项目至少有一个 `index`，作为入口。
- 页面内导航使用 `/p/<project>/<file>`，不要使用本地文件路径。
- 首页可以列出同项目其他页面；控制台和预览页也会自动提供项目内导航。
- 长文档可以拆成多个页面，但仍放在同一个项目里；相关项目不要合并。
- 控制台地址 `/v/<project>?file=<file>` 可以直接定位到某个文件。

## 错误处理

| 状态 | 含义 | 处理 |
|------|------|------|
| 401 | API Key 错误或缺失 | 重新确认 `HTML_PREVIEW_API_KEY` / `.env` 的 `API_KEY` |
| 404 | 项目或文件不存在，或私有项目未授权 / 签名过期 | 检查项目名，或重新调用项目接口获取新的签名链接 |
| 400 | slug 或文件名不合法、内容为空、private 参数非法 | 改成小写英文、数字、`-`、`_`，private 用 1/0 |
| 413 | 文件超过 10 MiB | 精简资源或拆分为多个页面 |
| 连接失败 | 服务未启动或地址错误 | 检查 `HTML_PREVIEW_URL`，本机可尝试 `http://localhost:8080` |

## 完成标准

- 上传接口返回 2xx，并拿到 `url`。
- 如果创建了多个文件，确认它们都在同一项目下。
- 最终回复用户时给出：
  - 项目控制台链接
  - 新发布/更新的文件预览链接
  - 一句话说明项目 slug 和文件结构
- 不要只说“已上传”，要给出可点击的完整链接。
