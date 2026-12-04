#!/usr/bin/env bash
# Hive Go 生产发布：本机构建 → 投递镜像/前端/env → 服务器只 load/up。
#
# 用法（仓库根）：
#   bash deploy/hive/deploy-go.sh [--skip-web] [--env-file PATH]
#
# env 解析（显式覆盖 → 工作区 ../../fde2e-hive-v0/.env → 子仓 .env）：
#   HIVE_ENV_FILE=/path/to/.env  或  --env-file /path/to/.env
# 部署前用 scripts/hive-env-check 校验必需键/字段格式（只输出脱敏摘要）；服务器旧
# env 备份为 /opt/fde2e/hive/.env.pre-deploy.<stamp>（0600），新 env 以 0600 投递；
# 启动/健康检查失败自动恢复旧 env 并重启。日志/命令/输出均不回显 env 内容。
#
# 前置：ssh 别名可达（默认 fde2e-cloud，可用 SERVER_SSH_ALIAS 覆盖）、本机 docker/Go/pnpm。
# 不触碰：数据库 schema（迁移随镜像内嵌）、其它产品容器。
set -euo pipefail
umask 077

SSH_ALIAS=${SERVER_SSH_ALIAS:-fde2e-cloud}
ROOT=/opt/fde2e/hive
WWW=/opt/1panel/apps/openresty/openresty/www/hive/web
TAG=${HIVE_TAG:-go-$(date +%Y%m%d%H%M)}
REPO_ROOT=$(cd "$(dirname "$0")/../.." && pwd)
SKIP_WEB=0
SKIP_BUILD=0
ENV_FILE_OVERRIDE=""

while [ $# -gt 0 ]; do
  case "$1" in
    --skip-web)
      SKIP_WEB=1
      shift
      ;;
    --skip-build)
      SKIP_BUILD=1
      shift
      ;;
    --env-file)
      [ $# -ge 2 ] || { echo "deploy-go: --env-file needs a path" >&2; exit 2; }
      ENV_FILE_OVERRIDE=$2
      shift 2
      ;;
    --env-file=*)
      ENV_FILE_OVERRIDE=${1#--env-file=}
      shift
      ;;
    -h|--help)
      sed -n '2,16p' "$0" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      echo "deploy-go: unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

resolve_env_file() {
  if [ -n "$ENV_FILE_OVERRIDE" ]; then
    printf '%s\n' "$ENV_FILE_OVERRIDE"
    return 0
  fi
  if [ -n "${HIVE_ENV_FILE:-}" ]; then
    printf '%s\n' "$HIVE_ENV_FILE"
    return 0
  fi
  local candidate="${REPO_ROOT}/../../fde2e-hive-v0/.env"
  if [ -f "$candidate" ]; then
    printf '%s\n' "$candidate"
    return 0
  fi
  printf '%s\n' "${REPO_ROOT}/.env"
}

ENV_FILE=$(resolve_env_file)
if [ ! -f "$ENV_FILE" ]; then
  echo "deploy-go: env file not found: $ENV_FILE" >&2
  echo "deploy-go: set HIVE_ENV_FILE / --env-file, or create ../../fde2e-hive-v0/.env" >&2
  exit 1
fi
if ! chmod 600 "$ENV_FILE" 2>/dev/null; then
  echo "deploy-go: cannot set 0600 on $ENV_FILE (check ownership)" >&2
  exit 1
fi
ENV_MODE=$(stat -f %Lp "$ENV_FILE" 2>/dev/null || stat -c %a "$ENV_FILE")
if [ "$ENV_MODE" != "600" ]; then
  echo "deploy-go: local env mode=$ENV_MODE, want 600" >&2
  exit 1
fi

rssh() { ssh -o BatchMode=yes "$SSH_ALIAS" "$@"; }

echo "== preflight =="
echo "env file: $ENV_FILE (600)"
bash "$REPO_ROOT/scripts/hive-env-check" --env-file "$ENV_FILE" --quiet
rssh 'sudo -n docker ps --format "{{.Names}}" | grep -q fde2e-hive-pg' || { echo "production pg not running"; exit 1; }

echo "== build (linux/amd64) =="
if [ "$SKIP_BUILD" = 0 ]; then
  cd "$REPO_ROOT/server"
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.version=$TAG" -o /tmp/hive-linux ./cmd/hive
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /tmp/hive-worker-linux ./cmd/hive-worker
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
  (cd /tmp/hive-image-ctx && docker build --platform linux/amd64 -t "fde2e/hive:$TAG" .)
else
  echo "skip docker build (--skip-build); expecting fde2e/hive:$TAG to exist locally"
  docker image inspect "fde2e/hive:$TAG" >/dev/null
fi

if [ "$SKIP_WEB" = 0 ]; then
  echo "== build web =="
  cd "$REPO_ROOT"
  pnpm --filter @fde2e-hive/web build
  tar -czf "/tmp/hive-web-$TAG.tgz" -C apps/web/dist .
fi

echo "== ship =="
docker save "fde2e/hive:$TAG" | gzip -1 | rssh "sudo -n sh -c 'gunzip | docker load'"
scp -q "$REPO_ROOT/deploy/hive/docker-compose.go.yml" "$SSH_ALIAS:/tmp/hive-compose-go.yml"
scp -q "$REPO_ROOT/deploy/tunnel/frps.toml" "$SSH_ALIAS:/tmp/hive-frps.toml"
scp -q "$REPO_ROOT/deploy/hive/tcp-dnat.sh" "$SSH_ALIAS:/tmp/hive-tcp-dnat.sh"
scp -q "$REPO_ROOT/deploy/hive/fde2e-hive-tcp-dnat.service" "$SSH_ALIAS:/tmp/hive-tcp-dnat.service"
tar -czf "/tmp/hive-mail-src.tgz" -C "$REPO_ROOT/deploy/hive" mail nginx/mail.fde2e.com.conf nginx/hive.fde2e.com.conf
scp -q "/tmp/hive-mail-src.tgz" "$SSH_ALIAS:/tmp/hive-mail-src.tgz"
KEY_FILE="${ENV_FILE%/*}/oidc-signing-key.pem"
[[ -f "$KEY_FILE" ]] && scp -q "$KEY_FILE" "$SSH_ALIAS:/tmp/hive-oidc-key-$TAG"
[[ "$SKIP_WEB" = 0 ]] && scp -q "/tmp/hive-web-$TAG.tgz" "$SSH_ALIAS:/tmp/hive-web-$TAG.tgz"
# env 经 ssh stdin 投递（不落 argv、不回显）；远端 umask 077 保证临时文件 600。
rssh "umask 077; cat > /tmp/hive-env-$TAG" < "$ENV_FILE"

echo "== switch =="
rssh "sudo -n bash -s" <<REMOTE
set -euo pipefail
umask 077
ROOT=$ROOT
WWW=$WWW
TAG=$TAG
SKIP_WEB=$SKIP_WEB
ENV_SRC=/tmp/hive-env-$TAG
BACKUP_ENV=""
DEPLOY_OK=0

on_exit() {
  rc=\$?
  trap - EXIT
  if [ "\$DEPLOY_OK" -ne 1 ]; then
    echo "== deploy failed (rc=\$rc); env rollback =="
    if [ -n "\$BACKUP_ENV" ] && sudo -n test -f "\$BACKUP_ENV"; then
      sudo -n install -m 600 -o root -g root "\$BACKUP_ENV" "\$ROOT/.env"
      echo "restored previous env: \$BACKUP_ENV"
      if [ -d "\$ROOT/src/deploy/hive" ]; then
        ( cd "\$ROOT/src/deploy/hive" && \
          sudo -n env HIVE_IMAGE_TAG=\$TAG docker compose --env-file "\$ROOT/.env" -f docker-compose.go.yml up -d ) || true
      fi
    else
      echo "no previous env backup (first deploy); server .env left as delivered"
    fi
  fi
  sudo -n rm -f "\$ENV_SRC" || true
  exit "\$rc"
}
trap on_exit EXIT

cd \$ROOT/src/deploy/hive
sudo -n install -m 644 /tmp/hive-compose-go.yml docker-compose.go.yml

# env 单一来源：服务器旧文件先备份（600 root），新文件 600 投递；失败由 on_exit 回滚。
STAMP=\$(date +%Y%m%d%H%M%S)
if sudo -n test -f "\$ROOT/.env"; then
  BACKUP_ENV="\$ROOT/.env.pre-deploy.\$STAMP"
  sudo -n install -m 600 -o root -g root "\$ROOT/.env" "\$BACKUP_ENV"
  echo "env backup: \$BACKUP_ENV"
fi
sudo -n install -m 600 -o root -g root "\$ENV_SRC" "\$ROOT/.env"
sudo -n rm -f "\$ENV_SRC"
ENV_MODE=\$(sudo -n stat -c '%a' "\$ROOT/.env")
[ "\$ENV_MODE" = "600" ] || { echo "server env mode=\$ENV_MODE, want 600"; exit 1; }
echo "server env installed (600)"

# OIDC signing key: 0600, owned by the distroless nonroot uid/gid (65532), mounted
# read-only into the API. The key never enters the env file or docker inspect.
if sudo -n test -f "/tmp/hive-oidc-key-$TAG"; then
  sudo -n install -d -m 700 -o 65532 -g 65532 "\$ROOT/oidc"
  sudo -n install -m 600 -o 65532 -g 65532 "/tmp/hive-oidc-key-$TAG" "\$ROOT/oidc/signing-key.pem"
  sudo -n rm -f "/tmp/hive-oidc-key-$TAG"
  echo "oidc signing key installed (600)"
fi

FRPS_CHANGED=0
if ! sudo -n cmp -s /tmp/hive-frps.toml ../tunnel/frps.toml; then
  sudo -n cp ../tunnel/frps.toml ../tunnel/frps.toml.pre-deploy
  sudo -n install -m 644 /tmp/hive-frps.toml ../tunnel/frps.toml
  FRPS_CHANGED=1
fi
# 迁移内嵌在镜像里，必须先于新 api 启动；goose 幂等，生产窗口外也可安全重跑。
# 必须 </dev/null：compose run 会接管 stdin，否则吞掉本 heredoc 的后续行（含 up/web swap）。
sudo -n env HIVE_IMAGE_TAG=\$TAG docker compose --env-file \$ROOT/.env -f docker-compose.go.yml up -d pg
sudo -n env HIVE_IMAGE_TAG=\$TAG docker compose --env-file \$ROOT/.env -f docker-compose.go.yml run -T --rm api migrate </dev/null
sudo -n env HIVE_IMAGE_TAG=\$TAG docker compose --env-file \$ROOT/.env -f docker-compose.go.yml up -d
if [ "\$FRPS_CHANGED" = 1 ]; then
  sudo -n env HIVE_IMAGE_TAG=\$TAG docker compose --env-file \$ROOT/.env -f docker-compose.go.yml restart frps
fi
# TCP 隧道宿主入口：千级端口**不**逐端口 docker publish——userland-proxy 会每端口起一个
# 进程（2026-11-14 实证：1201 端口把小内存 SWAS 打到 0 内存 / load 29），改用 iptables
# DNAT 直转到 frps 容器 IP。规则不随重启保留，且 frps recreate 后 IP 会变：
# 装一个 oneshot systemd unit，在开机/部署时幂等重装；脚本单一来源 tcp-dnat.sh。
sudo -n mkdir -p \$ROOT/bin
sudo -n install -m 755 /tmp/hive-tcp-dnat.sh \$ROOT/bin/tcp-dnat.sh
sudo -n install -m 644 /tmp/hive-tcp-dnat.service /etc/systemd/system/fde2e-hive-tcp-dnat.service
# 邮件资产：运行脚本、备份/TLS cron、webmail vhost；容器内 nginx 测试后 reload。
sudo -n tar -xzf /tmp/hive-mail-src.tgz -C \$ROOT/src/deploy/hive
sudo -n install -m 755 \$ROOT/src/deploy/hive/mail/backup.sh \$ROOT/bin/mail-backup.sh
sudo -n install -m 755 \$ROOT/src/deploy/hive/mail/tls-sync.sh \$ROOT/bin/mail-tls-sync.sh
sudo -n install -m 644 \$ROOT/src/deploy/hive/mail/cron /etc/cron.d/fde2e-hive-mail
sudo -n install -m 644 \$ROOT/src/deploy/hive/nginx/mail.fde2e.com.conf \
  /opt/1panel/apps/openresty/openresty/conf/conf.d/mail.fde2e.com.conf
# OIDC discovery/JWKS/oauth 需要直达 API；先备份再替换 vhost。
HIVE_VHOST=/opt/1panel/apps/openresty/openresty/conf/conf.d/hive.fde2e.com.conf
if ! sudo -n cmp -s \$ROOT/src/deploy/hive/nginx/hive.fde2e.com.conf "\$HIVE_VHOST"; then
  sudo -n test -f "\$HIVE_VHOST" && sudo -n cp "\$HIVE_VHOST" "\$HIVE_VHOST.pre-deploy"
  sudo -n install -m 644 \$ROOT/src/deploy/hive/nginx/hive.fde2e.com.conf "\$HIVE_VHOST"
fi
NGINX_CONTAINER=\$(sudo -n docker ps --format '{{.Names}}' | grep '^1Panel-openresty-' | head -1 || true)
if [ -n "\$NGINX_CONTAINER" ]; then
  sudo -n docker exec "\$NGINX_CONTAINER" nginx -t
  sudo -n docker exec "\$NGINX_CONTAINER" nginx -s reload
fi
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
for i in \$(seq 1 60); do
  a=\$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8804/healthz || true)
  s=\$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8805/healthz || true)
  [ "\$a" = 200 ] && [ "\$s" = 200 ] && break
  sleep 1
done
echo "api=\$a site=\$s"
[ "\$a" = 200 ] && [ "\$s" = 200 ]

# Stalwart 管理面就绪后再跑 admin-sync：重建/首次部署时 8809 可能尚未监听，
# 直接 run 会因连接失败让整个部署回滚。最多等 180s；超时（例如首次部署还没
# bootstrap）跳过并打印重跑命令，避免邮件侧问题回滚 Hive 主体。
echo "== wait stalwart admin =="
STALWART_CODE=""
for i in \$(seq 1 90); do
  STALWART_CODE=\$(curl -s --max-time 3 -o /dev/null -w '%{http_code}' http://127.0.0.1:8809/healthz/live || true)
  [ "\$STALWART_CODE" = 200 ] && break
  if [ \$((i % 10)) -eq 0 ]; then
    echo "waiting for stalwart admin healthz (\$i/90, last=\$STALWART_CODE)"
  fi
  sleep 2
done
echo "stalwart admin healthz=\$STALWART_CODE"
if [ "\$STALWART_CODE" = 200 ]; then
  # 管理员凭据幂等同步（独立 ops profile；不进入常驻 api 容器环境）。
  echo "== admin sync =="
  sudo -n env HIVE_IMAGE_TAG=\$TAG docker compose --env-file \$ROOT/.env -f docker-compose.go.yml --profile ops run -T --rm --no-deps admin-sync </dev/null
else
  echo "WARN: Stalwart admin not ready after 180s; admin-sync skipped" >&2
  echo "WARN: once mail is ready, re-run from \$ROOT/src/deploy/hive:" >&2
  echo "WARN:   sudo -n env HIVE_IMAGE_TAG=\$TAG docker compose --env-file \$ROOT/.env -f docker-compose.go.yml --profile ops run -T --rm --no-deps admin-sync" >&2
fi
DEPLOY_OK=1
REMOTE

echo "== public smoke =="
# 本机 curl 在部分代理/TLS 栈下会对 hive.fde2e.com 返回 000；用 Python 的
# OpenSSL 栈做公网探测，避免把本地 curl 假阴性当成部署失败。
code() {
  python3 - "$1" <<'PY'
import sys, urllib.request
try:
    with urllib.request.urlopen(sys.argv[1], timeout=10) as response:
        print(response.status)
except Exception:
    print("000")
PY
}
home=$(code https://hive.fde2e.com/)
login=$(code https://hive.fde2e.com/login)
healthz=$(code https://hive.fde2e.com/healthz)
echo "home=$home login=$login healthz=$healthz"
[ "$home" = 200 ] && [ "$login" = 200 ] && [ "$healthz" = 200 ] || {
  echo "public smoke failed" >&2
  exit 1
}
echo "DONE tag=$TAG"
