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
# DNAT 直转到 frps 容器 IP。容器 IP 每次 recreate 可能变化，故部署时幂等重装：
# 先删掉同 dport 段的旧规则，再按当前容器 IP 添加。规则不随重启保留，每次部署/重启后
# 重跑本脚本即可恢复（也可手工按 README「TCP 隧道」段执行）。
TCP_MIN=\$(sudo -n grep -E '^TUNNEL_TCP_PORT_MIN=' \$ROOT/.env | cut -d= -f2 | tr -d ' \r')
TCP_MAX=\$(sudo -n grep -E '^TUNNEL_TCP_PORT_MAX=' \$ROOT/.env | cut -d= -f2 | tr -d ' \r')
FRPS_IP=\$(sudo -n docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}' fde2e-hive-frps 2>/dev/null | awk '{print \$1}')
if [ -n "\$TCP_MIN" ] && [ -n "\$TCP_MAX" ] && [ -n "\$FRPS_IP" ]; then
  while sudo -n iptables -t nat -D PREROUTING -p tcp --dport \$TCP_MIN:\$TCP_MAX -j DNAT --to-destination \$FRPS_IP 2>/dev/null; do :; done
  while sudo -n iptables -D FORWARD -p tcp -d \$FRPS_IP --dport \$TCP_MIN:\$TCP_MAX -j ACCEPT 2>/dev/null; do :; done
  sudo -n iptables -t nat -A PREROUTING -p tcp --dport \$TCP_MIN:\$TCP_MAX -j DNAT --to-destination \$FRPS_IP
  sudo -n iptables -A FORWARD -p tcp -d \$FRPS_IP --dport \$TCP_MIN:\$TCP_MAX -j ACCEPT
  echo "tcp-tunnel DNAT \$TCP_MIN-\$TCP_MAX -> \$FRPS_IP"
fi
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
