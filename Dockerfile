# syntax=docker/dockerfile:1
#
# 两种构建方式：
#
#   1) 本地从源码一把梭（默认最终阶段 runtime）：
#        docker build -t egithubapi:local .
#      前端、Go 编译都在镜像内完成。
#
#   2) 复用已编译产物（CI 发布流水线使用，target=runtime-prebuilt）：
#        docker buildx build --target runtime-prebuilt \
#          --build-context binaries=./docker-context \
#          -t ghcr.io/xgp2012/egithub-api:latest --push .
#      docker-context/ 需包含 EGithubAPI-amd64 与 EGithubAPI-arm64。
#      该阶段完全不触碰 frontend / builder，因此不会在多架构（arm64 走 QEMU）
#      构建里重复执行 npm ci / nuxt build —— 这是发布流水线最大的提速点。

# ---------- 阶段 1：前端（仅从源码构建时需要） ----------
FROM node:24-alpine AS frontend

WORKDIR /web
# 先只拷依赖清单：依赖没变时可命中缓存层，直接跳过 npm ci
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund

COPY web/ ./
RUN npm run build

# ---------- 阶段 2：Go 编译（仅从源码构建时需要） ----------
FROM golang:1.26-alpine AS builder

ARG TARGETARCH
ARG VERSION=dev
ARG REPO_SLUG=xgp2012/egithub-api

WORKDIR /app
# 同理：只在依赖变化时重新下载模块
COPY src/go.mod src/go.sum ./
RUN go mod download

COPY src/ ./
# 用前端阶段的最新产物覆盖仓库里可能存在的旧 dist
COPY --from=frontend /src/dist ./dist

RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} \
    go build -ldflags="-s -w -X main.Version=${VERSION}" -trimpath -o EGithubAPI .

# ---------- 阶段 3a：运行时（复用 CI 预编译二进制） ----------
FROM alpine AS runtime-prebuilt

ARG TARGETARCH
ARG VERSION=dev

WORKDIR /app
RUN apk add --no-cache ca-certificates tzdata

# binaries 是通过 --build-context 传入的本地目录，内含 EGithubAPI-amd64 / EGithubAPI-arm64
COPY --from=binaries EGithubAPI-${TARGETARCH} ./EGithubAPI
COPY src/config.toml ./config.toml
RUN chmod 0755 ./EGithubAPI

# OCI 标准标签，便于部署脚本与镜像仓库对比版本
LABEL org.opencontainers.image.title="EGithubAPI" \
      org.opencontainers.image.description="Docker/GitHub/HuggingFace acceleration proxy" \
      org.opencontainers.image.source="https://github.com/${REPO_SLUG}" \
      org.opencontainers.image.version="${VERSION}"

EXPOSE 5000

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:5000/ready || exit 1

CMD ["./EGithubAPI"]

# ---------- 阶段 3b：运行时（从源码构建，默认阶段） ----------
FROM alpine AS runtime

ARG VERSION=dev
ARG REPO_SLUG=xgp2012/egithub-api

WORKDIR /app
RUN apk add --no-cache ca-certificates tzdata

COPY --from=builder /app/EGithubAPI .
COPY --from=builder /app/config.toml .

LABEL org.opencontainers.image.title="EGithubAPI" \
      org.opencontainers.image.description="Docker/GitHub/HuggingFace acceleration proxy" \
      org.opencontainers.image.source="https://github.com/${REPO_SLUG}" \
      org.opencontainers.image.version="${VERSION}"

EXPOSE 5000

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:5000/ready || exit 1

CMD ["./EGithubAPI"]
