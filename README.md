<div align="center">

# EGithubAPI

**一站式 Docker / GitHub / Hugging Face 加速代理，单二进制部署，自带管理后台**

[![Release](https://img.shields.io/github/v/release/xgp2012/egithub-api?label=release)](https://github.com/xgp2012/egithub-api/releases)
[![GHCR](https://img.shields.io/badge/ghcr.io-xgp2012%2Fegithub--api-blue)](https://github.com/xgp2012/egithub-api/pkgs/container/egithub-api)
[![License](https://img.shields.io/github/license/xgp2012/egithub-api)](LICENSE)

[功能特性](#功能特性) · [快速部署](#快速部署) · [管理后台](#管理后台) · [配置](#配置) · [反向代理](#反向代理与-https) · [文档](#文档)

</div>

---

## 这是什么

EGithubAPI 是一个用 Go 编写的自托管加速代理服务。它解决三类问题：

- **拉不动 Docker 镜像** —— 兼容 Registry v2 协议，`docker pull yourdomain.com/nginx` 即可走你的服务器
- **下载 GitHub / Hugging Face 慢** —— Release、Raw、Git Clone、模型权重全部可加速
- **没有 Docker 环境却要镜像** —— 在线流式打包成 `docker load` 可用的 tar，直接下载

全部功能打包在一个二进制里（前端 SPA 已内嵌），不依赖外部数据库、Redis 或 Node 运行时。

## 功能特性

| 能力 | 说明 |
|---|---|
| 🐳 **Docker 镜像加速** | 兼容 Registry API v2；支持 Docker Hub、GHCR、GCR、Quay、registry.k8s.io；纯流式转发，不落盘 |
| 📦 **离线镜像包** | 无需本地 Docker，在线打包单镜像或批量 tar，`docker load` 直接可用 |
| 📁 **GitHub 加速** | Release、Raw、Git Clone、`api.github.com`；`.sh` / `.ps1` 脚本内 URL 自动改写 |
| 🤖 **Hugging Face 加速** | 模型文件与 LFS 大文件下载 |
| 🔍 **镜像搜索** | Web 界面搜索 Docker Hub、浏览标签与架构 |
| 🛡️ **多层防护** | IP 令牌桶限流（IPv6 按 `/64`）、IP 黑白名单、仓库/镜像黑白名单（通配符） |
| 🌐 **上游代理** | 可选 SOCKS5 / HTTP 出站代理，适配特殊网络 |
| 🖥️ **管理后台** | `/admin` 在线改配置、管友链/赞助商、清缓存、看统计，改完即生效 |
| ⚡ **单二进制** | Go 静态编译，无外部依赖；提供 `deb` / `rpm` / `apk` 与多架构 Docker 镜像 |
| 🔧 **配置简单** | `config.toml` + 环境变量覆盖，开箱即用 |

## 快速部署

三种方式任选其一。**推荐用一键脚本**，它会自动处理配置文件、数据目录和端口占用。

### 方式一：一键脚本（推荐）

登录服务器，一条命令搞定：

```bash
curl -fsSL https://raw.githubusercontent.com/xgp2012/egithub-api/main/deploy-docker.sh | sh
```

脚本会自动完成：检测 Docker → 选择可用端口 → 生成 `config.toml` 与 `docker-compose.yml` → 创建数据目录 → 拉取镜像 → 启动 → 健康检查 → 打印访问地址与初始账号。

也可以下载后带参数运行，更可控：

```bash
# 下载脚本
curl -fsSL -o deploy-docker.sh https://raw.githubusercontent.com/xgp2012/egithub-api/main/deploy-docker.sh
chmod +x deploy-docker.sh

# 交互式部署（会询问端口）
./deploy-docker.sh

# 指定端口、非交互
./deploy-docker.sh --port 8080 --yes

# 部署到指定目录
./deploy-docker.sh --dir /opt/egithubapi
```

其他子命令：

| 命令 | 作用 |
|---|---|
| `./deploy-docker.sh --dir <目录>` | 部署到指定目录（默认当前目录） |
| `./deploy-docker.sh --image <镜像>` | 覆盖镜像地址（默认 GHCR latest） |
| `./deploy-docker.sh --status` | 查看容器状态与健康检查结果 |
| `./deploy-docker.sh --logs` | 跟踪实时日志 |
| `./deploy-docker.sh --check` | 检查是否有新版本（不做任何改动） |
| `./deploy-docker.sh --upgrade` | 更新到最新版本：备份配置 → 拉取镜像 → 重建 → 健康检查；失败时打印回滚命令 |
| `./deploy-docker.sh --uninstall` | 停止并删除容器（配置与数据保留） |
| `./deploy-docker.sh --help` | 查看全部参数 |

### 方式二：Docker Compose

适合需要自己定制编排的场景（加反向代理、改网络等）。

```bash
# 1. 准备目录与配置
mkdir -p egithubapi && cd egithubapi
curl -fsSL -o config.toml https://raw.githubusercontent.com/xgp2012/egithub-api/main/src/config.toml

# 2. 写编排文件
cat > docker-compose.yml <<'EOF'
services:
  EGithubAPI:
    image: ghcr.io/xgp2012/egithub-api:latest
    container_name: EGithubAPI
    restart: always
    ports:
      - "5000:5000"
    volumes:
      - ./config.toml:/app/config.toml   # 需可写，管理后台保存配置要用
      - ./data:/app/data
    logging:
      driver: json-file
      options:
        max-size: "200m"
        max-file: "3"
EOF

# 3. 启动
mkdir -p data
docker compose up -d

# 4. 验证
curl http://127.0.0.1:5000/ready
```

> 进 https://github.com/xgp2012/egithub-api 仓库根目录直接 `docker compose up -d` 也可以，但记得先 `cp src/config.toml ./config.toml`。

### 方式三：docker run

最短路径，但后续升级要手动处理：

```bash
docker run -d \
  --name EGithubAPI \
  --restart always \
  -p 5000:5000 \
  -v "$PWD/config.toml:/app/config.toml" \
  -v "$PWD/data:/app/data" \
  ghcr.io/xgp2012/egithub-api:latest
```

### 方式四：系统包安装

不想用 Docker 时，装成系统服务（自动识别 `amd64` / `arm64` 与 `apt` / `dnf` / `apk`）：

```bash
curl -fsSL https://raw.githubusercontent.com/xgp2012/egithub-api/main/install.sh | sudo sh
```

配置文件在 `/etc/EGithubAPI/config.toml`，systemd / OpenRC 服务会自动注册并启动。

### 部署后验证

```bash
# 健康检查
curl http://127.0.0.1:5000/ready
# {"ready":true,"service":"EGithubAPI","version":"v1.0.0",...}

# 实际拉个镜像试试
docker pull 127.0.0.1:5000/nginx
```

浏览器打开 `http://<你的服务器IP>:5000/` 可以看到前台界面，`/admin` 是管理后台。

## 管理后台

首次部署后访问 `http://<服务器IP>:5000/admin`：

1. 默认账号 **`admin` / `admin`**
2. 首次登录会被强制跳转到改密页，设置新密码（至少 8 位，需含字母和数字）
3. 新密码以 bcrypt 哈希写入 `config.toml`，容器重启后仍有效

后台可以做的事：

| 页面 | 功能 |
|---|---|
| 仪表盘 | 版本、运行时长、请求统计（成功/失败/类别分布/耗时）、缓存与限流概览 |
| 核心配置 | 在线改限流、IP 黑白名单、仓库黑白名单、上游代理、缓存 TTL、加速节点、改管理员密码 |
| Registry 映射 | 增删改 `[registries.*]` 上游 |
| 友情链接 / 赞助商 | 表单化增删改，保存即刻在前台生效 |
| 缓存管理 | 查看缓存条目数，一键清空 |

保存配置时会先备份为 `config.toml.bak` 再原子重写。**限流、IP/仓库黑白名单、上游代理、下载上限、缓存开关与 TTL、Registry 映射、加速节点、内容开关与条目都立即生效**；`server.host`、`server.port`、`server.enableH2C`、`server.enableFrontend` 属于启动期参数，需要重启进程才生效。

> ⚠️ 后台保存需要 `config.toml` 可写，**不要**用 `:ro` 只读挂载。若坚持只读，可用环境变量 `ADMIN_PASSWORD` 设置初始密码。

## 配置

配置文件是 `config.toml`，完整说明见 [docs/src/content/docs/configuration/reference.mdx](docs/src/content/docs/configuration/reference.mdx)。常用片段：

```toml
[server]
port = 5000
fileSize = "2GB"          # GitHub 单文件大小上限
enableFrontend = true     # 是否启用 Web 界面

[rateLimit]
requestLimit = 500        # 每 IP 每周期请求数
periodHours = 3.0         # 限流周期

[security]                # IP 层：限流豁免 / 直接封禁
whiteList = ["127.0.0.1"]
blackList = []

[access]                  # 仓库层：允许 / 禁止代理哪些镜像与仓库
whiteList = []            # 为空表示不限制
blackList = ["baduser/*"]
proxy = ""                # 可选 socks5://127.0.0.1:1080 或 http://127.0.0.1:8080

[admin]
enabled = true
username = "admin"
sessionHours = 24
rememberDays = 7
```

常用环境变量（优先级高于配置文件）：

| 变量 | 作用 |
|---|---|
| `SERVER_PORT` | 监听端口 |
| `RATE_LIMIT` / `RATE_PERIOD_HOURS` | 限流配额与周期 |
| `IP_WHITELIST` / `IP_BLACKLIST` | IP 名单，逗号分隔，**设置即整体替换**文件内容 |
| `ACCESS_PROXY` | 上游代理地址，设为空串清除 |
| `ADMIN_PASSWORD` | 管理员密码，覆盖文件中的哈希 |
| `CONFIG_PATH` | 配置文件路径 |

## 使用示例

把 `yourdomain.com` 换成你的域名或 `IP:端口`。

```bash
# Docker 镜像加速（Docker Hub 官方镜像）
docker pull yourdomain.com/nginx
docker pull yourdomain.com/library/redis:7

# 加速其他 Registry
docker pull yourdomain.com/ghcr.io/owner/app:tag
docker pull yourdomain.com/quay.io/prometheus/node-exporter

# GitHub Release / Raw / Clone
wget "https://yourdomain.com/https://github.com/owner/repo/releases/download/v1.0.0/app.tar.gz"
curl -O "https://yourdomain.com/https://raw.githubusercontent.com/owner/repo/main/README.md"
git clone https://yourdomain.com/https://github.com/owner/repo.git

# Hugging Face 模型
wget "https://yourdomain.com/https://huggingface.co/bert-base-uncased/resolve/main/pytorch_model.bin"
```

配置 Docker daemon 全局走代理（`/etc/docker/daemon.json`）：

```json
{
  "registry-mirrors": ["https://yourdomain.com"]
}
```

> 注意：部分镜像路径带端口或特殊字符时语法会变，具体见 [Docker 镜像加速文档](docs/src/content/docs/guides/docker-mirror.mdx)。

## 反向代理与 HTTPS

**生产环境不要长期暴露裸 `http://IP:5000`**：既没有加密，也容易被人当成免费代理滥用。

推荐拓扑：

```
用户 → CDN（可选）→ Caddy / Nginx（TLS）→ EGithubAPI:5000
```

### Caddy（最省事，自动签证书）

```caddyfile
yourdomain.com {
    reverse_proxy 127.0.0.1:5000 {
        header_up X-Real-IP {remote}
        header_up X-Forwarded-For {remote}
        header_up X-Forwarded-Proto {scheme}
        header_up X-Forwarded-Host {host}
    }
}
```

### Nginx

```nginx
location / {
    proxy_pass http://127.0.0.1:5000;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $remote_addr;   # 用 $remote_addr，不要用 proxy_add_x_forwarded_for
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-Host $host;

    proxy_buffering off;              # 大文件流式下载建议关闭
    proxy_request_buffering off;
    client_max_body_size 0;
}
```

**关键点**：反代必须**覆盖写** `X-Forwarded-For`（不要 append），否则限流会被绕过；`X-Forwarded-Proto` 也影响管理后台 Cookie 是否加 `Secure`。

### 容器内跑反代

把 EGithubAPI 的 `ports` 改成仅内网可达，让 Caddy 走 compose 内部网络：

```yaml
services:
  EGithubAPI:
    image: ghcr.io/xgp2012/egithub-api:latest
    expose: ["5000"]          # 不映射到宿主机公网
    volumes:
      - ./config.toml:/app/config.toml
      - ./data:/app/data

  caddy:
    image: caddy:2-alpine
    restart: always
    ports: ["80:80", "443:443"]
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile:ro
      - caddy_data:/data
    depends_on: [EGithubAPI]

volumes:
  caddy_data:
```

## 升级

配置与数据都在宿主机（`config.toml`、`data/`），升级不会丢。

### 用脚本更新（推荐）

```bash
# 先检查有没有新版本（不做任何改动）
./deploy-docker.sh --check

# 执行更新
./deploy-docker.sh --upgrade
```

`--upgrade` 会依次完成：

1. 读取当前运行版本（来自 `/ready` 或镜像 label）
2. **备份配置**为 `config.toml.bak-upgrade`
3. 拉取新镜像，对比镜像 ID 判断是否真有更新 —— 已是最新则跳过，不重启容器
4. 重建容器（配置与数据保留）
5. 等待健康检查通过（优先用镜像内置 `HEALTHCHECK`）
6. 打印版本变化：`v1.0.0 → v1.1.0`

**如果新版本启动失败**，脚本会打印最近日志并给出回滚命令：

```bash
cp config.toml.bak-upgrade config.toml && docker compose up -d
```

### 手动更新

```bash
# Compose
docker compose pull && docker compose up -d

# 系统包
curl -fsSL https://raw.githubusercontent.com/xgp2012/egithub-api/main/install.sh | sudo sh
```

### 回滚到指定版本

```bash
./deploy-docker.sh --image ghcr.io/xgp2012/egithub-api:1.0.0 --upgrade
```

> 发布历史见 [Releases](https://github.com/xgp2012/egithub-api/releases)。

## 本项目自带的发布流程

仓库只保留一个发布工作流 `.github/workflows/release.yml`，手动输入版本号后一次运行同时产出：

- **GHCR 多架构镜像** —— `ghcr.io/xgp2012/egithub-api:{版本,latest}`（amd64 + arm64）
- **GitHub Release** —— `tar.gz` 与 `deb` / `rpm` / `apk` 安装包

前端只构建一次、两架构并行编译、镜像复用已编译二进制，详细设计见 [DEVELOPMENT.md](DEVELOPMENT.md)。

## 文档

仓库内 `docs/` 是完整的 Astro Starlight 文档站（中英双语）：

| 文档 | 内容 |
|---|---|
| [快速开始](docs/src/content/docs/getting-started/quick-start.mdx) | 三种部署方式与首次配置 |
| [Docker 部署](docs/src/content/docs/deployment/docker.mdx) | Compose 细节、后台、日志轮转 |
| [推荐部署架构](docs/src/content/docs/deployment/architecture.mdx) | 拓扑选型与安全要求 |
| [反向代理](docs/src/content/docs/deployment/reverse-proxy.mdx) | Caddy / Nginx 完整配置 |
| [config.toml 参考](docs/src/content/docs/configuration/reference.mdx) | 全部配置项 |
| [环境变量](docs/src/content/docs/configuration/environment.mdx) | 全部环境变量 |
| [Docker 镜像加速](docs/src/content/docs/guides/docker-mirror.mdx) | 各场景用法与限制 |
| [GitHub 加速](docs/src/content/docs/guides/github-proxy.mdx) | 支持范围与脚本改写 |
| [离线镜像包](docs/src/content/docs/guides/offline-images.mdx) | 无 Docker 环境导出镜像 |
| [Kubernetes / containerd](docs/src/content/docs/guides/kubernetes-containerd.mdx) | 集群侧配置 |
| [安全概述](docs/src/content/docs/security/overview.mdx) | 风险与最佳实践 |
| [常见问题](docs/src/content/docs/faq.mdx) | 排障 |

本地构建文档站：

```bash
cd docs && npm ci && npm run build   # 产物在 docs/dist
```

## 开发

```bash
# 环境：Go 1.26+、Node 24+

# 后端（首次需建占位目录以通过 go:embed）
cd src && mkdir -p dist && touch dist/.keep && go run .

# 前端（/api 自动代理到 127.0.0.1:5000）
cd web && npm ci && npm run dev

# 完整构建单二进制
cd web && npm ci && npm run build   # 产物 → src/dist
cd ../src && go build -ldflags="-s -w" -o EGithubAPI .

# 测试
cd src && go test ./...
```

架构说明、模块职责、热更新机制见 [DEVELOPMENT.md](DEVELOPMENT.md)。

## 界面预览

![界面预览](.github/demo/demo.png)

## 免责声明

- 本程序仅供学习交流使用，请勿用于非法用途
- 使用本程序需遵守当地法律法规
- 作者不对使用者的任何行为承担责任

---

<div align="center">

如果这个项目对你有帮助，欢迎点个 ⭐ Star

</div>
