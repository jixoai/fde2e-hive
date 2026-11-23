#!/usr/bin/env bash
# Hive 生产发布：本机构建 → docker save | ssh | docker load → 服务器只 load/up。
#
# 服务器零编译：生产机不需要 Go / node / pnpm；镜像与静态产物都在开发机构建。
#
# 用法（仓库根或任意目录均可，脚本自解析路径）：
#   bash deploy/hive/deploy.sh                    # 构建 + 发布（tag 自动 = go-<UTC 时间>）
#   bash deploy/hive/deploy.sh --tag go-20261124 # 显式 tag（HIVE_IMAGE_TAG 同义）
#   bash deploy/hive/deploy.sh --skip-web         # 复用上次 web dist（只发后端镜像）
#   bash deploy/hive/deploy.sh --dry-run          # 只打印计划，不 build/不 ssh
#   bash deploy/hive/deploy.sh --rollback         # 回到 .previous-image-tag（服务器侧镜像须仍在）
#   bash deploy/hive/deploy.sh --rollback go-20261120
#
# 显式变量（都可环境覆盖）：
#   HIVE_IMAGE_TAG      本次镜像 tag（默认 go-$(date -u +%Y%m%d%H%M%S)）
#   HIVE_ROLLBACK_TAG   回滚目标 tag（--rollback 无参数时使用；再回退到服务器 .previous-image-tag）
#   SERVER_SSH_ALIAS    ssh 别名（默认 fde2e-cloud）
#   HIVE_SKIP_DISK_CHECK=1  跳过服务器根盘余量检查
#
# 宿主锁/内存预检：脚本顶部经 deploy/scripts/host/deploy-guard.sh 包装（远程 flock +
# MemAvailable≥1.2GB 入口检查 + 部署期 5s/<300MB 中止）。宿主侧脚本未安装时拒绝部署；
# 应急可设 HIVE_ALLOW_UNGUARDED=1（不推荐，仍会打印警告）。
#
# 不触碰：数据库 schema 迁移随镜像内嵌（`hive migrate` 只在本次发布窗口执行）、其它产品容器。
# 回滚语义：只切换 HIVE_IMAGE_TAG 并 compose up -d；旧镜像必须仍在服务器（脚本不 prune）。
set -euo pipefail

SSH_ALIAS=${SERVER_SSH_ALIAS:-fde2e-cloud}
ROOT=/opt/fde2e/hive
WWW=/opt/1panel/apps/openresty/openresty/www/hive/web
ENV_FILE="$ROOT/.env"
REPO_ROOT=$(cd "$(dirname "$0")/../.." && pwd)
SELF="$(cd "$(dirname "$0")" && pwd)/$(basename "$0")"
MAIN_REPO=$(cd "$REPO_ROOT/.." && pwd)
GUARD="${FDE2E_DEPLOY_GUARD:-$MAIN_REPO/deploy/scripts/host/deploy-guard.sh}"
PLATFORM="${HIVE_IMAGE_PLATFORM:-linux/amd64}"
TAG="${HIVE_IMAGE_TAG:-}"
SKIP_WEB=0
DRY_RUN=0
ROLLBACK=0
ROLLBACK_TAG="${HIVE_ROLLBACK_TAG:-}"

usage() { sed -n '2,32p' "$0" | sed 's/^# \{0,1\}//'; exit "${1:-0}"; }
log() { echo "[hive-deploy] $*"; }
die() { echo "[hive-deploy] ✗ $*" >&2; exit 2; }
rssh() { ssh -o BatchMode=yes -o ConnectTimeout=10 -o LogLevel=ERROR "$SSH_ALIAS" "$@"; }

while [ $# -gt 0 ]; do
  case "$1" in
    --tag) [ $# -ge 2 ] || die "--tag 需要值"; TAG="$2"; shift 2 ;;
    --tag=*) TAG="${1#--tag=}"; shift ;;
    --rollback)
      ROLLBACK=1
      if [ $# -ge 2 ] && [ "${2#-}" = "$2" ]; then ROLLBACK_TAG="$2"; shift 2; else shift; fi ;;
    --rollback=*) ROLLBACK=1; ROLLBACK_TAG="${1#--rollback=}"; shift ;;
    --skip-web) SKIP_WEB=1; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h|--help) usage 0 ;;
    *) die "未知参数：$1（--help 查看用法）" ;;
  esac
done

if [ "$ROLLBACK" = 1 ]; then
  TAG="${ROLLBACK_TAG:-${HIVE_IMAGE_TAG:-}}"
else
  [ -n "$TAG" ] || TAG="go-$(date -u +%Y%m%d%H%M%S)"
fi
if [ -n "$TAG" ]; then
  [[ "$TAG" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$ ]] || die "镜像 tag 非法：$TAG"
fi

# ── 部署守卫（远程预检 + 宿主锁 + 部署期采样）─────────────────
if [ "$DRY_RUN" != 1 ] && [ -z "${FDE2E_DEPLOY_GUARDED:-}" ]; then
  if [ -x "$GUARD" ]; then
    exec "$GUARD" wrap --project hive --ssh "$SSH_ALIAS" -- "$SELF" "$@"
  elif [ "${HIVE_ALLOW_UNGUARDED:-}" = "1" ]; then
    log "⚠ 未找到部署守卫 ${GUARD}；HIVE_ALLOW_UNGUARDED=1 继续（无锁/无内存预检，风险自负）"
  else
    die "缺少部署守卫 $GUARD —— 先安装 deploy/scripts/host（README「安装」），或应急设 HIVE_ALLOW_UNGUARDED=1"
  fi
fi

if [ "$ROLLBACK" = 1 ]; then
  if [ -z "$TAG" ]; then
    log "未指定回滚 tag，读取服务器 $ROOT/.previous-image-tag"
    if [ "$DRY_RUN" = 1 ]; then
      TAG="<server .previous-image-tag>"
    else
      TAG=$(rssh "sudo -n cat $ROOT/.previous-image-tag 2>/dev/null" | tr -d '[:space:]') || true
      [ -n "$TAG" ] || die "服务器无 $ROOT/.previous-image-tag；请显式 --rollback <tag>"
    fi
  fi
  if [ "$TAG" != "<server .previous-image-tag>" ]; then
    [[ "$TAG" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$ ]] || die "回滚 tag 非法：$TAG"
  fi
fi

echo "== plan =="
log "action=$([ "$ROLLBACK" = 1 ] && echo rollback || echo deploy) tag=$TAG image=fde2e/hive:$TAG platform=$PLATFORM ssh=$SSH_ALIAS"
log "repo=$REPO_ROOT server_root=$ROOT env=$ENV_FILE"

if [ "$DRY_RUN" = 1 ]; then
  if [ "$ROLLBACK" = 1 ]; then
    log "[dry-run] ssh $SSH_ALIAS 'sudo -n docker image inspect fde2e/hive:$TAG'"
    log "[dry-run] ssh $SSH_ALIAS 'cd $ROOT/src/deploy/hive && sudo -n env HIVE_IMAGE_TAG=$TAG docker compose --env-file $ENV_FILE -f docker-compose.go.yml up -d'"
    log "[dry-run] 健康断言 http://127.0.0.1:8804/healthz + 8805/healthz"
  else
    log "[dry-run] (cd $REPO_ROOT/server && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w -X main.version=$TAG' -o /tmp/hive-linux ./cmd/hive)"
    log "[dry-run] (cd $REPO_ROOT/server && go build ... -o /tmp/hive-worker-linux ./cmd/hive-worker)"
    log "[dry-run] docker buildx build --platform $PLATFORM --load -t fde2e/hive:$TAG /tmp/hive-image-ctx"
    [ "$SKIP_WEB" = 1 ] || log "[dry-run] pnpm --filter @fde2e-hive/web build && tar -czf /tmp/hive-web-$TAG.tgz -C apps/web/dist ."
    log "[dry-run] docker save fde2e/hive:$TAG | gzip -1 | ssh $SSH_ALIAS 'echo 500 >/proc/self/oom_score_adj; gunzip | docker load'"
    log "[dry-run] scp compose/frps/tcp-dnat 到服务器；compose up -d pg → migrate → up -d"
    log "[dry-run] 回滚命令：bash deploy/hive/deploy.sh --rollback <上一个 tag>"
  fi
  log "[dry-run] 未执行任何构建/ssh/写服务器动作"
  exit 0
fi

# ── 回滚：只切 tag，不构建/不传镜像 ──────────────────────────
if [ "$ROLLBACK" = 1 ]; then
  log "== rollback =="
  rssh "sudo -n docker image inspect fde2e/hive:$TAG >/dev/null 2>&1" \
    || die "服务器没有 fde2e/hive:$TAG 镜像（已 prune？）——只能走完整部署重发旧源码"
  rssh "sudo -n bash -s" <<REMOTE
set -euo pipefail
cd $ROOT/src/deploy/hive
CURRENT=\$(grep '^HIVE_IMAGE_TAG=' $ENV_FILE 2>/dev/null | tail -1 | cut -d= -f2- || true)
sudo -n env HIVE_IMAGE_TAG=$TAG docker compose --env-file $ENV_FILE -f docker-compose.go.yml up -d --no-build api dataplane
if grep -q '^HIVE_IMAGE_TAG=' $ENV_FILE 2>/dev/null; then
  sudo -n sed -i 's|^HIVE_IMAGE_TAG=.*|HIVE_IMAGE_TAG=$TAG|' $ENV_FILE
else
  printf 'HIVE_IMAGE_TAG=%s\n' '$TAG' | sudo -n tee -a $ENV_FILE >/dev/null
fi
printf '%s\n' "\${CURRENT:-unknown}" | sudo -n tee $ROOT/.previous-image-tag >/dev/null
sudo -n chmod 600 $ROOT/.previous-image-tag
REMOTE
  ROLLED_FROM=$(rssh "sudo -n cat $ROOT/.previous-image-tag 2>/dev/null" | tr -d '[:space:]') || true
  log "已回滚到 ${TAG}（回滚前 tag：${ROLLED_FROM:-unknown}）"
  # 健康断言与完整部署共用下方检查
  ACTION="rollback"
else
  ACTION="deploy"
fi

if [ "$ACTION" = "deploy" ]; then
  echo "== preflight =="
  rssh 'sudo -n docker ps --format "{{.Names}}" | grep -q fde2e-hive-pg' || die "production pg not running"
  if [ "${HIVE_SKIP_DISK_CHECK:-0}" != "1" ]; then
    AVAIL_KB=$(rssh "df -k / | awk 'NR==2{print \$4}'" 2>/dev/null | tr -d '[:space:]' || true)
    case "${AVAIL_KB:-}" in
      ''|*[!0-9]*) log "⚠ 服务器磁盘余量读取失败——继续" ;;
      *) [ "$AVAIL_KB" -ge 2097152 ] || die "服务器根盘余量 $((AVAIL_KB/1024))MB < 2G——先清理再部署"
         log "磁盘余量：$((AVAIL_KB/1024))MB" ;;
    esac
  fi

  echo "== build image (linux/amd64) =="
  cd "$REPO_ROOT/server"
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
    -ldflags="-s -w -X main.version=$TAG" -o /tmp/hive-linux ./cmd/hive
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
    -ldflags="-s -w" -o /tmp/hive-worker-linux ./cmd/hive-worker
  rm -rf /tmp/hive-image-ctx
  mkdir -p /tmp/hive-image-ctx
  cp /tmp/hive-linux /tmp/hive-image-ctx/hive
  cp /tmp/hive-worker-linux /tmp/hive-image-ctx/hive-worker
  cat > /tmp/hive-image-ctx/Dockerfile <<'EOF'
FROM gcr.io/distroless/static-debian12:nonroot
COPY hive /usr/local/bin/hive
COPY hive-worker /usr/local/bin/hive-worker
USER nonroot:nonroot
EXPOSE 8804 8805 8807 3479/tcp 3479/udp
ENTRYPOINT ["/usr/local/bin/hive"]
CMD ["serve"]
EOF
  docker buildx build --platform "$PLATFORM" --load -t "fde2e/hive:$TAG" /tmp/hive-image-ctx \
    || die "镜像构建失败（buildx --load）"
  docker image inspect "fde2e/hive:$TAG" --format '{{.Os}}/{{.Architecture}}' | grep -qx "$PLATFORM" \
    || die "镜像平台不符：期望 $PLATFORM"

  if [ "$SKIP_WEB" = 0 ]; then
    echo "== build web =="
    cd "$REPO_ROOT"
    pnpm --filter @fde2e-hive/web build
    tar -czf "/tmp/hive-web-$TAG.tgz" -C apps/web/dist .
  fi

  echo "== ship =="
  # C1.2：镜像 load 是宿主侧临时重进程，+500 让 OOM killer 优先选它而不是业务容器。
  docker save "fde2e/hive:$TAG" | gzip -1 \
    | rssh "sudo -n sh -c 'echo 500 > /proc/self/oom_score_adj 2>/dev/null || true; gunzip | docker load'" \
    || die "镜像传输/加载失败"
  scp -q "$REPO_ROOT/deploy/hive/docker-compose.go.yml" "$SSH_ALIAS:/tmp/hive-compose-go.yml"
  scp -q "$REPO_ROOT/deploy/tunnel/frps.toml" "$SSH_ALIAS:/tmp/hive-frps.toml"
  scp -q "$REPO_ROOT/deploy/hive/tcp-dnat.sh" "$SSH_ALIAS:/tmp/hive-tcp-dnat.sh"
  scp -q "$REPO_ROOT/deploy/hive/fde2e-hive-tcp-dnat.service" "$SSH_ALIAS:/tmp/hive-tcp-dnat.service"
  [ "$SKIP_WEB" = 1 ] || scp -q "/tmp/hive-web-$TAG.tgz" "$SSH_ALIAS:/tmp/hive-web-$TAG.tgz"

  echo "== switch =="
  rssh "sudo -n bash -s" <<REMOTE
set -euo pipefail
ROOT=$ROOT
WWW=$WWW
TAG=$TAG
SKIP_WEB=$SKIP_WEB
cd \$ROOT/src/deploy/hive
CURRENT=\$(grep '^HIVE_IMAGE_TAG=' \$ROOT/.env 2>/dev/null | tail -1 | cut -d= -f2- || true)
sudo -n install -m 644 /tmp/hive-compose-go.yml docker-compose.go.yml
FRPS_CHANGED=0
if ! sudo -n cmp -s /tmp/hive-frps.toml ../tunnel/frps.toml; then
  sudo -n cp ../tunnel/frps.toml ../tunnel/frps.toml.pre-deploy
  sudo -n install -m 644 /tmp/hive-frps.toml ../tunnel/frps.toml
  FRPS_CHANGED=1
fi
# 迁移内嵌在镜像里，必须先于新 api 启动；goose 幂等。
# 必须 </dev/null：compose run 会接管 stdin，否则吞掉本 heredoc 的后续行。
sudo -n env HIVE_IMAGE_TAG=\$TAG docker compose --env-file \$ROOT/.env -f docker-compose.go.yml up -d pg
sudo -n env HIVE_IMAGE_TAG=\$TAG docker compose --env-file \$ROOT/.env -f docker-compose.go.yml run -T --rm api migrate </dev/null
sudo -n env HIVE_IMAGE_TAG=\$TAG docker compose --env-file \$ROOT/.env -f docker-compose.go.yml up -d --no-build
if [ "\$FRPS_CHANGED" = 1 ]; then
  sudo -n env HIVE_IMAGE_TAG=\$TAG docker compose --env-file \$ROOT/.env -f docker-compose.go.yml restart frps
fi
# TCP 隧道宿主入口：千级端口不逐端口 publish（userland-proxy 会打满内存），
# 用 iptables DNAT 直转 frps 容器 IP + oneshot systemd 自愈。
sudo -n mkdir -p \$ROOT/bin
sudo -n install -m 755 /tmp/hive-tcp-dnat.sh \$ROOT/bin/tcp-dnat.sh
sudo -n install -m 644 /tmp/hive-tcp-dnat.service /etc/systemd/system/fde2e-hive-tcp-dnat.service
sudo -n systemctl daemon-reload
sudo -n systemctl enable fde2e-hive-tcp-dnat.service >/dev/null 2>&1 || true
sudo -n systemctl restart fde2e-hive-tcp-dnat.service
if [ "\$SKIP_WEB" = 0 ]; then
  TGZ=\$(ls -t /tmp/hive-web-\$TAG.tgz | head -1)
  sudo -n rm -rf "\${WWW}.pre-deploy"
  [ -d "\$WWW" ] && sudo -n mv "\$WWW" "\${WWW}.pre-deploy"
  sudo -n mkdir -p "\$WWW"
  sudo -n tar -xzf "\$TGZ" -C "\$WWW" 2>/dev/null
  sudo -n chmod -R a+rX "\$WWW"
fi
# 记录本次 tag 与上一个 tag（回滚路径显式化）
if grep -q '^HIVE_IMAGE_TAG=' \$ROOT/.env 2>/dev/null; then
  sudo -n sed -i 's|^HIVE_IMAGE_TAG=.*|HIVE_IMAGE_TAG=\$TAG|' \$ROOT/.env
else
  printf 'HIVE_IMAGE_TAG=%s\n' "\$TAG" | sudo -n tee -a \$ROOT/.env >/dev/null
fi
if [ -n "\${CURRENT:-}" ]; then
  printf '%s\n' "\$CURRENT" | sudo -n tee \$ROOT/.previous-image-tag >/dev/null
  sudo -n chmod 600 \$ROOT/.previous-image-tag
fi
REMOTE
  PREV_TAG=$(rssh "sudo -n cat $ROOT/.previous-image-tag 2>/dev/null" | tr -d '[:space:]') || true
  log "上一个 tag：${PREV_TAG:-unknown}（回滚：bash deploy/hive/deploy.sh --rollback ${PREV_TAG:-<tag>}）"
fi

echo "== health =="
a=""; s=""
for i in $(seq 1 60); do
  a=$(rssh "curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8804/healthz" 2>/dev/null || true)
  s=$(rssh "curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8805/healthz" 2>/dev/null || true)
  [ "$a" = 200 ] && [ "$s" = 200 ] && break
  sleep 1
done
echo "api=$a site=$s"
if [ "$a" != 200 ] || [ "$s" != 200 ]; then
  log "✗ 健康断言失败（api=$a site=${s}）"
  if [ "$ACTION" = "deploy" ]; then
    log "回滚：bash deploy/hive/deploy.sh --rollback ${PREV_TAG:-<上一个 tag>}"
  fi
  exit 1
fi

echo "== public smoke =="
code() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
echo "home=$(code https://hive.fde2e.com/) login=$(code https://hive.fde2e.com/login) healthz=$(code https://hive.fde2e.com/healthz)"
if [ "$ACTION" = "deploy" ]; then
  log "DONE tag=${TAG}（回滚：bash deploy/hive/deploy.sh --rollback）"
else
  log "DONE rollback tag=$TAG"
fi
