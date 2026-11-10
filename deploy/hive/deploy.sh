#!/usr/bin/env bash
# FDE2E Hive 生产部署（fde2e-cloud）
#
# 用法（在部署工作树/检出根执行）：
#   bash deploy/hive/deploy.sh                 # 全量：本地构建 SPA → 上传源码/产物 → 服务器构建镜像 → 迁移 → 起栈 → 健康断言
#   bash deploy/hive/deploy.sh --skip-web      # 跳过 SPA 构建（复用 apps/web/dist）
#   bash deploy/hive/deploy.sh --skip-images   # 跳过镜像重建（仅同步源码/产物并重启）
#
# 幂等：已存在的 /opt/fde2e/hive/.env、pgdata、secrets 一律保留；迁移与 bootstrap admin 可重跑。
# 安全：密钥只在本地临时文件与服务器 600 文件中生成/传递，绝不回显；上传后即销毁本地临时件。
#
# 前置：本机 node>=24、pnpm、ssh 别名可达（默认 fde2e-cloud）、仓库根 .env.team（SERVER_SSH_ALIAS/SERVER_IP）。
set -euo pipefail

REPO_ROOT=$(git rev-parse --show-toplevel)
DEPLOY_DIR="$REPO_ROOT/deploy/hive"
REMOTE_ROOT=/opt/fde2e/hive
SERVER_ALIAS=${SERVER_ALIAS:-fde2e-cloud}
SKIP_WEB=0
SKIP_IMAGES=0

for arg in "$@"; do
  case "$arg" in
    --skip-web) SKIP_WEB=1 ;;
    --skip-images) SKIP_IMAGES=1 ;;
    -h|--help) sed -n '2,15p' "$0"; exit 0 ;;
    *) echo "未知参数：$arg" >&2; exit 2 ;;
  esac
done

log() { printf '\n[hive-deploy] %s\n' "$*"; }
die() { printf '[hive-deploy][FATAL] %s\n' "$*" >&2; exit 1; }

# ---- 读取团队 env（只取连接信息；不打印）----
ENV_TEAM=${ENV_TEAM:-}
if [ -z "$ENV_TEAM" ]; then
  # 从检出根逐级向上找仓库根 .env.team（兼容 submodule worktree：主仓根在检出根之上）
  probe="$REPO_ROOT"
  while [ -n "$probe" ] && [ "$probe" != "/" ]; do
    if [ -f "$probe/.env.team" ]; then ENV_TEAM="$probe/.env.team"; break; fi
    probe=$(dirname "$probe")
  done
fi
if [ -n "$ENV_TEAM" ] && [ -f "$ENV_TEAM" ]; then
  set -a
  # shellcheck disable=SC1090
  . "$ENV_TEAM"
  set +a
fi
SERVER_ALIAS=${SERVER_SSH_ALIAS:-$SERVER_ALIAS}
[ -n "${SERVER_IP:-}" ] || die "SERVER_IP 未设置（仓库根 .env.team）；拒绝对未知公网 IP 部署 TURN"

command -v node >/dev/null || die "node 缺失（>=24）"
command -v pnpm >/dev/null || die "pnpm 缺失（corepack enable）"
command -v ssh >/dev/null || die "ssh 缺失"
command -v scp >/dev/null || die "scp 缺失"
NODE_MAJOR=$(node -p 'process.versions.node.split(".")[0]')
[ "$NODE_MAJOR" -ge 24 ] || die "node 版本 $NODE_MAJOR < 24（web 构建与运行时要求 Node 24）"

TAG="$(git -C "$REPO_ROOT" rev-parse --short HEAD)-$(date +%Y%m%d%H%M%S)"
TMPDIR_DEPLOY=$(mktemp -d "${TMPDIR:-/tmp}/fde2e-hive-deploy.XXXXXX")
trap 'rm -rf "$TMPDIR_DEPLOY"' EXIT

log "目标：${SERVER_ALIAS}:${REMOTE_ROOT}（镜像 tag ${TAG}）"
ssh -o BatchMode=yes -o ConnectTimeout=10 "$SERVER_ALIAS" 'true' || die "ssh 不可达：$SERVER_ALIAS"

# ---- 服务器目录与权限（幂等）----
log "1/8 准备服务器目录"
ssh -o BatchMode=yes "$SERVER_ALIAS" "
  set -e
  sudo -n install -d -m 755 '$REMOTE_ROOT' '$REMOTE_ROOT/src' '$REMOTE_ROOT/web' '$REMOTE_ROOT/secrets'
  # postgres:17-alpine 容器内 postgres uid/gid = 70
  sudo -n install -d -m 700 -o 70 -g 70 '$REMOTE_ROOT/pgdata'
  sudo -n chmod 700 '$REMOTE_ROOT/secrets'
"

# ---- .env（首建生成；已存在绝不覆盖）----
log "2/8 环境文件（已存在则复用）"
if ! ssh -o BatchMode=yes "$SERVER_ALIAS" "sudo -n test -s '$REMOTE_ROOT/.env'"; then
  ENV_TMP="$TMPDIR_DEPLOY/hive.env"
  umask 077
  {
    printf 'POSTGRES_PASSWORD=%s\n' "$(openssl rand -hex 24)"
    printf 'HIVE_PG_PORT=%s\n' "5433"
    printf 'BETTER_AUTH_SECRET=%s\n' "$(openssl rand -hex 32)"
    printf 'BETTER_AUTH_URL=https://hive.fde2e.com\n'
    printf 'BETTER_AUTH_ALLOWED_HOSTS=hive.fde2e.com\n'
    printf 'WEB_ORIGINS=https://hive.fde2e.com\n'
    printf 'SERVICE_SECRET=%s\n' "$(openssl rand -hex 32)"
    printf 'TURN_SECRET=%s\n' "$(openssl rand -hex 32)"
    printf 'TURN_EXTERNAL_IP=%s\n' "$SERVER_IP"
    printf 'TURN_REALM=fde2e.com\n'
    printf 'TURN_HOST=webrtc.fde2e.com\n'
    printf 'TURN_PORT=3479\n'
    printf 'TURN_TOTAL_QUOTA=500\n'
    printf 'TURN_USER_QUOTA=12\n'
    printf 'HIVE_API_PORT=8804\n'
    printf 'HIVE_SITE_PORT=8805\n'
    printf 'HIVE_WEBRTC_PORT=8806\n'
    printf 'HIVE_TUNNEL_PORT=8807\n'
    printf 'DB_POOL_MAX=10\n'
    printf 'DB_INVITE_POOL_MAX=2\n'
    printf 'REGISTRATION_CONCURRENCY=3\n'
    printf 'NPM_REGISTRY=https://registry.npmmirror.com\n'
    printf 'HIVE_IMAGE_TAG=local\n'
  } > "$ENV_TMP"
  scp -q "$ENV_TMP" "$SERVER_ALIAS:/tmp/fde2e-hive.env.$$"
  ssh -o BatchMode=yes "$SERVER_ALIAS" "sudo -n install -m 600 -o root -g root /tmp/fde2e-hive.env.$$ '$REMOTE_ROOT/.env' && rm -f /tmp/fde2e-hive.env.$$"
  rm -f "$ENV_TMP"
  log "  已生成服务器 .env（600，随机密钥）"
else
  log "  复用既有服务器 .env（600）"
fi

# ---- admin 初始凭据（首建生成；已存在复用；bootstrap 幂等）----
log "3/8 admin 初始凭据（600，已存在则复用）"
if ! ssh -o BatchMode=yes "$SERVER_ALIAS" "sudo -n test -s '$REMOTE_ROOT/secrets/admin-initial'"; then
  ADMIN_TMP="$TMPDIR_DEPLOY/admin-initial"
  umask 077
  {
    printf 'ADMIN_USERNAME=hiveadmin\n'
    printf 'ADMIN_PASSWORD=%s\n' "$(openssl rand -base64 24 | tr -d '\n')"
    printf 'ADMIN_DISPLAY_NAME=Hive Owner\n'
  } > "$ADMIN_TMP"
  scp -q "$ADMIN_TMP" "$SERVER_ALIAS:/tmp/fde2e-hive-admin.$$"
  ssh -o BatchMode=yes "$SERVER_ALIAS" "sudo -n install -m 600 -o root -g root /tmp/fde2e-hive-admin.$$ '$REMOTE_ROOT/secrets/admin-initial' && rm -f /tmp/fde2e-hive-admin.$$"
  rm -f "$ADMIN_TMP"
  log "  已生成初始管理员凭据文件"
else
  log "  复用初始管理员凭据文件"
fi

# ---- 本地构建 SPA（静态产物与平台无关）----
if [ "$SKIP_WEB" -eq 0 ]; then
  log "4/8 本地构建 SPA（apps/web/dist）"
  pnpm install --frozen-lockfile --filter @fde2e-hive/web... >/dev/null
  pnpm --filter @fde2e-hive/web build >/dev/null
  [ -f "$REPO_ROOT/apps/web/dist/index.html" ] || die "web 构建产物缺失：apps/web/dist/index.html"
else
  log "4/8 跳过 SPA 构建（--skip-web）"
fi

# ---- 打包源码与 SPA ----
log "5/8 打包源码与 SPA"
SRC_TAR="$TMPDIR_DEPLOY/hive-src.tar.gz"
WEB_TAR="$TMPDIR_DEPLOY/hive-web.tar.gz"
COPYFILE_DISABLE=1 tar -C "$REPO_ROOT" -czf "$SRC_TAR" \
  --exclude='node_modules' --exclude='apps/*/node_modules' --exclude='*/dist' --exclude='._*' \
  package.json pnpm-lock.yaml pnpm-workspace.yaml .dockerignore apps packages db deploy/hive deploy/tunnel
COPYFILE_DISABLE=1 tar -C "$REPO_ROOT/apps/web/dist" -czf "$WEB_TAR" --exclude='._*' .
scp -q "$SRC_TAR" "$SERVER_ALIAS:/tmp/fde2e-hive-src-$TAG.tar.gz"
scp -q "$WEB_TAR" "$SERVER_ALIAS:/tmp/fde2e-hive-web-$TAG.tar.gz"

# ---- 远程执行脚本 ----
REMOTE_SCRIPT="$TMPDIR_DEPLOY/remote.sh"
cat > "$REMOTE_SCRIPT" <<REMOTE
#!/usr/bin/env bash
set -euo pipefail
ROOT='$REMOTE_ROOT'
TAG='$TAG'
if [ '$SKIP_IMAGES' -eq 0 ]; then
  REMOTE_TAG="\$TAG"
else
  REMOTE_TAG=\$(sudo -n sed -n 's/^HIVE_IMAGE_TAG=//p' "\$ROOT/.env" | tail -1)
  [ -n "\$REMOTE_TAG" ] || { echo '[-] --skip-images 但 .env 无 HIVE_IMAGE_TAG'; exit 1; }
fi
export HIVE_IMAGE_TAG="\$REMOTE_TAG"
COMPOSE=(sudo -n env "HIVE_IMAGE_TAG=\$REMOTE_TAG" docker compose --env-file "\$ROOT/.env" -f "\$ROOT/src/deploy/hive/docker-compose.yml")
log() { printf '\n[remote] %s\n' "\$*"; }

# 官方通道（S6b）环境键：幂等补全；密钥只在服务器生成（不回显、不入库）
log "补全官方通道环境键（已存在不改）"
ENV_FILE="\$ROOT/.env"
ensure_env() {
  if ! sudo -n grep -q "^\$1=" "\$ENV_FILE"; then
    printf '%s=%s\n' "\$1" "\$2" | sudo -n tee -a "\$ENV_FILE" >/dev/null
  fi
}
ensure_env HIVE_TUNNEL_PORT 8807
ensure_env TUNNEL_SERVICE_SECRET "\$(openssl rand -hex 32)"
ensure_env FRPS_PLUGIN_SECRET "\$(openssl rand -hex 24)"
ensure_env FRPS_ADMIN_PASSWORD "\$(openssl rand -hex 16)"
ensure_env FRPS_BIND_PORT 13790
ensure_env FRPS_ADMIN_PORT 17001
ensure_env FRPS_SUBDOMAIN_HOST site.fde2e.com
ensure_env TUNNEL_FRPS_SERVER_ADDR tunnel.fde2e.com
ensure_env TUNNEL_FRPS_SERVER_PORT 13790
ensure_env TUNNEL_MAX_ACTIVE_CHANNELS 5
ensure_env TUNNEL_DAILY_CREATE_LIMIT 10
ensure_env TUNNEL_DEFAULT_EXPIRES_DAYS 30

log "解包源码与 SPA"
sudo -n rm -rf "\$ROOT/src.partial"
sudo -n install -d -m 755 "\$ROOT/src.partial"
sudo -n tar -xzf '/tmp/fde2e-hive-src-$TAG.tar.gz' -C "\$ROOT/src.partial"
sudo -n rm -rf "\$ROOT/src.old"
if [ -d "\$ROOT/src" ]; then sudo -n mv "\$ROOT/src" "\$ROOT/src.old"; fi
sudo -n mv "\$ROOT/src.partial" "\$ROOT/src"

sudo -n rm -rf "\$ROOT/web.partial"
sudo -n install -d -m 755 "\$ROOT/web.partial"
sudo -n tar -xzf '/tmp/fde2e-hive-web-$TAG.tar.gz' -C "\$ROOT/web.partial"
sudo -n rm -rf "\$ROOT/web.old"
if [ -d "\$ROOT/web" ]; then sudo -n mv "\$ROOT/web" "\$ROOT/web.old"; fi
sudo -n find "\$ROOT/web.partial" -name '._*' -delete
sudo -n find "\$ROOT/web.partial" -type d -exec chmod 755 {} +
sudo -n find "\$ROOT/web.partial" -type f -exec chmod 644 {} +
sudo -n chown -R root:root "\$ROOT/web.partial"
sudo -n mv "\$ROOT/web.partial" "\$ROOT/web"
sudo -n rm -rf "\$ROOT/web.old"

# 同步到 OpenResty 静态根（容器 /www/hive/web；原子交换）
WWW_ROOT=/opt/1panel/apps/openresty/openresty/www/hive
sudo -n install -d -m 755 "\$WWW_ROOT"
sudo -n rm -rf "\$WWW_ROOT/web.partial"
sudo -n cp -a "\$ROOT/web" "\$WWW_ROOT/web.partial"
sudo -n rm -rf "\$WWW_ROOT/web.old"
if [ -d "\$WWW_ROOT/web" ]; then sudo -n mv "\$WWW_ROOT/web" "\$WWW_ROOT/web.old"; fi
sudo -n find "\$WWW_ROOT/web.partial" -name '._*' -delete
sudo -n find "\$WWW_ROOT/web.partial" -type d -exec chmod 755 {} +
sudo -n find "\$WWW_ROOT/web.partial" -type f -exec chmod 644 {} +
sudo -n chown -R root:root "\$WWW_ROOT/web.partial"
sudo -n mv "\$WWW_ROOT/web.partial" "\$WWW_ROOT/web"
sudo -n rm -rf "\$WWW_ROOT/web.old"

if [ '$SKIP_IMAGES' -eq 0 ]; then
  # 2C4G 高水位纪律：并行 build 会触发全局 OOM（2026-11-10 S6b 实测误杀 omni-app），串行构建。
  export COMPOSE_PARALLEL_LIMIT=1
  # 记录本次镜像 tag（手工 compose 命令/回滚按 .env 的 tag 走）
  sudo -n sed -i '/^HIVE_IMAGE_TAG=/d' "\$ROOT/.env"
  printf 'HIVE_IMAGE_TAG=%s\n' "\$REMOTE_TAG" | sudo -n tee -a "\$ROOT/.env" >/dev/null
  log "构建镜像（服务器原生 amd64，tag \$REMOTE_TAG）"
  "\${COMPOSE[@]}" build
else
  log "跳过镜像重建（--skip-images）"
fi

log "启动 PostgreSQL 并等待健康"
"\${COMPOSE[@]}" up -d pg
for i in \$(seq 1 60); do
  st=\$(sudo -n docker inspect -f '{{.State.Health.Status}}' fde2e-hive-pg 2>/dev/null || true)
  [ "\$st" = healthy ] && break
  sleep 2
done
[ "\${st:-}" = healthy ] || { sudo -n docker logs --tail 50 fde2e-hive-pg; exit 1; }

log "迁移（hive 0001-0004 + site-worker 路由表 + tunnel 通道表；幂等）"
"\${COMPOSE[@]}" run --rm -T --no-deps api node apps/api/src/cli/migrate.ts </dev/null
"\${COMPOSE[@]}" run --rm -T --no-deps site-worker node apps/site-worker/src/cli/migrate.ts </dev/null
"\${COMPOSE[@]}" run --rm -T --no-deps tunnel-worker node apps/tunnel-worker/src/cli/migrate.ts </dev/null

log "启动全栈"
"\${COMPOSE[@]}" up -d --remove-orphans

log "等待容器健康"
for svc in fde2e-hive-api fde2e-hive-site-worker fde2e-hive-webrtc-worker fde2e-hive-turn fde2e-hive-tunnel-worker fde2e-hive-frps; do
  ok=0
  for i in \$(seq 1 45); do
    st=\$(sudo -n docker inspect -f '{{.State.Health.Status}}' "\$svc" 2>/dev/null || true)
    if [ "\$st" = healthy ]; then ok=1; break; fi
    sleep 2
  done
  if [ "\$ok" -ne 1 ]; then
    echo "[-] \$svc 未健康（status=\${st:-missing}），最近日志："
    sudo -n docker logs --tail 60 "\$svc" || true
    exit 1
  fi
  echo "[+] \$svc healthy"
done

log "bootstrap admin（幂等；凭据只在 600 文件内，不在 argv）"
"\${COMPOSE[@]}" run --rm -T --no-deps \\
  -v "\$ROOT/secrets:/run/secrets:ro" \\
  --user root \\
  -e ADMIN_DISPLAY_NAME="Hive Owner" \\
  api node --env-file=/run/secrets/admin-initial apps/api/src/cli/bootstrap-admin.ts </dev/null

log "健康断言（宿主回环）"
curl -fsS --max-time 5 http://127.0.0.1:8804/healthz
printf '\n'
# auth worker 面（同 api 容器；S6d）：独立语义的依赖探活（DB）
curl -fsS --max-time 5 http://127.0.0.1:8804/v1/healthz
printf '\n'
curl -fsS --max-time 5 http://127.0.0.1:8805/healthz
printf '\n'
curl -fsS --max-time 5 http://127.0.0.1:8806/healthz
printf '\n'
curl -fsS --max-time 5 http://127.0.0.1:8807/healthz
printf '\n'
curl -fsS --max-time 5 http://127.0.0.1:17001/healthz
printf '\n'

log "部署摘要"
"\${COMPOSE[@]}" ps
sudo -n docker stats --no-stream --format 'table {{.Name}}\t{{.MemUsage}}\t{{.MemPerc}}' \\
  fde2e-hive-pg fde2e-hive-api fde2e-hive-site-worker fde2e-hive-webrtc-worker fde2e-hive-turn \\
  fde2e-hive-tunnel-worker fde2e-hive-frps
rm -f '/tmp/fde2e-hive-src-$TAG.tar.gz' '/tmp/fde2e-hive-web-$TAG.tar.gz'
REMOTE

scp -q "$REMOTE_SCRIPT" "$SERVER_ALIAS:/tmp/fde2e-hive-remote-$TAG.sh"
log "6/8 远程构建/迁移/启动（日志流式）"
ssh -o BatchMode=yes "$SERVER_ALIAS" "bash /tmp/fde2e-hive-remote-$TAG.sh; rc=\$?; rm -f /tmp/fde2e-hive-remote-$TAG.sh; exit \$rc"

if [ "$SKIP_IMAGES" -eq 0 ]; then
  log "7/8 部署完成（镜像 tag ${TAG}）"
else
  log "7/8 部署完成（--skip-images：沿用 .env 的 HIVE_IMAGE_TAG；本次构建 tag ${TAG} 仅用于源码/SPA 打包）"
fi
log "8/8 后续：OpenResty vhost/证书按 deploy/hive/README.md §4 执行；凭据文件 $REMOTE_ROOT/secrets/admin-initial（600）"
