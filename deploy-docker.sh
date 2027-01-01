#!/usr/bin/env sh
#
# EGithubAPI 一键 Docker 部署脚本
#
# 用法：
#   ./deploy-docker.sh                  交互式部署（推荐，首次运行）
#   ./deploy-docker.sh --port 8080      指定对外端口
#   ./deploy-docker.sh --yes            非交互，使用默认值
#   ./deploy-docker.sh --check          检查是否有新版本（不做改动）
#   ./deploy-docker.sh --upgrade        更新到最新镜像（备份配置、健康检查、失败回滚提示）
#   ./deploy-docker.sh --status         查看运行状态
#   ./deploy-docker.sh --logs           跟踪日志
#   ./deploy-docker.sh --uninstall      停止并删除容器（保留配置与数据）
#
# 环境变量：
#   EGITHUB_API_IMAGE   镜像地址，默认 ghcr.io/xgp2012/egithub-api:latest
#   EGITHUB_API_DIR     部署目录，默认当前目录
#
set -eu

# ---------- 默认值 ----------
REPO="${REPO:-xgp2012/egithub-api}"
IMAGE="${EGITHUB_API_IMAGE:-ghcr.io/xgp2012/egithub-api:latest}"
DEPLOY_DIR="${EGITHUB_API_DIR:-$PWD}"
CONTAINER_NAME="EGithubAPI"
SERVICE_NAME="EGithubAPI"
DEFAULT_PORT=5000

PORT=""
ASSUME_YES=0
MODE="deploy"

# ---------- 输出辅助 ----------
if [ -t 1 ] && [ "${NO_COLOR:-}" = "" ]; then
    C_RESET='\033[0m'
    C_INFO='\033[36m'
    C_OK='\033[32m'
    C_WARN='\033[33m'
    C_ERR='\033[31m'
    C_BOLD='\033[1m'
else
    C_RESET=''
    C_INFO=''
    C_OK=''
    C_WARN=''
    C_ERR=''
    C_BOLD=''
fi

info() { printf "${C_INFO}==>${C_RESET} %s\n" "$*"; }
ok()   { printf "${C_OK}  ✓${C_RESET} %s\n" "$*"; }
warn() { printf "${C_WARN}  !${C_RESET} %s\n" "$*" >&2; }
err()  { printf "${C_ERR}  ✗${C_RESET} %s\n" "$*" >&2; }
die()  { err "$*"; exit 1; }

# ---------- 参数解析 ----------
while [ $# -gt 0 ]; do
    case "$1" in
        --port)      [ $# -ge 2 ] || die "--port 需要一个端口号"; PORT="$2"; shift 2 ;;
        --port=*)    PORT="${1#*=}"; shift ;;
        --dir)       [ $# -ge 2 ] || die "--dir 需要一个目录"; DEPLOY_DIR="$2"; shift 2 ;;
        --dir=*)     DEPLOY_DIR="${1#*=}"; shift ;;
        --image)     [ $# -ge 2 ] || die "--image 需要镜像地址"; IMAGE="$2"; shift 2 ;;
        --image=*)   IMAGE="${1#*=}"; shift ;;
        -y|--yes)    ASSUME_YES=1; shift ;;
        --upgrade)   MODE="upgrade"; shift ;;
        --check)     MODE="check"; shift ;;
        --status)    MODE="status"; shift ;;
        --logs)      MODE="logs"; shift ;;
        --uninstall) MODE="uninstall"; shift ;;
        -h|--help)
            sed -n '3,20p' "$0" | sed 's/^# \{0,1\}//'
            exit 0
            ;;
        *) die "未知参数：$1（使用 --help 查看用法）" ;;
    esac
done

# ---------- 交互辅助 ----------
ask() {
    # ask <提示语> <默认值>
    prompt="$1"
    default="$2"
    if [ "$ASSUME_YES" -eq 1 ] || [ ! -t 0 ]; then
        printf '%s' "$default"
        return 0
    fi
    printf "${C_BOLD}%s${C_RESET} [%s]: " "$prompt" "$default" >&2
    read -r answer || answer=""
    [ -n "$answer" ] || answer="$default"
    printf '%s' "$answer"
}

confirm() {
    # confirm <提示语>，默认 yes
    if [ "$ASSUME_YES" -eq 1 ] || [ ! -t 0 ]; then
        return 0
    fi
    printf "${C_BOLD}%s${C_RESET} [Y/n]: " "$1" >&2
    read -r answer || answer=""
    case "$answer" in
        ""|y|Y|yes|YES) return 0 ;;
        *) return 1 ;;
    esac
}

# ---------- 环境检测 ----------
is_docker_running() {
    docker info >/dev/null 2>&1
}

compose_cmd() {
    # 优先 docker compose（v2 插件），回退 docker-compose
    if docker compose version >/dev/null 2>&1; then
        printf 'docker compose'
    elif command -v docker-compose >/dev/null 2>&1; then
        printf 'docker-compose'
    else
        printf ''
    fi
}

need_docker() {
    command -v docker >/dev/null 2>&1 || die "未检测到 docker，请先安装 Docker：https://docs.docker.com/engine/install/"
    is_docker_running || die "Docker 未运行，请先启动 Docker 服务（systemctl start docker）"
}

# ---------- 端口选择 ----------
pick_port() {
    if [ -n "$PORT" ]; then
        case "$PORT" in
            ''|*[!0-9]*) die "端口必须是数字：$PORT" ;;
        esac
        [ "$PORT" -ge 1 ] && [ "$PORT" -le 65535 ] || die "端口越界（1-65535）：$PORT"
        printf '%s' "$PORT"
        return 0
    fi

    # 默认 5000，被占用则自动 +1 探测，最多试 20 个
    candidate=$DEFAULT_PORT
    i=0
    while [ "$i" -lt 20 ]; do
        if ! port_in_use "$candidate"; then
            printf '%s' "$candidate"
            return 0
        fi
        candidate=$((candidate + 1))
        i=$((i + 1))
    done
    die "从 ${DEFAULT_PORT} 起连续 20 个端口都被占用，请用 --port 指定"
}

port_in_use() {
    port="$1"
    # 优先用 ss，其次 netstat，都没有就假定空闲
    if command -v ss >/dev/null 2>&1; then
        ss -ltn 2>/dev/null | awk '{print $4}' | grep -qE "[:.]${port}$"
    elif command -v netstat >/dev/null 2>&1; then
        netstat -ltn 2>/dev/null | awk '{print $4}' | grep -qE "[:.]${port}$"
    else
        return 1
    fi
}

# ---------- 配置文件 ----------
write_compose() {
    port="$1"
    cat > "$DEPLOY_DIR/docker-compose.yml" <<EOF
services:
  ${SERVICE_NAME}:
    image: ${IMAGE}
    container_name: ${CONTAINER_NAME}
    restart: always
    ports:
      - "${port}:5000"
    volumes:
      # 配置文件需可写：管理后台保存配置时会生成 .bak 并原子重写
      - ./config.toml:/app/config.toml
      # 友链/赞助商数据目录（每个 *.toml 一条记录）
      - ./data:/app/data
    environment:
      - TZ=Asia/Shanghai
    logging:
      driver: json-file
      options:
        max-size: "200m"
        max-file: "3"
EOF
}

bootstrap_config() {
    cfg="$DEPLOY_DIR/config.toml"
    if [ -f "$cfg" ]; then
        return 1   # 已存在，未新建
    fi

    # 优先从镜像内取官方模板，保证与当前镜像版本一致
    if docker run --rm --entrypoint cat "$IMAGE" /app/config.toml > "$cfg" 2>/dev/null; then
        :
    else
        # 镜像不可用时回退到最小可用配置
        warn "无法从镜像读取模板，使用内置最小配置"
        cat > "$cfg" <<'EOF'
[server]
host = "0.0.0.0"
port = 5000
fileSize = "2GB"
enableH2C = false
enableFrontend = true

[rateLimit]
requestLimit = 500
periodHours = 3.0

[security]
whiteList = []
blackList = []

[access]
whiteList = []
blackList = []
proxy = ""

[download]
maxImages = 10

[tokenCache]
enabled = true
defaultTTL = "20m"

[friends]
enabled = false
dataDir = "data/friends"

[sponsors]
enabled = false
dataDir = "data/sponsors"

[admin]
enabled = true
username = "admin"
sessionHours = 24
rememberDays = 7
EOF
    fi
    return 0
}

# ---------- 子命令 ----------
cmd_status() {
    need_docker
    info "容器状态"
    docker ps -a --filter "name=^${CONTAINER_NAME}$" \
        --format 'table {{.Names}}\t{{.Status}}\t{{.Ports}}' || true
    echo
    port=$(published_port)
    if [ -n "$port" ]; then
        info "健康检查 http://127.0.0.1:${port}/ready"
        if command -v curl >/dev/null 2>&1; then
            curl -fsS "http://127.0.0.1:${port}/ready" && echo || warn "健康检查失败"
        fi
    fi
}

cmd_logs() {
    need_docker
    dc=$(compose_cmd)
    if [ -n "$dc" ] && [ -f "$DEPLOY_DIR/docker-compose.yml" ]; then
        cd "$DEPLOY_DIR" && $dc logs -f --tail=100
    else
        docker logs -f --tail=100 "$CONTAINER_NAME"
    fi
}

cmd_uninstall() {
    need_docker
    info "停止并删除容器（配置文件与数据目录会保留）"
    dc=$(compose_cmd)
    if [ -n "$dc" ] && [ -f "$DEPLOY_DIR/docker-compose.yml" ]; then
        (cd "$DEPLOY_DIR" && $dc down) || true
    fi
    docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true
    ok "已移除容器。配置：$DEPLOY_DIR/config.toml，数据：$DEPLOY_DIR/data"
}

published_port() {
    docker inspect "$CONTAINER_NAME" \
        --format '{{range $p, $conf := .NetworkSettings.Ports}}{{range $conf}}{{.HostPort}}{{end}}{{end}}' \
        2>/dev/null | head -c 10
}

# container_exists 判断同名容器是否存在（含已停止的）
container_exists() {
    docker ps -a --format '{{.Names}}' 2>/dev/null | grep -qx "$CONTAINER_NAME"
}

# container_managed_by_compose 判断同名容器是否由当前目录的 compose 项目管理。
# compose 通过 label 标识归属，非本项目的容器（例如早先用 docker run 创建的）
# 与 compose 冲突，必须先移除，否则 compose up 会报 name already in use。
container_managed_by_compose() {
    project=$(docker inspect "$CONTAINER_NAME" \
        --format '{{index .Config.Labels "com.docker.compose.project"}}' 2>/dev/null || true)
    workdir=$(docker inspect "$CONTAINER_NAME" \
        --format '{{index .Config.Labels "com.docker.compose.project.working_dir"}}' 2>/dev/null || true)

    [ -n "$project" ] || return 1
    # working_dir 可能因路径写法不同（软链/相对路径）不一致，只比较能否解析到同一目录
    if [ -n "$workdir" ]; then
        cur=$(cd "$DEPLOY_DIR" 2>/dev/null && pwd -P || printf '%s' "$DEPLOY_DIR")
        old=$(cd "$workdir" 2>/dev/null && pwd -P || printf '%s' "$workdir")
        [ "$cur" = "$old" ] || return 1
    fi
    return 0
}

# resolve_container_conflict 处理同名容器冲突：
#   - 由当前 compose 项目管理的容器：交给 compose up 接管，不动
#   - 其它来源的容器（docker run / 别的目录的 compose）：停止并移除
resolve_container_conflict() {
    container_exists || return 0

    if container_managed_by_compose; then
        info "检测到由本目录 compose 管理的容器，将由 compose 接管重建"
        return 0
    fi

    warn "已存在同名容器 ${CONTAINER_NAME}（非本目录 compose 创建），将停止并移除"
    info "其配置与数据在宿主机上，删除容器不会丢失"
    docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || \
        die "移除已有容器失败，请手动执行：docker rm -f ${CONTAINER_NAME}"
    ok "已移除旧容器"
}

# ---------- 主流程 ----------
main_deploy() {
    printf '\n%s\n' "${C_BOLD}EGithubAPI Docker 部署${C_RESET}"
    echo "----------------------------------------"

    need_docker
    ok "Docker 可用：$(docker --version 2>/dev/null | cut -d, -f1)"

    dc=$(compose_cmd)
    if [ -z "$dc" ]; then
        warn "未检测到 docker compose，将使用 docker run 直接启动"
    else
        ok "Compose 可用：$dc"
    fi

    # 目录
    [ -d "$DEPLOY_DIR" ] || die "部署目录不存在：$DEPLOY_DIR"
    cd "$DEPLOY_DIR"

    # 同名容器冲突：必须在选端口之前处理，
    # 否则旧容器占用的端口会被误判为「被其它程序占用」而顺延。
    resolve_container_conflict

    # 端口
    PICKED_PORT=$(pick_port)
    ok "对外端口：${PICKED_PORT}（容器内 5000）"
    mkdir -p data/friends data/sponsors

    # 配置
    if bootstrap_config; then
        ok "已生成 config.toml"
    else
        ok "沿用已有 config.toml"
    fi

    # 编排文件
    write_compose "$PICKED_PORT"
    ok "已写入 docker-compose.yml"

    # 拉取镜像
    info "拉取镜像 ${IMAGE}"
    docker pull "$IMAGE" || warn "拉取失败，尝试使用本地已有镜像"

    # 启动
    info "启动容器"
    if [ -n "$dc" ]; then
        # 再次确保没有同名游离容器，然后交给 compose 创建/重建
        resolve_container_conflict
        if ! $dc up -d --remove-orphans; then
            err "compose 启动失败"
            warn "排查建议："
            warn "  1) 确认端口 ${PICKED_PORT} 未被占用：ss -ltnp | grep ':${PICKED_PORT}'"
            warn "  2) 查看同名容器：docker ps -a --filter name=${CONTAINER_NAME}"
            warn "  3) 手动清理后重试：docker rm -f ${CONTAINER_NAME}"
            die "部署中止"
        fi
    else
        docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true
        docker run -d \
            --name "$CONTAINER_NAME" \
            --restart always \
            -p "${PICKED_PORT}:5000" \
            -v "$DEPLOY_DIR/config.toml:/app/config.toml" \
            -v "$DEPLOY_DIR/data:/app/data" \
            -e TZ=Asia/Shanghai \
            --log-opt max-size=200m \
            --log-opt max-file=3 \
            "$IMAGE" >/dev/null
    fi

    # 等待就绪
    info "等待服务就绪"
    i=0
    ready=0
    while [ "$i" -lt 30 ]; do
        if command -v curl >/dev/null 2>&1; then
            if curl -fsS "http://127.0.0.1:${PICKED_PORT}/ready" >/dev/null 2>&1; then
                ready=1
                break
            fi
        else
            sleep 1
            ready=1
            break
        fi
        sleep 1
        i=$((i + 1))
    done

    echo
    echo "========================================"
    if [ "$ready" -eq 1 ]; then
        ok "部署完成"
    else
        warn "容器已启动，但健康检查尚未通过（可能仍在启动中）"
    fi
    echo
    lan_ip=$(hostname -I 2>/dev/null | awk '{print $1}' || true)
    [ -n "${lan_ip:-}" ] || lan_ip="<服务器IP>"
    echo "  前台首页：  http://${lan_ip}:${PICKED_PORT}/"
    echo "  管理后台：  http://${lan_ip}:${PICKED_PORT}/admin"
    echo "  健康检查：  http://${lan_ip}:${PICKED_PORT}/ready"
    echo
    echo "  初始账号：  admin / admin（首次登录强制修改密码）"
    echo "  配置目录：  ${DEPLOY_DIR}/config.toml"
    echo "  数据目录：  ${DEPLOY_DIR}/data"
    echo "========================================"
    echo
    echo "常用命令："
    echo "  ./deploy-docker.sh --status     查看状态"
    echo "  ./deploy-docker.sh --logs       跟踪日志"
    echo "  ./deploy-docker.sh --check      检查新版本"
    echo "  ./deploy-docker.sh --upgrade    更新到最新版本"
    echo "  ./deploy-docker.sh --uninstall  停止并删除容器"
    echo
    warn "公网部署请务必配置反向代理与 HTTPS，不要长期暴露裸 HTTP 端口"
}

# service_version 从 /ready 读取运行中服务的版本号（失败返回空）
service_version() {
    port="$1"
    [ -n "$port" ] || return 0
    command -v curl >/dev/null 2>&1 || return 0
    body=$(curl -fsS --max-time 3 "http://127.0.0.1:${port}/ready" 2>/dev/null || true)
    [ -n "$body" ] || return 0
    # 从 JSON 里取 "version":"xxx"，不依赖 jq
    printf '%s' "$body" | sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p'
}

# image_label_version 读取镜像上的 OCI version 标签（未能读取返回空）
image_label_version() {
    docker inspect "$1" \
        --format '{{index .Config.Labels "org.opencontainers.image.version"}}' 2>/dev/null || true
}

# image_digest 返回镜像 digest，用于判断是否真的拉到了新版本
image_digest() {
    docker image inspect "$1" --format '{{.Id}}' 2>/dev/null || true
}

# wait_ready 轮询 /ready，成功返回 0；超过给定秒数返回 1
wait_ready() {
    port="$1"
    timeout="${2:-30}"
    # 允许通过环境变量覆盖，便于测试与特殊部署环境
    timeout="${EGITHUB_API_READY_TIMEOUT:-$timeout}"
    i=0
    while [ "$i" -lt "$timeout" ]; do
        # 优先用容器自带的 HEALTHCHECK（镜像内 busybox wget），
        # 不依赖宿主机能否访问映射端口，也不要求宿主机装 curl
        if docker inspect "$CONTAINER_NAME" \
            --format '{{if .State.Health}}{{.State.Health.Status}}{{end}}' 2>/dev/null \
            | grep -q '^healthy$'; then
            return 0
        fi
        # 备选：宿主机直连映射端口
        if command -v curl >/dev/null 2>&1 && [ -n "$port" ]; then
            if curl -fsS --max-time 2 "http://127.0.0.1:${port}/ready" >/dev/null 2>&1; then
                return 0
            fi
        fi
        # 容器已退出则立即失败，不用等满超时
        running=$(docker inspect "$CONTAINER_NAME" \
            --format '{{.State.Running}}' 2>/dev/null || echo false)
        if [ "$running" != "true" ]; then
            return 1
        fi
        if [ "$i" -eq 2 ] && ! command -v curl >/dev/null 2>&1; then
            # 既没有 HEALTHCHECK 也没有 curl：无法探测，按成功处理避免误报
            return 0
        fi
        sleep 1
        i=$((i + 1))
    done
    return 1
}

# container_healthy_quick 用于部署完成后的一次快速判定（不长时间等待）
container_running() {
    [ "$(docker inspect "$CONTAINER_NAME" --format '{{.State.Running}}' 2>/dev/null || echo false)" = "true" ]
}

# main_check 只检查是否有新版本，不做任何改动
main_check() {
    need_docker
    [ -d "$DEPLOY_DIR" ] || die "部署目录不存在：$DEPLOY_DIR"
    cd "$DEPLOY_DIR"

    port=$(published_port)
    running_image=$(docker inspect "$CONTAINER_NAME" \
        --format '{{.Config.Image}}' 2>/dev/null || true)
    [ -n "$running_image" ] || running_image="$IMAGE"

    current=$(service_version "$port")
    [ -n "$current" ] || current=$(image_label_version "$running_image")
    [ -n "$current" ] || current="未知"

    printf '\n%s\n' "${C_BOLD}EGithubAPI 版本检查${C_RESET}"
    echo "----------------------------------------"
    ok "运行中版本：${current}"
    ok "运行中镜像：${running_image}"

    info "查询远程镜像"
    if ! docker pull -q "$IMAGE" >/dev/null 2>&1; then
        warn "无法拉取远程镜像（网络或认证问题），跳过对比"
        echo
        echo "如需强制更新：./deploy-docker.sh --upgrade"
        return 0
    fi

    latest=$(image_label_version "$IMAGE")
    [ -n "$latest" ] || latest="未知"

    old_digest=$(image_digest "$running_image")
    new_digest=$(image_digest "$IMAGE")

    echo
    if [ -n "$old_digest" ] && [ "$old_digest" = "$new_digest" ]; then
        ok "已是最新版本（${latest}）"
        echo
        return 0
    fi

    warn "发现新版本：${latest}"
    echo
    echo "执行更新：./deploy-docker.sh --upgrade"
    echo
}

main_upgrade() {
    need_docker
    [ -d "$DEPLOY_DIR" ] || die "部署目录不存在：$DEPLOY_DIR"
    cd "$DEPLOY_DIR"
    [ -f docker-compose.yml ] || die "未找到 docker-compose.yml，请先执行 ./deploy-docker.sh"

    dc=$(compose_cmd)
    [ -n "$dc" ] || die "更新需要 docker compose，请先安装 Compose 插件"

    printf '\n%s\n' "${C_BOLD}EGithubAPI 更新${C_RESET}"
    echo "----------------------------------------"

    port=$(published_port)
    [ -n "$port" ] || port=$(grep -oE '"[0-9]+:5000"' docker-compose.yml 2>/dev/null | head -1 | tr -dc '0-9' | cut -c1-5)
    running_image=$(docker inspect "$CONTAINER_NAME" \
        --format '{{.Config.Image}}' 2>/dev/null || true)
    [ -n "$running_image" ] || running_image="$IMAGE"

    old_version=$(service_version "$port")
    [ -n "$old_version" ] || old_version=$(image_label_version "$running_image")
    [ -n "$old_version" ] || old_version="未知"
    old_digest=$(image_digest "$running_image")

    ok "当前版本：${old_version}"
    ok "当前镜像：${running_image}"
    ok "配置目录：${DEPLOY_DIR}（配置与数据会保留）"

    # 记录配置以支持回滚
    backup="$DEPLOY_DIR/config.toml.bak-upgrade"
    if [ -f "$DEPLOY_DIR/config.toml" ]; then
        cp "$DEPLOY_DIR/config.toml" "$backup" 2>/dev/null \
            && ok "已备份配置：$(basename "$backup")" \
            || warn "配置备份失败，继续更新"
    fi

    info "拉取镜像 ${IMAGE}"
    if ! docker pull "$IMAGE"; then
        warn "拉取失败，将使用本地已有镜像继续"
    fi

    new_digest=$(image_digest "$IMAGE")
    new_version=$(image_label_version "$IMAGE")
    [ -n "$new_version" ] || new_version="未知"

    if [ -n "$old_digest" ] && [ "$old_digest" = "$new_digest" ]; then
        ok "镜像已是最新（${new_version}），无需更新"
        if [ "$ASSUME_YES" -ne 1 ] && [ -t 0 ]; then
            confirm "仍要重启容器以应用当前配置？" || { info "已取消"; return 0; }
        else
            return 0
        fi
    else
        info "新版本：${new_version}"
    fi

    # 容器可能是早先用 docker run 创建的，与 compose 同名冲突，先清理
    resolve_container_conflict

    info "重建容器"
    if ! $dc up -d --remove-orphans; then
        err "容器重建失败"
        warn "排查：docker compose logs --tail=50"
        [ -f "$backup" ] && info "配置备份仍在：${backup}"
        die "更新中止"
    fi

    info "等待服务就绪"
    if ! wait_ready "$port" 60; then
        err "新版本健康检查未通过"
        warn "最近日志："
        $dc logs --tail=30 2>/dev/null || true
        echo
        warn "可回滚到更新前的配置："
        warn "  cp ${backup} ${DEPLOY_DIR}/config.toml && $dc up -d"
        die "更新失败，服务可能需要人工介入"
    fi

    new_running=$(service_version "$port")
    [ -n "$new_running" ] || new_running="$new_version"

    echo
    echo "========================================"
    ok "更新完成"
    echo "  版本：  ${old_version} → ${new_running}"
    echo "  地址：  http://127.0.0.1:${port}/"
    echo "  后台：  http://127.0.0.1:${port}/admin"
    if [ -f "$backup" ]; then
        echo "  回滚：  cp $(basename "$backup") config.toml && $dc up -d"
    fi
    echo "========================================"
    echo
}

case "$MODE" in
    deploy)    main_deploy ;;
    upgrade)   main_upgrade ;;
    check)     main_check ;;
    status)    cmd_status ;;
    logs)      cmd_logs ;;
    uninstall) cmd_uninstall ;;
esac
