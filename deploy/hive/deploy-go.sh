#!/usr/bin/env bash
# Hive Go 生产发布：本机构建 → 投递镜像/前端 → 服务器只 load/up。
#
# 用法（仓库根）：
#   bash deploy/hive/deploy-go.sh [--skip-web]
#
# 前置：ssh 别名可达（默认 fde2e-cloud，可用 SERVER_SSH_ALIAS 覆盖）、本机 docker/Go/pnpm。
# 不触碰：数据库 schema（迁移随镜像内嵌，`hive migrate` 由手工窗口执行）、其它产品容器。
set -euo pipefail

SSH_ALIAS=${SERVER_SSH_ALIAS:-fde2e-cloud}
ROOT=/opt/fde2e/hive
WWW=/opt/1panel/apps/openresty/openresty/www/hive/web
TAG=${HIVE_TAG:-go-$(date +%Y%m%d%H%M)}
REPO_ROOT=$(cd "$(dirname "$0")/../.." && pwd)
SKIP_WEB=0
[[ "${1:-}" == "--skip-web" ]] && SKIP_WEB=1

rssh() { ssh -o BatchMode=yes "$SSH_ALIAS" "$@"; }

echo "== preflight =="
rssh 'sudo -n docker ps --format "{{.Names}}" | grep -q fde2e-hive-pg' || { echo "production pg not running"; exit 1; }

echo "== build (linux/amd64) =="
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

if [[ "$SKIP_WEB" == 0 ]]; then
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
tar -czf "/tmp/hive-mail-src.tgz" -C "$REPO_ROOT/deploy/hive" mail nginx/mail.fde2e.com.conf
scp -q "/tmp/hive-mail-src.tgz" "$SSH_ALIAS:/tmp/hive-mail-src.tgz"
[[ "$SKIP_WEB" == 0 ]] && scp -q "/tmp/hive-web-$TAG.tgz" "$SSH_ALIAS:/tmp/hive-web-$TAG.tgz"

echo "== switch =="
rssh "sudo -n bash -s" <<REMOTE
set -euo pipefail
ROOT=$ROOT
WWW=$WWW
TAG=$TAG
SKIP_WEB=$SKIP_WEB
cd \$ROOT/src/deploy/hive
sudo -n install -m 644 /tmp/hive-compose-go.yml docker-compose.go.yml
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
REMOTE

echo "== public smoke =="
code() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
echo "home=$(code https://hive.fde2e.com/) login=$(code https://hive.fde2e.com/login) healthz=$(code https://hive.fde2e.com/healthz)"
echo "DONE tag=$TAG"
