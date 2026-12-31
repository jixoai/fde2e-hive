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
  # -tags nodynamic is mandatory for the distroless (no libc) image: gen2brain/webp
  # otherwise links the dynamic libwebp (purego) build, producing a glibc-needing
  # binary that fails to exec ("no such file or directory") inside distroless/static.
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -tags nodynamic -ldflags="-s -w -X main.version=$TAG" -o /tmp/hive-linux ./cmd/hive
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -tags nodynamic -ldflags="-s -w" -o /tmp/hive-worker-linux ./cmd/hive-worker
  # Fail the build early unless both binaries are explicitly static (fail-closed:
  # a missing binary or missing `file` must not pass). A dynamically linked
  # binary cannot exec inside distroless/static ("no such file or directory").
  for bin in /tmp/hive-linux /tmp/hive-worker-linux; do
    if ! file "$bin" | grep -q 'statically linked'; then
      echo "deploy-go: $bin is not statically linked (missing -tags nodynamic?): $(file -b "$bin" 2>&1)" >&2
      exit 1
    fi
  done
  mkdir -p /tmp/hive-image-ctx
  cp /tmp/hive-linux /tmp/hive-image-ctx/hive
  cp /tmp/hive-worker-linux /tmp/hive-image-ctx/hive-worker
  cat > /tmp/hive-image-ctx/Dockerfile <<'EOF'
# syntax=docker/dockerfile:1
FROM gcr.io/distroless/static-debian12:nonroot
COPY --chmod=0755 hive /usr/local/bin/hive
COPY --chmod=0755 hive-worker /usr/local/bin/hive-worker
USER nonroot:nonroot
EXPOSE 8804 8805 8807 8810 3479/tcp 3479/udp
ENTRYPOINT ["/usr/local/bin/hive"]
CMD ["serve"]
EOF
  # docker-container buildx drivers (Kiri/Docker Desktop) keep the result in the
  # builder cache; --load also writes it to the local image store for docker save.
  (cd /tmp/hive-image-ctx && docker buildx build --load --platform linux/amd64 -t "fde2e/hive:$TAG" .)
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
tar -czf "/tmp/hive-mail-src.tgz" -C "$REPO_ROOT/deploy/hive" mail nginx/mail.fde2e.com.conf nginx/hive.fde2e.com.conf nginx/account.fde2e.com.conf nginx/accounts.fde2e.com.conf nginx/pay.fde2e.com.conf nginx/api.chat.fde2e.com.conf nginx/user.chat.fde2e.com.conf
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
sudo -n install -m 755 \$ROOT/src/deploy/hive/mail/restore-drill.sh \$ROOT/bin/mail-restore-drill.sh
sudo -n install -m 755 \$ROOT/src/deploy/hive/mail/tls-sync.sh \$ROOT/bin/mail-tls-sync.sh
sudo -n install -m 755 \$ROOT/src/deploy/hive/mail/issue-cert.sh \$ROOT/bin/mail-issue-cert.sh
sudo -n install -m 755 \$ROOT/src/deploy/hive/mail/cert-reload.sh \$ROOT/bin/mail-cert-reload.sh
sudo -n install -m 644 \$ROOT/src/deploy/hive/mail/cron /etc/cron.d/fde2e-hive-mail
# 专用证书签发前，443 仍用泛域名，但保留 80 的 ACME location 供 issue-cert.sh
# bootstrap；证书就绪后自动切到 mail.fde2e.com 专用证书。
MAIL_VHOST=/opt/1panel/apps/openresty/openresty/conf/conf.d/mail.fde2e.com.conf
MAIL_CERT=/opt/1panel/apps/openresty/openresty/www/alpha/_ssl/mail.fde2e.com.fullchain.pem
MAIL_KEY=/opt/1panel/apps/openresty/openresty/www/alpha/_ssl/mail.fde2e.com.key
if sudo -n test -f "\$MAIL_CERT" && sudo -n test -f "\$MAIL_KEY"; then
  sudo -n install -m 644 \$ROOT/src/deploy/hive/nginx/mail.fde2e.com.conf "\$MAIL_VHOST"
else
  sudo -n sed -e 's#/www/alpha/_ssl/[^; ]*fullchain\.pem#/www/alpha/_ssl/fullchain.pem#' \
    -e 's#/www/alpha/_ssl/[^; ]*\.key#/www/alpha/_ssl/privkey.pem#' \
    \$ROOT/src/deploy/hive/nginx/mail.fde2e.com.conf > /tmp/hive-mail-vhost-bootstrap.conf
  sudo -n install -m 644 /tmp/hive-mail-vhost-bootstrap.conf "\$MAIL_VHOST"
  sudo -n rm -f /tmp/hive-mail-vhost-bootstrap.conf
  echo "mail vhost: dedicated cert missing, installed wildcard bootstrap"
fi
# hive / account 主入口 vhost（同一 API 进程；account 承载统一登录/OIDC issuer/CLI 授权）+
# 旧域 accounts.fde2e.com 纯 302 重定向 vhost（change rename-accounts-host：不代理 API、不写
# cookie；若服务器上仍有旧主 vhost，会先备份为 .pre-deploy 再覆盖为重定向）。
# 先备份再替换；证书沿用 *.fde2e.com 泛证书（/www/alpha/_ssl/），无新增 cert 文件需求。
CONF_DIR=/opt/1panel/apps/openresty/openresty/conf/conf.d
HIVE_VHOST=\$CONF_DIR/hive.fde2e.com.conf
ACCOUNT_VHOST=\$CONF_DIR/account.fde2e.com.conf
ACCOUNTS_LEGACY_VHOST=\$CONF_DIR/accounts.fde2e.com.conf
VHOST_CHANGED=0
# 本轮真正改动的 vhost 列表（空格分隔）。回滚只触碰这些目标：未改动的 vhost
# 不备份、不记录，避免 nginx -t 失败回滚时删掉 live 文件或装回旧的 .pre-deploy。
CHANGED_VHOSTS=""
install_vhost() {
  src=\$1; dst=\$2
  if ! sudo -n cmp -s "\$src" "\$dst"; then
    if sudo -n test -f "\$dst"; then
      sudo -n cp "\$dst" "\$dst.pre-deploy"
    else
      # 目标原本不存在：清掉可能残留的旧 .pre-deploy，回滚时据此删除新装文件
      sudo -n rm -f "\$dst.pre-deploy"
    fi
    sudo -n install -m 644 "\$src" "\$dst"
    VHOST_CHANGED=1
    CHANGED_VHOSTS="\$CHANGED_VHOSTS \$dst"
  fi
}
rollback_vhost() {
  dst=\$1
  if sudo -n test -f "\$dst.pre-deploy"; then
    sudo -n install -m 644 "\$dst.pre-deploy" "\$dst"
  else
    sudo -n rm -f "\$dst"
  fi
}
install_vhost \$ROOT/src/deploy/hive/nginx/hive.fde2e.com.conf "\$HIVE_VHOST"
install_vhost \$ROOT/src/deploy/hive/nginx/account.fde2e.com.conf "\$ACCOUNT_VHOST"
install_vhost \$ROOT/src/deploy/hive/nginx/accounts.fde2e.com.conf "\$ACCOUNTS_LEGACY_VHOST"
# 零存储通讯面（Owner 2026-12-31）：api.chat.fde2e.com（/api/chat/ 与 /channel/ 反代 8804）
# 与 *.user.chat.fde2e.com 用户子域泛 vhost（Host 后缀网关；专用 DNS-01 证书
# /www/user-chat/_ssl 由 acme.sh 安装，续期钩子已注册）。证书缺失时跳过 user.chat vhost
# 并在部署输出告警（避免 nginx -t 因证书文件不存在失败）。
API_CHAT_VHOST=\$CONF_DIR/api.chat.fde2e.com.conf
USER_CHAT_VHOST=\$CONF_DIR/user.chat.fde2e.com.conf
install_vhost \$ROOT/src/deploy/hive/nginx/api.chat.fde2e.com.conf "\$API_CHAT_VHOST"
if sudo -n test -f /opt/1panel/apps/openresty/openresty/www/user-chat/_ssl/fullchain.pem && sudo -n test -f /opt/1panel/apps/openresty/openresty/www/user-chat/_ssl/privkey.pem; then
  install_vhost \$ROOT/src/deploy/hive/nginx/user.chat.fde2e.com.conf "\$USER_CHAT_VHOST"
else
  echo "WARN: user.chat wildcard cert missing (/www/user-chat/_ssl); skipping user.chat vhost install"
fi
# 交易网关 vhost（feat-hive-pay P7）：pay.fde2e.com 只在服务器已存在时更新
# （首次创建是人工动作，避免脚本提前把未验收的网关挂到正式域）；alpha-pay 预交付
# vhost 已在正式切换后清理，不再随部署安装。备份与回滚沿用 install_vhost/CHANGED_VHOSTS。
PAY_SRC=\$ROOT/src/deploy/hive/nginx/pay.fde2e.com.conf
PAY_VHOST=\$CONF_DIR/pay.fde2e.com.conf
if sudo -n test -f "\$PAY_VHOST" && sudo -n test -f "\$PAY_SRC"; then
  install_vhost "\$PAY_SRC" "\$PAY_VHOST"
fi
NGINX_CONTAINER=\$(sudo -n docker ps --format '{{.Names}}' | grep '^1Panel-openresty-' | head -1 || true)
if [ -n "\$NGINX_CONTAINER" ] && [ "\$VHOST_CHANGED" = 1 ]; then
  # 先 nginx -t：配置语法不通过时只回滚本轮实际改动的
  # vhost（未改动的 live 文件保持原样），再失败。
  if ! sudo -n docker exec "\$NGINX_CONTAINER" nginx -t; then
    for v in \$CHANGED_VHOSTS; do
      rollback_vhost "\$v"
    done
    exit 1
  fi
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
  p=\$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8810/healthz || true)
  [ "\$a" = 200 ] && [ "\$s" = 200 ] && [ "\$p" = 200 ] && break
  sleep 1
done
echo "api=\$a site=\$s pay=\$p"
[ "\$a" = 200 ] && [ "\$s" = 200 ] && [ "\$p" = 200 ]

# 管理员凭据幂等同步（独立 ops profile；不进入常驻 api 容器环境）。
# 必须无条件执行：admin-sync 先完成 PG 侧管理员建号/提升/重置，邮箱密码同步只是
# 附带步骤且失败仅 Warn（server/cmd/hive/admin.go）；若用 Stalwart 健康门控跳过
# 整个命令，首次部署或凭证轮换时 Hive 管理员账号/新密码就不会落库。
echo "== admin sync =="
sudo -n env HIVE_IMAGE_TAG=\$TAG docker compose --env-file \$ROOT/.env -f docker-compose.go.yml --profile ops run -T --rm --no-deps admin-sync </dev/null
DEPLOY_OK=1
REMOTE

echo "== public smoke =="
# 本机 curl 在部分代理/TLS 栈下会对 hive.fde2e.com 返回 000；用 Python 的
# OpenSSL 栈做公网探测，避免把本地 curl 假阴性当成部署失败。
# hive 页面未登录时由 SPA 渲染 Hive 登录页（「使用 FDE2E 账户登录」入口 → account.fde2e.com），
# nginx 不再对页面请求做 302：hive 根与 /login 均 200 返回 SPA HTML（不跟随重定向，断言 200）；
# account 登录中心与两域 healthz 必须 200；旧域 accounts.fde2e.com
# 所有路径 302 到同 path+query 的 account.fde2e.com（change rename-accounts-host）。
# fetch() 输出 "code|location"（location 可能为空）。
fetch() {
  python3 - "$1" <<'PYCODE'
import sys, urllib.request, urllib.error
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None
opener = urllib.request.build_opener(NoRedirect)
def emit(response):
    code = getattr(response, "code", None) or getattr(response, "status", None) or "000"
    location = ""
    try:
        location = (response.headers.get("Location") or "").strip()
    except Exception:
        location = ""
    print(f"{code}|{location}".replace("\n", " "))
try:
    with opener.open(sys.argv[1], timeout=10) as response:
        emit(response)
except urllib.error.HTTPError as response:
    emit(response)
except Exception:
    print("000|")
PYCODE
}
load_smoke() {
  local name=$1 url=$2 raw
  raw=$(fetch "$url")
  printf -v "${name}_code" '%s' "${raw%%|*}"
  printf -v "${name}_location" '%s' "${raw#*|}"
}
load_smoke account_home https://account.fde2e.com/
load_smoke account_healthz https://account.fde2e.com/healthz
load_smoke hive_home https://hive.fde2e.com/
load_smoke hive_login https://hive.fde2e.com/login
load_smoke healthz https://hive.fde2e.com/healthz
load_smoke legacy_root https://accounts.fde2e.com/
load_smoke legacy_healthz https://accounts.fde2e.com/healthz
echo "account_home=${account_home_code} account_healthz=${account_healthz_code} hive_home=${hive_home_code} hive_login=${hive_login_code} healthz=${healthz_code} legacy_root=${legacy_root_code}|${legacy_root_location} legacy_healthz=${legacy_healthz_code}|${legacy_healthz_location}"
[ "$account_home_code" = 200 ] && [ "$account_healthz_code" = 200 ] && [ "$hive_home_code" = 200 ] && [ "$hive_login_code" = 200 ] && [ "$healthz_code" = 200 ] && [ "$legacy_root_code" = 302 ] && [ "$legacy_root_location" = "https://account.fde2e.com/" ] && [ "$legacy_healthz_code" = 302 ] && [ "$legacy_healthz_location" = "https://account.fde2e.com/healthz" ] || {
  echo "public smoke failed: account/ hive/ legacy/accounts 断言未全部满足" >&2
  exit 1
}
echo "DONE tag=$TAG"
