# EGithubAPI 开发文档

> 本文面向开发者，介绍 EGithubAPI 的整体架构、模块划分、核心设计、本地开发与构建发布流程。
> 仓库地址：<https://github.com/xgp2012/egithub-api>　镜像地址：`ghcr.io/xgp2012/egithub-api`

## 1. 项目概述

EGithubAPI 是一个轻量级、高性能的多功能加速代理服务，核心能力：

| 能力 | 说明 |
|---|---|
| Docker 镜像加速 | 兼容 Registry API v2，支持 Docker Hub、GHCR、GCR、Quay、registry.k8s.io |
| GitHub 文件加速 | Release、Raw、Git Clone、`api.github.com`，脚本内 URL 自动改写 |
| Hugging Face 加速 | 模型文件与 LFS 大文件下载 |
| 离线镜像包 | 无需本地 Docker，在线打包单镜像或批量 tar（`docker load` 兼容格式） |
| 镜像搜索 | Web 界面 + API 搜索 Docker Hub 镜像、浏览标签 |
| 安全防护 | IP 令牌桶限流（IPv6 按 /64）、IP 黑白名单、仓库/镜像黑白名单（通配符） |
| 出站代理 | 可选 SOCKS5 / HTTP(S) 上游代理，支持 `socks5://`、`socks5h://`、`http://`、`https://` |
| 管理后台 | `/admin` 独立布局：仪表盘、核心配置、Registry 映射、友链/赞助商、缓存管理；登录会话 + CSRF，保存后写回 `config.toml` 并热生效 |

**总体形态**：Go 单二进制（内嵌 Nuxt 4 SPA 前端），支持 Docker 多架构镜像与 `deb` / `rpm` / `apk` 系统包分发。

---

## 2. 技术栈

| 层 | 技术 | 版本 |
|---|---|---|
| 后端 | Go + Gin | Go 1.26 / Gin v1.12 |
| 容器操作 | google/go-containerregistry | v0.21.5 |
| 配置 | pelletier/go-toml/v2 | v2.3.1 |
| 限流 | golang.org/x/time（令牌桶） | v0.15 |
| 传输 | golang.org/x/net（h2c、HTTP2） | — |
| 前端 | Nuxt 4（Vue 3 + TypeScript，纯 SPA 模式） | ^4.5 |
| UI 库 | fuxsto-design（zinc 单色 Tailwind v4 组件库）+ lucide-vue-next | ^1.0.4 |
| 前端构建 | Nuxt generate（Vite 8 + Tailwind CSS v4） | Vite ^8.3 |
| 文档站 | Astro + Starlight（中英双语） | Astro ^7.0 |
| 打包 | nfpm（deb/rpm/apk）、UPX、Docker buildx | — |
| 运行环境 | Go 1.26+、Node >= 24 | — |

---

## 3. 目录结构

```
EGithubAPI/
├── src/                        # Go 后端（module: egithubapi）
│   ├── main.go                 # 入口：路由注册、embed 静态资源、HTTP Server
│   ├── main_test.go            # 全栈集成测试
│   ├── config.toml             # 默认配置模板（也是 Docker 镜像内配置）
│   ├── go.mod / go.sum
│   ├── config/
│   │   ├── config.go           # LoadConfig / GetConfig 门面 + atomic 不可变快照
│   │   ├── model.go            # 配置结构体
│   │   ├── defaults.go         # 内置默认值唯一来源
│   │   ├── env.go              # 环境变量覆盖
│   │   ├── toml.go             # TOML 解码 + 未知字段告警
│   │   ├── types.go            # ByteSize / Duration 强类型
│   │   └── validate.go         # 启动校验（致命错误 / 告警分级）
│   ├── handlers/
│   │   ├── docker.go           # Docker Registry v2 代理（/v2/*、/token*）
│   │   ├── github.go           # GitHub / HuggingFace 代理（NoRoute 兜底）
│   │   ├── imagetar.go         # 离线镜像流式打包下载（/api/image/*）
│   │   ├── nodes.go            # 加速节点 API（/api/nodes，读配置 [[nodes]]）
│   │   ├── content.go          # 友链 / 赞助商本地文件 API（/api/features、/api/friends、/api/sponsors）
│   │   ├── search.go           # Docker Hub 搜索 / 标签 API（/api/search、/api/tags）
│   │   ├── admin.go            # 管理后台 API（仪表盘/配置/Registry/内容/缓存/重载/导出）
│   │   ├── admin_auth.go       # 管理员登录、登出、改密、会话与 CSRF 中间件
│   │   └── admin_session.go    # 内存会话存储（过期清理、按用户失效）
│   ├── utils/
│   │   ├── access_control.go   # 仓库/镜像黑白名单 + 通配符匹配
│   │   ├── cache.go            # 通用内存缓存（manifest / token 共用，含 Stats/Clear）
│   │   ├── http_client.go      # 全局 HTTP 客户端（含上游代理，atomic 快照 + 每次建连读取，热替换）
│   │   ├── ratelimiter.go      # IP 令牌桶限流 + IP 黑白名单（支持原子替换限流器）
│   │   ├── stats.go            # 进程内请求统计（总数/成功/错误/类别/耗时/Top 路径）
│   │   └── proxy_shell.go      # .sh/.ps1 脚本内 GitHub URL 改写
│   └── dist/                   # 前端构建产物（gitignore，构建 web/ 后生成，被 go:embed）
├── web/                        # Nuxt 4 前端（SPA，fuxsto-design UI）
│   ├── nuxt.config.ts          # ssr:false、buildAssetsDir 'assets/'、产物输出 ../src/dist、devProxy /api
│   └── app/
│       ├── app.vue             # 根组件（标题 + AppShell 外壳）
│       ├── assets/css/main.css # tailwindcss + fuxsto-design/styles + Manrope 字体
│       ├── composables/        # useTheme、useNodes、useFeatures、useAdmin（登录态）、useAdminGuard（页面守卫）
│       ├── utils/              # api.ts（唯一后端 API 封装层）、format.ts（格式化工具）
│       ├── components/         # AppShell、PageHero、NodeSwitcher、SponsorsSection、AdminLayout、AdminContentManager
│       └── pages/              # index.vue（GitHub 加速）、images.vue（离线镜像）、search.vue（搜索）、links.vue（友情链接）
│           └── admin/          # admin.vue（父级布局）、login、force-password、index（仪表盘）、config、registries、friends、sponsors、cache
├── docs/                       # Astro Starlight 文档站（本地构建，产物 docs/dist）
│   └── src/content/docs/       # 中文为根，en/ 为英文镜像
├── packaging/                  # nfpm 打包配置 + systemd/OpenRC service + logrotate
├── install.sh                  # 一键安装脚本（识别包管理器下载 Release 资产）
├── deploy-docker.sh            # 一键 Docker 部署脚本（生成 config/compose、启动、健康检查、升级）
├── Dockerfile                  # 三阶段构建（前端 → Go → alpine 运行时）
├── docker-compose.yml          # 部署编排（挂载 config.toml 与 data/ 数据目录）
└── .github/workflows/          # release.yml（唯一发布工作流：Release + GHCR 镜像）
```

---

## 4. 架构设计

### 4.1 前后端集成方式（Go embed）

```
web/ (Nuxt 4 SPA)
  npm run build (nuxt generate) ──→ 输出到 ../src/dist   (nuxt.config.ts: nitro.output.publicDir)
                         │
                         ▼
src/main.go  //go:embed all:dist        ← 编译期将整个 SPA 嵌入二进制
                         │
                         ▼
registerFrontendRoutes(router, cfg.Server.EnableFrontend)
  GET / 、/images、/search、/links、/admin、/admin/*path  → serveSPA（dist/index.html，Nuxt 客户端路由接管；Cache-Control: no-cache）
  GET /assets/*filepath     → dist/assets（含 ".." 路径穿越防护；Cache-Control: public, max-age=31536000, immutable）
  GET /favicon.ico          → dist/favicon.ico（Cache-Control: public, max-age=604800）
  EnableFrontend=false      → 上述路由全部 404（纯代理模式）
```

**静态资源加速**：启动时 `precompressStaticAssets()` 对内嵌文本资源（html/js/css/svg/json 等，≥1KB）做一次性 gzip 最高压缩，请求期按 `Accept-Encoding` 协商回放压缩副本（可压缩类型恒定返回 `Vary: Accept-Encoding`）；woff2/图片本身已压缩，直接透传。

**关键约束**：
- Go 编译前必须先完成 `web/` 构建，否则 embed 失败。这是 CI 与 Dockerfile 都把前端构建放在 Go 构建之前的原因。
- Nuxt 侧必须保持 `ssr: false`（Go 只回源 `index.html`，无 Node 运行时）与 `buildAssetsDir: 'assets/'`（Go 只映射 `/assets/*`）。
- 前端 `src/dist` 是构建产物，不手改、不入库；改完源码必须重新 `npm run build` 并重建 Go 二进制。

### 4.2 请求路由总表

| 路由 | Handler | 说明 |
|---|---|---|
| `GET /ready` | main.go 内置 | 健康检查（ready、service、version、uptime） |
| `GET /api/nodes` | handlers/nodes.go | 加速节点列表（来自 `[[nodes]]` 配置，重启生效） |
| `GET /api/search`、`GET /api/tags/:ns/:name` | handlers/search.go | Docker Hub 搜索与标签 |
| `GET /api/image/download`、`/api/image/batch`、`/api/image/info` | handlers/imagetar.go | 离线镜像打包下载 |
| `GET /api/features` | handlers/content.go | 友链/赞助商功能开关状态（读 `[friends]`/`[sponsors]`） |
| `GET /api/friends`、`GET /api/sponsors` | handlers/content.go | 本地文件驱动的内容列表（未启用返回 404） |
| `ANY /token`、`/token/*path` | handlers/docker.go | Docker 认证 token 代理（含缓存） |
| `ANY /v2/*path` | handlers/docker.go | Docker Registry v2 代理 |
| `NoRoute`（其余全部） | handlers/github.go | GitHub / HuggingFace 代理兜底 |
| `GET /api/admin/session`、`POST /api/admin/login`、`POST /api/admin/logout` | handlers/admin_auth.go | 管理后台公开端点（登录态探测、登录、登出） |
| `GET/POST/PUT/DELETE /api/admin/*`（需登录） | handlers/admin.go、admin_auth.go | 管理后台 API：仪表盘/统计、配置读写/重载/导出、Registry、内容 CRUD、缓存 |
| `/`、`/images`、`/search`、`/links`、`/admin`、`/admin/*path`、`/favicon.ico`、`/assets/*` | main.go | 内嵌 SPA（可关闭） |

> 前端为 Nuxt 文件式路由，但 Go 侧 SPA 路由是**显式枚举**的——新增页面必须同步 `registerFrontendRoutes`（见 6.4）。

### 4.3 全局中间件链

```
gin.Default()
 ├─ utils.ConfigureTrustedProxies   # 信任私网段（127/8、10/8、172.16/12、192.168/16），保证 ClientIP 真实
 ├─ gin.CustomRecovery              # panic → 500 JSON
 ├─ utils.RateLimitMiddleware       # IP 令牌桶限流（前端静态路径、/links、/admin* 跳过）
 └─ utils.RequestStatsMiddleware    # 进程内请求统计（状态码/耗时/类别/Top 路径）
```

### 4.4 启动流程（main.go）

```
main()
 ├─ config.LoadConfig()            # 默认值 → toml → 环境变量覆盖 → 校验 → atomic 快照
 ├─ utils.InitHTTPClients()        # 读 Access.Proxy → 原子更新代理地址并重建全局/搜索客户端（不再修改进程环境变量）
 ├─ utils.InitGlobalLimiter()      # 初始化 IP 限流器并 SetGlobalLimiter 发布
 ├─ handlers.InitDockerProxy() / InitImageStreamer() / InitDebouncer()
 ├─ handlers.SetAdminVersion/SetAdminServerStart；config.OnConfigApplied(热更新钩子)
 ├─ buildRouter(cfg)               # 注册全部路由与中间件
 ├─ precompressStaticAssets()      # 内嵌静态资源一次性 gzip 预压缩
 └─ http.Server.ListenAndServe()   # EnableH2C 时用 h2c.NewHandler 包裹
```

超时设计：`ReadTimeout 60s`、`WriteTimeout 30min`（为大镜像流式传输留时间）、`IdleTimeout 120s`。

**配置热更新**：`config.Save` / `config.Reload` 在 `publishMu` 内串行执行「加载 → 校验 → 写盘 → 发布快照 → 触发钩子」，钩子负责重建 HTTP 客户端（`utils.InitHTTPClients`，含上游代理热替换与旧 Transport 空闲连接回收）、原子替换全局限流器（`utils.SetGlobalLimiter`）、重建 Docker 代理与镜像下载器（`handlers.InitDockerProxy` / `InitImageStreamer`）。访问控制、缓存开关、节点、内容开关等每次请求直接读 `GetConfig()`，天然即时生效。

**需重启进程才能生效的配置**：`server.host`、`server.port`、`server.enableH2C`（监听参数在 `main` 中一次性使用），以及 `server.enableFrontend`（SPA 路由在 `registerFrontendRoutes` 中按启动时的值一次性注册，热更新不会重建 router）。

### 4.5 模块依赖关系

```
main.go
 ├─→ config     LoadConfig 启动时加载一次，GetConfig() 返回不可变原子快照（无锁、无 TTL）
 ├─→ utils      InitHTTPClients / InitGlobalLimiter
 ├─→ handlers   InitDockerProxy / InitImageStreamer / InitDebouncer
 └─→ 路由层：imagetar、search、docker、github、nodes、content
       全部经 utils.GlobalAccessController 做访问控制
       docker.go 经 utils.GlobalCache 做 manifest/token 缓存
       github.go 调 utils.ProcessSmart 改写脚本
       出站 HTTP 统一复用 utils 全局 Transport（共享代理配置）
```

---

## 5. 核心模块详解

### 5.1 config/ — 配置

**文件划分**：`config.go`（Load/Get 门面 + atomic 快照）、`model.go`（命名结构体）、`types.go`（`ByteSize`/`Duration` 强类型）、`defaults.go`（默认值唯一来源）、`toml.go`（解码 + 未知字段告警）、`env.go`（环境变量覆盖）、`validate.go`（启动校验）。

- **加载管线**：`DefaultConfig()` 内置默认值 → 按 `CONFIG_PATH` 环境变量（缺省 `./config.toml`）读 toml（文件不存在仅提示不报错；未知字段**告警不阻断**）→ `overrideFromEnv` 环境变量覆盖（非法值告警并忽略）→ `resolveContentDirs`（dataDir 相对路径基于配置文件所在目录解析）→ `validate` 启动校验（致命错误聚合返回，启动终止）→ 切片/map 克隆后 `atomic.Pointer` 发布。
- **环境变量**：`CONFIG_PATH`、`SERVER_HOST`、`SERVER_PORT`、`ENABLE_H2C`、`ENABLE_FRONTEND`、`MAX_FILE_SIZE`、`RATE_LIMIT`、`RATE_PERIOD_HOURS`、`IP_WHITELIST`/`IP_BLACKLIST`（逗号分隔，**设置即整体替换**文件名单，不再追加）、`ACCESS_PROXY`（允许设空清除）、`MAX_IMAGES`、`NODES`（逗号分隔 URL，设置即整体替换 `[[nodes]]`，name 自动取域名，允许设空清除）、`FRIENDS_ENABLED`/`SPONSORS_ENABLED`（布尔）、`FRIENDS_DATA_DIR`/`SPONSORS_DATA_DIR`（设置即替换 dataDir）。
- **强类型**：`server.fileSize` 为 `ByteSize`（裸整数或 `"2GB"`/`"1.5GiB"` 字符串），`tokenCache.defaultTTL` 为 `Duration`（时长字符串，加载期校验）。
- **校验策略**：数值/枚举类错误（端口越界、非正数、非法 proxy scheme、registries.upstream 为空、node url 非法）致命；历史上可静默容忍的问题（IP 名单非法条目、非标准 authType、node name 为空/重复）仅告警。
- **并发模型**：`LoadConfig()` 仅在启动期调用一次；快照在发布后不可变，`GetConfig()` 为单次原子读，无锁、无深拷贝、无 TTL。**调用方禁止修改返回值**（含切片/map 元素）。运行期不会自动重读 `config.toml`：手工改文件后需重启进程，或在管理后台点「从磁盘重载」调用 `config.Reload()`。
- 配置段：`[server]`、`[rateLimit]`、`[security]`（IP 层黑白名单）、`[access]`（仓库层黑白名单 + proxy）、`[download]`、`[registries.*]`（多 Registry 映射）、`[tokenCache]`、`[[nodes]]`、`[friends]` / `[sponsors]`（本地内容功能开关，见 5.7）、`[admin]`（管理后台，见 5.8）。
- **运行期写入**（`update.go`）：`Save(cfg)` 在 `publishMu` 锁内执行「克隆 → 管理员密码转 bcrypt 哈希 → `resolveContentDirs` → `validate` → `freeze` → 备份旧文件为 `<path>.bak` → 写临时文件 → 原子重命名 → `publish` 触发 `OnConfigApplied` 钩子」。`Save` / `Reload` / `LoadConfig` 共用同一把 `publishMu`，并发保存会依次基于上一轮已发布的结果，不会互相覆盖。`Reload()` 走与 `LoadConfig` 相同的 `loadFromPath` 管线。`ExportTOML()` 导出脱敏配置（管理员密码/哈希与代理凭据均移除）。`ByteSize`/`Duration` 实现了 `MarshalText`，保证写回格式可被 `UnmarshalText` 对称解析。
- **环境变量密码不落盘**：`ADMIN_PASSWORD` 生效期间调用 `Save()`，会用 `existingPasswordHash()` 读取磁盘上原有的 `passwordHash` 写回，而不把环境变量里的临时明文哈希进 `config.toml`。这样既不会把密钥持久化到文件，也保持「env 覆盖文件」的语义。
- **写盘回退策略**：Docker 单文件 bind mount（`-v ./config.toml:/app/config.toml`）使 `rename` 覆盖挂载点返回 `EBUSY`（跨设备为 `EXDEV`）。`writeFileAtomic` 先用同目录临时文件走原子替换；若 `rename` 报这类「目标不可替换」错误（由 `renameUnavailable` 判定），则退化为**原地截断写入**（`writeFileInPlace`），保留 `.bak` 备份并在日志打印提示。权限、磁盘满等无关错误**不会**被回退掩盖，仍原样返回。临时文件创建失败时回退到系统临时目录。

### 5.2 handlers/docker.go — Registry v2 代理

**请求流程**（`/v2/*path`）：

1. `/v2/` 直接返回 `200 {}`（API ping）。
2. `detectRegistryDomain`：优先 `?ns=` 查询参数（兼容 containerd），否则按路径前缀匹配 `Registries` 配置；命中且 `Enabled` 走多 Registry 分支（上游引用 = `Upstream + "/" + image`）。
3. 未命中按 Docker Hub 处理：`parseRegistryPath` 拆 `manifests`/`blobs`/`tags/list`；无 `/` 的镜像自动补 `library/`。
4. `GlobalAccessController.CheckDockerAccess(imageName)` → 拒绝返回 403。
5. 按 API 类型分派：
   - **Manifest**：缓存开启时查 `BuildManifestCacheKey` 命中直接回放；HEAD → `remote.Head`；GET → `remote.Get` 后按 TTL 写缓存。TTL 策略：digest 引用 24h、`latest/main/master/dev/develop` 10min、其他用配置 TTL。
   - **Blob**：`remote.Layer` → `layer.Size()`；**HEAD 只回元数据**（`Content-Length`、`Docker-Content-Digest`），不下载层。GET 才 `layer.Compressed()` → `io.Copy` **纯流式转发**（不落盘不缓存）。
   - **Tags**：`remote.List` → JSON。
6. **Token 代理**（`/token*`）：命中缓存直接回放；未命中用 `ResponseRecorder` 截获原始代理响应后写缓存。缓存前**不转发 `Accept-Encoding`**（避免缓存 gzip 字节、回放时缺 `Content-Encoding`），并跳过上游返回压缩编码的响应；`defer` 保证 panic 时 `c.Writer` 也被还原。
   - TTL：`ExtractTTLFromResponse` 按 `expires_in` 保守截断为 `expires_in - 5min`；结果不足 30 秒时按 30 秒缓存（上游 `expires_in` 本身不足 30 秒时按实际值缓存，不放大）。上游未给出 `expires_in` 时用 30 分钟默认值，**不再把短有效期放大成 30 分钟**，也没有上限封顶。
   - **realm 改写**：`rewriteAuthHeader(authHeader, proxyHost, scheme)` 把 `Www-Authenticate` 中的上游认证地址改写到本机 `/token`。`scheme` 取自 `requestScheme(c)`（TLS 或来自可信反代的 `X-Forwarded-Proto: https` 才用 https，否则 http），不再固定写死 `http://`。禁用（`enabled = false`）的 Registry 不参与改写；头名用 `EqualFold` 匹配。

### 5.3 handlers/github.go — GitHub / HF 代理

- **入口**：`NoRoute` 兜底 `GitHubProxyHandler`。9 条正则覆盖 `github.com`（releases/archive、blob/raw、git 协议）、`raw.githubusercontent.com`、`gist`、`api.github.com/repos`、`huggingface.co`、`cdn-lfs.hf.co`、`githubassets.com`。不匹配 → 403。
- **URL 归一化**：按「最长前缀优先」处理 `https://`、`http://`、`https:/`、`http:/`，统一升级为 https；无协议头时自动补 `https://`。旧实现先匹配 `http:/` 会把 `http://github.com/...` 变成 `https:///github.com/...` 导致 403，现已修正并折叠多余斜杠。
- **重定向处理**：**不再在服务端递归跟随**。响应带 `Location` 时先解析（相对路径/协议相对地址基于请求 URL 解析），若仍匹配 GitHub 模式则改写为 `"/" + 完整URL` 返回给客户端（302/301 等原状态码），`Cache-Control: no-store`；解析成功但不在白名单内返回 403；无法解析返回 502。重定向判断在复制响应头**之前**完成，避免中间 3xx 的 `Location`/`Content-Length` 残留污染最终响应。
- **防护**：
  - 响应 Content-Type 为 `text/html`、`application/xhtml+xml`、`text/xml`、`application/xml`（去空白、忽略大小写）→ 403，**对所有方法生效**（旧实现只拦 GET）；
  - `Content-Length` 超过 `server.fileSize`（默认 2 GiB）→ 413；此外**流式转发时按实际字节数限制**（`copyLimited` 读 `limit+1` 字节判断超限并中断），chunked 响应无法再绕过限制；
  - 请求/响应双向剥离逐跳头（`Connection`、`Keep-Alive`、`Transfer-Encoding`、`Upgrade` 等，以及 `Connection` 头中列出的自定义头）；不向上游转发客户端的 `X-Forwarded-*`；
  - 清理 CSP / Referrer-Policy / HSTS 头。
- **Host 取值**：`.sh`/`.ps1` 脚本改写所用的 host 默认取 `c.Request.Host`；仅当 TCP 直连对端是私网/本机（`isTrustedPeer`，复用 `utils.IsTrustedProxySource`）时才采信 `X-Forwarded-Host`，并校验为合法主机名（无路径、空白、控制字符，≤253 字节），非法则回退 `Host`。
- **脚本改写**：`.sh`/`.ps1` 结尾的 URL 调 `utils.ProcessSmart` 把内容中的 GitHub URL 改写为指向本代理；改写后删 `Content-Length`、置 chunked。

### 5.4 handlers/imagetar.go — 离线镜像打包

最大的模块（约 1240 行），三层防护叠加：

1. **防抖 `DownloadDebouncer`**：key = 用户标识 + 内容指纹（镜像列表排序后取 MD5），单镜像窗口 5s / 批量 60s 只放行一次；用户标识**固定**取 `md5(ip+UA)`（`getUserID` 不再信任客户端 cookie）。
2. **一次性下载令牌 `tokenStore`**（泛型）：32 字节 crypto/rand，TTL 2 分钟，容量上限 2000；**消费即删除**（防重放），且与 IP/UA 绑定。
3. **流程**：`?mode=prepare` → 防抖检查（429 带 retry_after）+ 签发 token + 返回 `download_url`；正式下载必须携带有效 token，消费令牌后**再次调用 `CheckDockerAccess`**（token 有效期内配置可能已把镜像加入黑名单），批量下载同样逐个复查。

**流式打包**：`name.ParseReference` → `remote.Get` → 多架构 index 按 `os/arch[/variant]` 选平台（未指定时优先 `linux/amd64`）→ `tar.Writer` 逐层写 `layer.Compressed()`（原样透传）或 `layer.Uncompressed()` → 生成 `docker load` 兼容的 `manifest.json` + `repositories`。批量模式每镜像独立 15 分钟超时，任一失败立即中止整批。

**平台选择**：指定了 `platform` 但索引中没有匹配项时**直接报错并列出可用平台**（`validatePlatformSpec` 先校验 `os/arch[/variant]` 格式），不再静默回退到第一个 manifest。旧行为会让 `platform=linux/arm64` 的请求拿到 amd64 镜像，`docker load` 后无法运行且无任何提示。未指定平台时优先 `linux/amd64`；若索引中没有 `linux/amd64`，才回退到第一个带平台信息的 manifest（索引为空则报错）。

**tar 内的 tag 解析**：`splitRepoTag` / `repoTagList` 用 `name` 包拆分引用，正确支持带端口的 Registry（`localhost:5000/foo/bar:v1`）与多级仓库；digest 引用的 `RepoTags` 为空，`repositories` 不再写入错误条目（旧实现用 `strings.Split(imageRef, ":")` 直接切分）。

**Close 错误合并**：`streamImageLayers` / `StreamMultipleImages` 使用命名返回值 + `defer`，把 `tar.Writer.Close()` 与 `gzip.Writer.Close()` 的 flush 失败合并进返回值，避免客户端拿到截断的 tar 却收到成功响应。两个下载入口都检查 `currentImageStreamer()` 是否为 nil，为 nil 时返回「服务暂不可用」。

**错误处理约定**：`writeDownloadError` — 若响应已开始输出（tar 流进行中）则只记日志不再写响应，避免污染已发出的 tar 数据；若尚未写出，则先删除 `Content-Disposition`、`Content-Encoding`、`Content-Length` 并设 `Content-Type: application/json; charset=utf-8`，再写 JSON 错误。旧实现会保留 `attachment; filename="*.tar"`，客户端把 JSON 错误当 tar 保存。

### 5.8 handlers/admin*.go — 管理后台

**配置段 `[admin]`**（默认启用）：

| 键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `enabled` | bool | `true` | 是否启用管理后台；关闭后 `/api/admin/*` 全部 404 |
| `username` | string | `"admin"` | 管理员用户名 |
| `password` | string | — | 明文密码（可选，写回时自动转为 `passwordHash`） |
| `passwordHash` | string | 默认密码哈希 | bcrypt 哈希，优先于 `password` |
| `sessionHours` | int | `24` | 普通登录会话有效期（小时） |
| `rememberDays` | int | `7` | 勾选「记住我」后的会话有效期（天） |

环境变量：`ADMIN_ENABLED`、`ADMIN_USERNAME`、`ADMIN_PASSWORD`（非空时覆盖文件密码，且优先于 `passwordHash`）、`ADMIN_SESSION_HOURS`、`ADMIN_REMEMBER_DAYS`。

**认证模型**（`admin_auth.go` + `admin_session.go`）：

1. **登录** `POST /api/admin/login`：校验用户名（常量时间比较）与密码（`VerifyAdminPassword`：bcrypt 或常量时间明文比较）。同一 IP 在 5 分钟窗口内失败 10 次后锁定 2 分钟（429 + `Retry-After`）；锁定从**最近一次失败**起算，慢速爆破同样会被拦住。失败记录表上限 10000 个 IP，并有定期清理。
2. **会话**：内存 `SessionStore`（进程重启即全部失效），Cookie `egithub_admin_session` 为 `HttpOnly` + `SameSite=Lax` + 按 `X-Forwarded-Proto`/TLS 自动加 `Secure`；同时下发可被 JS 读取的 `egithub_admin_csrf`。空闲超时按会话类型区分：普通会话 12 小时，勾选「记住我」的会话放宽到 7 天（避免 12 小时空闲上限架空 `rememberDays`）。上限 256 个会话（淘汰最久未活跃）。
3. **CSRF**：写请求必须携带与当前会话一致的 `X-CSRF-Token` 请求头（常量时间比较），且若存在 `Origin`/`Referer` 必须与 `Host` 同源。
4. **首次强制改密**：默认密码为 `admin`（`AdminConfig.MustChangePassword()` 判定明文为默认/空或哈希等于默认哈希）。此时除 `GET /api/admin/me`、`POST /api/admin/password`、`POST /api/admin/logout` 外一律返回 403 `PASSWORD_CHANGE_REQUIRED`。
5. **改密** `POST /api/admin/password`：校验当前密码与新密码强度（≥8 位、含字母和数字、≤72 字节），生成 bcrypt 哈希写回 `config.toml` 并立即生效；该用户其它会话全部失效，当前会话重新签发。
6. **会话失效**：用户名变更、管理员密码/凭据变更后，旧会话在下次请求时即被拒绝；禁用管理后台期间，带会话的请求返回 404（会话本身不删除）。会话保存创建时的 `CredentialHash`（密码哈希的 SHA-256 指纹），中间件每次请求比对当前凭据指纹。改密时调用 `DeleteByUsernameExcept(username, newSessionID)`，只保留当前重新签发的新会话。

**管理 API**（除公开端点外均在 `adminAuthRequired()` 之后）：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/admin/session` | 公开：`enabled` / `authenticated` / `mustChangePassword` |
| POST | `/api/admin/login`、`/api/admin/logout` | 公开：登录、登出 |
| GET | `/api/admin/me` | 当前会话信息（含 CSRF Token） |
| POST | `/api/admin/password` | 修改管理员密码 |
| GET | `/api/admin/dashboard` | 仪表盘：版本、运行时长、配置路径、缓存/请求统计、限流、Registry/节点数量等 |
| GET | `/api/admin/stats`、POST `/api/admin/stats/reset` | 请求统计与重置 |
| GET / PUT | `/api/admin/config` | 读取/局部更新配置（按字段覆盖，写回并热生效；`security`/`access`/`friends`/`sponsors` 的字段为指针语义，见下） |
| POST | `/api/admin/reload` | 从磁盘重新加载 `config.toml` 并热生效 |
| GET | `/api/admin/export` | 导出脱敏 TOML（`Content-Disposition: attachment`） |
| GET / PUT | `/api/admin/registries` | 读取/整体替换 Registry 映射（空 `authType` 归一为 `anonymous`） |
| GET / POST / PUT / DELETE | `/api/admin/content/:kind[/:slug]` | `kind` 为 `friends` 或 `sponsors`；列表/新增/更新/删除，写入即失效内容缓存 |
| GET / DELETE | `/api/admin/cache` | 缓存统计（total/live/expired）与清空（返回移除数量） |

**局部更新语义**：`configUpdateRequest` 的段级字段（如 `security`、`access`、`friends`、`sponsors`）内部字段都是指针——**字段缺省表示保持不变**，显式空串/空数组才清空。例如只提交 `security.whiteList` 不会清空 `blackList`；`access.proxy` 传空串表示清除代理；`friends.dataDir` 传空串表示清空目录。`rateLimit`、`download` 等仍按整段替换。后端只在字段出现时覆盖，避免局部更新意外关闭安全名单。

**内容管理**：`contentItem` DTO 统一友链与赞助商字段；新增时 slug 可省略（按名称生成，仅小写字母/数字/短横线/下划线，≤64）；写入采用临时文件 + 原子重命名，写后 `Chmod 0644`，并调用 `friendLoader.invalidate()` / `sponsorLoader.invalidate()` 使前台立即看到变更。数据目录未启用时写操作返回 400。

**请求统计**（`utils/stats.go`）：`RequestStatsMiddleware` 记录总数、2xx/3xx、4xx、5xx、403/429 拒绝数、累计耗时、按类别（`docker`/`image_tar`/`search`/`admin`/`api`/`static`/`frontend`/`proxy`/`health`）与 Top 10 归一化路径；纯内存、重启清零，无外部依赖。记录动作放在 `defer` 中，handler panic 的请求同样计入（状态码 500）；`/token` 路径归一为 `/token`，避免查询串差异造成路径基数爆炸。

### 5.5 handlers/search.go — 搜索 API

- 本地缓存 `Cache`：`map + RWMutex`，maxSize 1000、TTL 30min，`init()` 起 5 分钟定期清理。达到上限且清理过期条目后仍满时，淘汰约 1/4 旧条目，保证条目数始终受 `maxSize` 约束（旧实现清理后仍无条件插入，活跃条目会无限增长）。
- 搜索降级：query 含 `/` 时先试 `/repositories/{ns}/` 端点，404/为空则递归降级到全局 `/search/repositories/`。
- 标签接口最多 3 次重试、线性退避 500ms 递增；4xx（除 429）不重试。
- 使用独立的 10s 超时搜索客户端（与全局流式客户端隔离）。

### 5.6 utils/ — 基础设施

| 文件 | 职责 | 关键点 |
|---|---|---|
| `ratelimiter.go` | IP 令牌桶限流 | 速率 = RequestLimit/(PeriodHours*3600)，burst = RequestLimit；`periodHours` 拒绝 NaN/Inf 且上限 8760；**IPv6 截断 /64** 防海量地址绕过；条目 2h 未访问清理（`len(i.ips)` 在锁内读取），超 10000 整表重置；IP 白名单共享 `rate.Inf`；豁免 `/`、`/images`、`/search`、`/links`、`/admin*`、`/favicon.ico`、`/assets/*` |
| `access_control.go` | 仓库黑白名单 | 白名单非空必须命中、黑名单命中即拒；通配符支持 `ns/*`、`*/repo`、前缀 `*`；统一小写比较；镜像解析改用 go-containerregistry 的 `name` 包（`ParseDockerImage`），正确处理 digest、带端口、多级仓库；解析失败时回退保守启发式，不会误放行 |
| `cache.go` | 通用内存缓存 | `sync.Map`，惰性过期 + 20min 定时清理；`[tokenCache].enabled` 单一开关同时控制 manifest 与 token 缓存；条目上限 20000（超限先清过期，仍满则整体清空，防止被构造大量 key 撑爆内存） |
| `http_client.go` | HTTP 客户端 | `globalHTTPClient` 无整体超时（大文件流式必需）、连接池 1000；`searchHTTPClient` 10s 超时；上游代理地址保存在 atomic 快照里，由 `Transport.Proxy` 函数每次建连时读取，**不再修改进程环境变量**，热更新重建客户端后立即生效；旧客户端的空闲连接在替换时关闭。支持 `socks5://`、`socks5h://`、`http://`、`https://` |
| `proxy_shell.go` | 脚本 URL 改写 | gzip 魔数探测、10MB 上限防滥用、防递归改写（URL 已含本机 host 则跳过） |

### 5.7 handlers/content.go — 友链 / 赞助商（文件路由式本地内容）

**数据形态**：功能开启后，数据以「一条一个 TOML 文件」存放在服务器本地 dataDir（`friends.*.dataDir` / `sponsors.*.dataDir`），**不入仓库**；文件名（去扩展名）即 slug，放入文件即新增、删除文件即移除。目录不存在视为空内容；单个文件解析/校验失败仅告警跳过（name/url 必填，url 需 http/https）。

- **友链字段**：`name`、`url`（必填）；`description`、`avatar`（可选）。按文件名排序。
- **赞助商字段**：`name`、`url`（必填）；`logo`、`description`、`tier`（可选，排序权重，数字越小越靠前，缺省 0，同 tier 按文件名排序）。
- **热加载**：`contentLoader[T]` 泛型加载器，5s TTL 缓存（配置快照本身不热读，但内容目录每 5s 重新扫描），缓存以 dataDir 为键——切换目录立即失效。返回浅拷贝防止调用方污染缓存。
- **dataDir 解析**：相对路径统一基于**配置文件所在目录**解析（deb → `/etc/EGithubAPI/data/...`、Docker → `/app/data/...`、本地开发 → `src/data/...`），在 `LoadConfig` 的 `resolveContentDirs` 中完成，快照内保存绝对路径。Docker Compose 已挂载 `./data:/app/data`，宿主机直接在 `./data/friends/`、`./data/sponsors/` 下维护数据文件。
- **API**：`/api/features` 返回两功能开关；`/api/friends`、`/api/sponsors` 在功能关闭时返回 404（`code: FEATURE_DISABLED`），前端据此隐藏导航入口与首页区块。
- **默认关闭**：`enabled = false`，需在配置文件或环境变量中显式开启。

---

## 6. 前端（web/）

### 6.1 技术与结构

- **Nuxt 4**（`ssr: false` 纯 SPA，Nuxt 4 默认 `app/` 目录结构）+ **fuxsto-design**（zinc 单色、Tailwind CSS v4 组件库，样式自包含、暗色模式开箱即用）+ lucide-vue-next 图标，无状态管理库，`app/utils/api.ts` 为唯一 API 封装（fetch + JSON 错误解析 + `ApiError`）。
- 前台 4 条文件式路由：`/`（GitHub 加速）、`/images`（离线镜像下载）、`/search`（镜像搜索/标签浏览）、`/links`（友情链接，按 `[friends].enabled` 条件渲染导航入口），页面内 `useHead` 设置标题。
- 管理后台（`app/pages/admin/`）：父级 `admin.vue` 对 `/admin/login`、`/admin/force-password` 渲染全屏页，其余子页套 `AdminLayout` 侧边栏布局。子页：`index`（仪表盘）、`config`（核心配置 + 改密）、`registries`、`friends`、`sponsors`（复用 `AdminContentManager`）、`cache`。`app.vue` 对 `/admin*` 不渲染前台 `AppShell`。
- 管理后台登录态：`useAdmin` 组合式函数以 `useState('admin-state')` 共享 `{checked, enabled, authenticated, mustChangePassword, username}`，`login/logout/refresh/markPasswordChanged`；CSRF Token 保存在 `api.ts` 模块变量中，由登录/改密响应下发并随写请求附带 `X-CSRF-Token`。`useAdminGuard` 在页面 `onMounted` 时探测会话，未登录跳 `/admin/login`、未改密跳 `/admin/force-password`。
- 样式入口 `app/assets/css/main.css`：`@import "tailwindcss"; @import "fuxsto-design/styles";`（库自带 `@theme` 桥接与 `dark:` 变体，消费方无需为其配置 Tailwind 扫描）。
- 暗色模式：`useTheme` 组合式函数切换 `html.dark` + `localStorage`（key: `theme`，读写异常均吞掉降级），`app.head` 内联脚本在挂载前应用主题避免闪白。
- 加速节点：`useNodes` 组合式函数拉取 `/api/nodes`（失败静默降级为当前站点），选中节点写入 `localStorage`（key: `node`）；`origin`/`host` 计算属性供页面生成加速链接，默认站点 origin 取 `window.location.origin`（遵循当前协议，不强制 https）；由 `NodeSwitcher` 组件在首页渲染切换器（节点列表为空时不渲染）。
- 功能开关：`useFeatures` 组合式函数拉取 `/api/features`（`useState` 跨组件共享单次请求，失败按全部关闭处理）；`AppShell` 依据 `friends` 开关决定是否渲染「友情链接」导航项，首页 `SponsorsSection` 组件依据 `/api/sponsors` 是否有数据决定区块显隐（未启用 404 / 无数据均不渲染）。
- 开发期 `nitro.devProxy`：`/api` → `http://127.0.0.1:5000`；生产期同源由 Gin 直接服务。
- 构建产物输出 `../src/dist`（`nuxt generate`：index.html + assets/ + favicon.ico），被 Go embed。

### 6.2 常用命令

| 命令 | 说明 |
|---|---|
| `npm run dev` | 开发服务器（`/api` 自动代理到 `127.0.0.1:5000`） |
| `npm run build` | `nuxt generate`，静态产物 → `../src/dist`（与 Go embed 约定绑定） |
| `npm run typecheck` | `nuxt typecheck`（vue-tsc，strict 模式） |
| `postinstall: nuxt prepare` | 安装依赖后自动生成 `.nuxt` 类型 |

### 6.3 编码约定

- **UI 组件**：统一使用 fuxsto-design，按子路径导入以获得最优 tree-shaking：`import Button from 'fuxsto-design/button'`。全局反馈用 `Message`（`fuxsto-design/message`），错误提示用 `Alert`，加载态优先用组件自带 `loading` prop（如 Button/Input）。
- **自动导入**：`app/components/*`（页面模板直接用）、`app/composables/*`、`app/utils/*` 的具名导出（Nuxt 约定）；但跨文件引用 `app/utils/api.ts` 建议显式 `import ... from '~/utils/api'`（类型必须显式导入）。
- **格式化工具**：`app/utils/format.ts`（`formatNumber` / `formatSize` / `formatArchs` / `formatTimeAgo` / `copyText` / `errorMessage`）。
- **浏览器 API**：`window` / `document` / `localStorage` / `matchMedia` 仅在事件回调、`onMounted` 或带 `import.meta.client` 守卫的代码中使用，并对存储访问做 try/catch 降级。
- **异步竞态**：搜索、标签等可重复触发的请求使用自增序号（`searchSeq`/`tagSeq`）丢弃过期响应；搜索页用 `activeQuery` 区分路由变化与自身发起的搜索，避免 `onSearch` + `watch` 重复请求。
- **分页器**：`fuxsto-design` 的 `Pagination` 默认开启每页条数选择（`showSizeChanger`），`change(page, pageSize)` 第二个参数是用户选择的新条数；页面必须用 `v-model:page-size` 绑定响应式变量并在请求中读取它，不能写死常量。

### 6.4 ⚠️ 新增/修改前端路由必须同步 Go 侧

Go 只显式注册了 `/`、`/images`、`/search`、`/links`、`/admin`、`/admin/*path` 这几组 SPA 路由（`src/main.go` 的 `registerFrontendRoutes`）。新增页面（如 `/about` → `app/pages/about.vue`）后，其余未注册路径会落入 NoRoute 的 GitHub 代理兜底（403）。**必须同步修改 `registerFrontendRoutes`、`ratelimiter.go` 的豁免路径列表并补充 `main_test.go` 用例**；同理，前端资源约定 `buildAssetsDir: 'assets/'` 不可随意更改。

---

## 7. API 接口速查（前端消费，封装于 `web/app/utils/api.ts`）

| 函数 | 端点 | 说明 |
|---|---|---|
| `fetchNodes()` | `GET /api/nodes` | 加速节点列表（`useNodes` 消费，首页切换器 + 链接联动） |
| `fetchFeatures()` | `GET /api/features` | 友链/赞助商功能开关（`useFeatures` 消费，导航条件渲染） |
| `fetchFriends()` | `GET /api/friends` | 友情链接列表（`/links` 页面消费，未启用 404） |
| `fetchSponsors()` | `GET /api/sponsors` | 赞助商列表（首页 `SponsorsSection` 消费，未启用 404） |
| `searchImages(q, page, pageSize)` | `GET /api/search?q=&page=&page_size=` | 镜像搜索 |
| `fetchTags(ns, name, page, pageSize)` | `GET /api/tags/{ns}/{name}?page=&page_size=` | 标签分页（含架构/os/size） |
| `prepareSingleDownload(...)` | `GET /api/image/download?mode=prepare&...` | 返回一次性 `download_url` |
| `prepareBatchDownload(...)` | `POST /api/image/batch?mode=prepare` | 批量离线包准备（`platform` 自动去首尾空格） |
| `fetchImageInfo(image)` | `GET /api/image/info?image=` | digest、mediaType、平台列表 |
| `fetchAdminSession()` / `adminLogin()` / `adminLogout()` | `GET /api/admin/session`、`POST /api/admin/login`、`POST /api/admin/logout` | 管理后台登录态与登录/登出（`useAdmin` 消费） |
| `fetchAdminMe()` / `adminChangePassword()` | `GET /api/admin/me`、`POST /api/admin/password` | 当前会话信息与修改管理员密码 |
| `fetchAdminDashboard()` / `resetAdminStats()` | `GET /api/admin/dashboard`、`POST /api/admin/stats/reset` | 仪表盘数据与重置请求统计 |
| `fetchAdminConfig()` / `updateAdminConfig(patch)` | `GET /api/admin/config`、`PUT /api/admin/config` | 读取/局部更新配置（写回并热生效） |
| `reloadAdminConfig()` / `downloadAdminConfigExport()` | `POST /api/admin/reload`、`GET /api/admin/export` | 从磁盘重载配置 / 导出脱敏 TOML |
| `fetchAdminContent(kind)` / `createAdminContent()` / `updateAdminContent()` / `deleteAdminContent()` | `/api/admin/content/:kind[/:slug]` | 友链/赞助商条目 CRUD |
| `fetchAdminCache()` / `clearAdminCache()` | `GET /api/admin/cache`、`DELETE /api/admin/cache` | 缓存统计与清空 |
| `updateAdminRegistries(map)` | `PUT /api/admin/registries` | 整体替换 Registry 映射 |

---

## 8. 本地开发

### 8.1 环境要求

- Go 1.26+、Node >= 24（npm）

### 8.2 后端开发（使用 Nuxt devProxy，无需构建前端）

```bash
# 终端 1：启动后端（首次需创建空的 src/dist 目录以通过 embed 校验）
cd src
mkdir -p dist && touch dist/.keep        # Linux / macOS
# Windows: mkdir dist & type nul > dist\.keep
go run .

# 终端 2：启动前端 dev server（/api 自动代理到 127.0.0.1:5000）
cd web
npm ci
npm run dev
```

> `src/dist` 仅含 `.keep` 时，`GET /` 等 SPA 路由会返回 404，但 `/api/*`、`/v2/*`、`/token*` 与 GitHub 代理均可用；如需在开发期访问 SPA 页面，先执行一次 `cd web && npm run build`。

### 8.3 完整构建（单二进制）

```bash
# 必须先构建前端，否则 go:embed 失败
cd web && npm ci && npm run typecheck && npm run build   # nuxt generate，产物 → src/dist
cd ../src
go build -ldflags="-s -w -X main.Version=dev" -trimpath -o EGithubAPI .
```

### 8.4 运行测试

```bash
cd src
go test ./...     # 单测 + main_test.go 集成测试（httptest 全栈）
```

测试覆盖：`/ready`、前端禁用 404、单/批量下载 prepare 签发 token、批量数量上限、GitHub 域名白名单校验、`/v2/` ping、搜索缺参 400、SPA 回退；本地内容场景：`/links` SPA 路由、`/api/features` 开关、友链文件加载（非法/非 toml 文件跳过）、友链未启用 404、赞助商 tier 排序；节点 API 有/无配置。各模块另有配套单测。

**回归测试文件**（与上轮审计修复一一对应，改动相关代码时请一并运行）：

| 文件 | 覆盖内容 |
|---|---|
| `config/registries_test.go` | Registry 集合完全由配置文件决定，删除的默认项不复活 |
| `config/env_password_test.go` | `ADMIN_PASSWORD` 生效期间保存不把明文哈希写入文件 |
| `utils/http_client_test.go` | 上游代理热替换、旧 Transport 空闲连接回收 |
| `utils/access_control_regression_test.go` | digest / 带端口 / 多级仓库引用不被黑白名单绕过 |
| `handlers/admin_config_json_test.go` | 配置结构体 JSON 字段名与管理 API 契约 |
| `handlers/admin_origin_test.go` | CSRF 同源校验与可信反代来源判断 |
| `handlers/admin_partial_update_test.go` | 局部更新指针语义、`dataDir` 可显式清空 |
| `handlers/admin_throttle_test.go` | 登录限速按最近一次失败计算、map 容量上限 |
| `handlers/imagetar_regression_test.go` | 下载错误头清理、平台校验、RepoTag 解析、防抖身份 |
| `handlers/github_regression_test.go` | URL 归一化、重定向解析/改写、流式大小限制、逐跳头剥离、Host 校验 |

**验证命令**：

```bash
cd src
go vet ./...
go test ./... -count=1
go test -race ./... -count=1    # handlers 约 1 分钟，CI 可只对改动模块跑
```

> 根包集成测试 `TestSearchServesSPAWhenFrontendEnabled` 依赖 `src/dist/index.html` 存在；未构建前端（只有占位 `.keep`）时该用例会失败，先 `npm run build` 即可通过。
> 前端暂无测试框架与 lint 配置，质量门禁为 `npm run typecheck`（vue-tsc strict）+ `npm run build`。
> 文档站质量门禁：`cd docs && npm ci && npm run build`。

### 8.5 常见问题排查

| 现象 | 原因与处理 |
|---|---|
| `go:embed all:dist` 编译失败 | `src/dist` 不存在或为空。先执行 `web/` 构建，或临时创建 `dist/.keep` 占位 |
| CI `npm ci` 报 lockfile 不同步（missing xxx from lock file） | 本地增量安装可能遗漏部分平台 optional 依赖条目。删除 `node_modules` + `package-lock.json` 重新 `npm install`，并本地跑一次 `npm ci` 验证后再提交 |
| 前端 dev 页面 `/api/*` 全部失败 | 后端未启动或未监听 `127.0.0.1:5000`（devProxy 目标） |
| 访问新增前端页面返回 403 | 路径未在 `registerFrontendRoutes` 注册，落入 GitHub 代理兜底，见 6.4 |
| Docker 镜像内配置不生效 | 挂载路径必须覆盖 `/app/config.toml`；镜像内缺省配置是 `src/config.toml` 模板 |
| 友链/赞助商页面为空或导航不显示 | 检查 `[friends]`/`[sponsors]` 的 `enabled` 是否开启；dataDir 相对路径基于配置文件所在目录解析，确认目录存在且含合法 `*.toml`（解析失败条目会记录在服务日志中） |
| 搜索页分页条数选择无效/分页显示错误 | 检查是否用 `v-model:page-size` 绑定并读取响应式 `pageSize`，且 `Pagination` 的 `change` 回调接收第二个参数 |
| 访问 `/admin` 返回 404 | `[admin].enabled=false` 或 `server.enableFrontend=false`；管理 API 同时返回 404 |
| 管理后台保存配置报 `permission denied` / `read-only file system` | 进程对 `CONFIG_PATH` 所在目录需有写权限（需创建 `.bak` 备份与临时文件后原子重命名）；Docker 挂载 `./config.toml:/app/config.toml:ro` 为只读时无法保存，改为可写挂载或改用环境变量/手动重载 |
| 管理后台保存报 `device or resource busy` | 单文件 bind mount 不能作为 `rename` 目标。当前版本会自动退化为原地写入并打印提示，不影响保存；若仍失败请检查挂载是否可写 |
| 保存后部分配置未生效 | `server.host` / `server.port` / `enableH2C` / `enableFrontend` 需重启进程；其余（限流、名单、代理、缓存、Registry、节点、内容开关）保存即热生效 |
| 修改密码后仍可用旧密码登录 | 检查是否设置了环境变量 `ADMIN_PASSWORD`（覆盖文件密码）；或登录会话仍有效（改密会使该用户其它会话失效，当前会话会重新签发） |
| 管理后台写请求返回 403 `CSRF_FAILED` | 页面在改密/重新登录后需使用新的 CSRF Token；刷新页面重新登录即可。跨域访问管理后台也会被同源校验拒绝 |
| 后台修改配置后 `config.toml` 注释丢失 | 保存时会整体重写文件（旧文件已备份为 `config.toml.bak`）；需要保留注释请直接编辑文件后用「从磁盘重载」 |

---

## 9. 构建与发布

### 9.1 Docker（三阶段多架构）

1. **frontend**：`node:24-alpine` → `npm ci && npm run build`（nuxt generate）
2. **builder**：`golang:1.26-alpine` → `COPY src/` + 前端 dist → `CGO_ENABLED=0` 按 `TARGETARCH` 构建，ldflags 注入版本 → **UPX -9 压缩**
3. **runtime**：`alpine`，仅二进制 + config.toml

```bash
# 本地多架构构建（不推送）
docker buildx build --platform linux/amd64,linux/arm64 -t EGithubAPI:local --build-arg VERSION=1.0.0 .

# 推送到 GHCR（需先 docker login ghcr.io）
docker buildx build --platform linux/amd64,linux/arm64 \
  -t ghcr.io/xgp2012/egithub-api:1.0.0 -t ghcr.io/xgp2012/egithub-api:latest \
  --build-arg VERSION=1.0.0 --push .
```

> `Dockerfile` 的 `ARG VERSION=dev` 用于注入 `main.Version`；镜像内二进制位于 `/app/EGithubAPI`，工作目录 `/app`。

**Docker Compose 部署**：`docker-compose.yml` 使用 `ghcr.io/xgp2012/egithub-api:latest`，挂载两项——`./config.toml:/app/config.toml`（**可写**，管理后台保存配置需生成 `.bak` 并原子重写；首次部署 `cp src/config.toml ./config.toml` 后修改）与 `./data:/app/data`（友链/赞助商数据目录，仅在配置启用 `[friends]`/`[sponsors]` 后使用，宿主机在 `./data/friends/`、`./data/sponsors/` 下每个 `*.toml` 一条记录）。已配置日志轮转（`200m × 3`）。

**一键部署脚本 `deploy-docker.sh`**：面向最终用户的封装，POSIX `sh` 编写（`dash`/`bash` 均可运行），支持 `curl … | sh` 管道执行。流程：检测 docker 与 compose 插件 → 端口探测（默认 5000，占用则顺延）→ 从镜像内 `/app/config.toml` 提取模板生成配置（失败回退内置最小配置）→ 生成 `docker-compose.yml` → 建 `data/friends`、`data/sponsors` → 拉镜像 → `compose up -d`（无 compose 时回退 `docker run`）→ 轮询 `/ready` 做健康检查 → 打印访问地址与初始账号。子命令：`--status`、`--logs`、`--check`、`--upgrade`、`--uninstall`、`--help`；参数：`--port`、`--dir`、`--image`、`--yes`。已加入 `.dockerignore`，不进入镜像构建上下文。

**更新机制（`--check` / `--upgrade`）**：`--check` 只拉取镜像并按镜像 ID 对比，报告是否有新版本；`--upgrade` 依次执行——读取运行中版本（`/ready` 的 `version` 或镜像 label `org.opencontainers.image.version`）→ 备份配置为 `config.toml.bak-upgrade` → 拉取镜像 → 比对镜像 ID（相同则判定已最新、跳过重建）→ `compose up -d` → 等待健康状态（优先读容器 `.State.Health.Status`，备选宿主机 `curl /ready`；容器退出立即判失败）→ 打印 `旧版本 → 新版本`。健康检查失败时输出最近 30 行日志并给出回滚命令。就绪等待时长可用 `EGITHUB_API_READY_TIMEOUT` 覆盖（测试用）。Dockerfile 的运行时阶段已加 OCI 标签（`title`/`description`/`source`/`version`），供版本对比读取；`VERSION` 与 `REPO_SLUG` 通过 build-arg 注入。

### 9.2 系统包（nfpm）

`packaging/nfpm.deb-rpm.yaml` / `packaging/nfpm.apk.yaml`，通过 `NFPM_ARCH` / `NFPM_VERSION` 注入；deb/rpm/apk 包名使用全小写技术标识 `egithubapi`（Debian 要求），可执行文件名为 `EGithubAPI`：

- 二进制 → `/usr/bin/EGithubAPI`；配置 → `/etc/EGithubAPI/config.toml`（noreplace，升级不覆盖）
- deb/rpm：systemd unit `packaging/EGithubAPI.service`（`CONFIG_PATH=/etc/EGithubAPI/config.toml`，`Restart=always`）
- apk：OpenRC `packaging/EGithubAPI.openrc` + logrotate `packaging/EGithubAPI.logrotate`
- maintainer/vendor：`xgp2012`

### 9.3 CI/CD（.github/workflows）

仓库只保留**一个**发布工作流 `release.yml`，一次运行同时产出 GitHub Release 与 GHCR 多架构镜像，避免前端被多个流水线重复构建。

| Workflow（显示名） | 文件 | 触发 | 流程 |
|---|---|---|---|
| 发布 | `release.yml` | 手动（输入版本） | prepare（版本/镜像名/changelog）→ frontend（前端只构建一次）→ binaries（amd64/arm64 并行：Go 编译 + UPX + tar.gz + nfpm deb/rpm/apk）→ image（复用二进制推 GHCR 多架构）→ release（聚合资产发 GitHub Release） |

**构建时间优化点**：

1. **前端只构建一次**：`frontend` job 产出 `src/dist` 并通过 artifact 下发给两个架构，避免在 arm64 的 QEMU 模拟环境里再跑一遍 `npm ci && nuxt build`。
2. **架构并行**：`binaries` 用 matrix 并行编译 amd64/arm64，墙钟时间约等于单架构。
3. **镜像复用二进制**：`image` job 通过 Dockerfile 的 `target: runtime-prebuilt` + `--build-context binaries=./docker-context` 直接打包已编译二进制，完全不进入 `frontend`/`builder` 阶段。
4. **缓存**：`setup-node` 缓存 npm、`setup-go` 缓存 go.sum 模块、`docker/build-push-action` 使用 `cache-from/to: type=gha` 复用层缓存。
5. **nfpm 用预编译包**：从 Release 下载 `nfpm_<ver>_Linux_x86_64.tar.gz` 解压，替代 `go install` 现编，省数十秒。
6. **`.dockerignore`**：排除 `web/node_modules`（约 230MB）、`docs`、`.git` 等，构建上下文从 400MB+ 降到极小，显著缩短 `load build context` 时间。
7. **并发控制**：`concurrency` 按版本号分组并 `cancel-in-progress`，重复触发不会堆积 runner。

> **Dockerfile 双通道**：默认最终阶段 `runtime` 从源码构建（`docker build -t x .` 即可本地用）；CI 使用 `runtime-prebuilt` 复用预编译二进制。两个运行时阶段都带 `HEALTHCHECK`（busybox `wget` 探测 `/ready`）。

手动触发示例：

```bash
gh workflow run "发布" --repo xgp2012/egithub-api -f version=v1.0.0
gh run watch --repo xgp2012/egithub-api --exit-status   # 跟踪进度
```

> **版本号约定**：输入 `v1.0.0` 时，Release tag 与资产名前缀用 `v1.0.0`；镜像 tag 会剥离前导 `v` 得到 `1.0.0`，并同时推送 `1.0.0` 与 `latest`。工作流不会自动创建 git tag。
>
> **仓库归属**：本仓库基于上游 fork，当前托管于 `xgp2012/egithub-api`；`install.sh`、README、nfpm homepage、`src/main.go` 启动文案、`web/app/components/AppShell.vue` 页脚等仓库地址均已指向该仓库，GHCR 镜像名在 `prepare` job 中由 `github.repository` 转小写得到 `ghcr.io/xgp2012/egithub-api`。LICENSE 版权声明、上游 issue 链接保持原样；文档站 `site` 仍为上游域名 `docs.52013120.xyz`，如需自有域名需另行替换。
>
> **文档站发布**：原 `docs.yml` 已移除。需要发布文档时本地执行 `cd docs && npm ci && npm run build`，或将构建产物部署到自有托管；GitHub Pages 的自动部署不再由本仓库工作流承担。

---

## 10. 设计要点与注意事项

1. **流式优先**：blob、GitHub 文件、镜像 tar 全部 `io.Copy` 直通不落盘；`WriteTimeout 30min` 与之配套；缓存命中的响应统一经 `WriteCachedResponse` / `WriteTokenResponse` 回放。
2. **全局单例 + 运行期可替换**：`dockerProxy`、`globalImageStreamer`、`globalHTTPClient`、`searchHTTPClient` 以 `atomic.Pointer` 持有，配置热更新时重建；`GlobalCache`、`GlobalAccessController`、`SessionStore` 为普通单例，无生命周期管理（无优雅关闭）。
3. **配置快照与热更新**：`GetConfig()` 返回不可变 `atomic.Pointer` 快照，无锁、无深拷贝；启动时 `LoadConfig()` 加载一次，管理后台 `Save()` / `Reload()` 可发布新快照并触发 `OnConfigApplied` 钩子重建运行期组件。`server.host`/`port`/`enableH2C`/`enableFrontend` 仍需重启；友链/赞助商目录 5s TTL 热读。
4. **多层防护叠加**：IP 令牌桶（全局限流）→ 下载防抖（内容指纹 + 用户标识）→ 一次性令牌（防重放、IP/UA 绑定）。
5. **错误处理**：以"日志 + 状态码"为主，无重试（搜索模块除外，3 次重试 + 退避）；tar 流开始输出后禁止再写响应体。
6. **gitignore**：`src/dist/`、`web/.nuxt/`、`web/.output/`、`docs/node_modules/`、`docs/dist/`、`/data/`、`/src/data/` 不入库，仅构建/运行期生成。
7. **lockfile 即契约**：Docker 与 CI 均用 `npm ci` 安装（严格校验 `package-lock.json`），升级依赖必须在本地完整跑通 `npm ci && npm run build` 后再提交锁文件。
8. **前端产物契约**：`nuxt.config.ts` 中 `ssr: false`、`buildAssetsDir: 'assets/'`、`nitro.output.publicDir → ../src/dist` 三项与 Go embed 一一对应，改动任一项都会破坏单二进制交付。
9. **静态资源加速**：gzip 预压缩在启动时完成（见 4.1）；`/assets/*` 文件名含内容 hash，可 `immutable` 长缓存，因此 `index.html` 必须保持 `no-cache`，否则发版后客户端会拿旧 hash 引用而 404。
10. **本地内容不入仓库**：友链/赞助商数据（`[friends]`/`[sponsors]` 的 dataDir，默认 `data/friends`、`data/sponsors`）只存在于部署服务器本地，已在 gitignore 中排除 `/data/` 与 `/src/data/`；一条一个 TOML 文件，5s TTL 热加载（见 5.7）。
11. **前端交互细节**：`Pagination` 默认 `showSizeChanger`，必须绑定 `v-model:page-size`；搜索/标签请求需用序号防竞态；`useNodes` 默认 origin 遵循 `window.location.origin`；`localStorage` 访问统一 try/catch 降级。
12. **管理后台安全**：默认启用且默认凭据 admin/admin，首次登录强制改密；密码仅以 bcrypt 哈希落盘，导出脱敏；会话 Cookie `HttpOnly`+`SameSite=Lax`（HTTPS 下自动 `Secure`），写请求双提交 CSRF + 同源校验；登录失败按 IP 限速。管理 API 未在 `RateLimitMiddleware` 豁免（仅 `/admin*` 页面路径豁免），`/api/admin/*` 仍计入 IP 限流。会话存于内存，重启后需重新登录。
13. **管理后台热更新边界**：保存配置会整体重写 `config.toml`（注释丢失，旧文件备份为 `.bak`）；`Save` 先校验再写盘，写盘失败不替换运行时快照。管理后台写入内容条目使用临时文件 + 原子重命名，并立即失效对应内容缓存。
