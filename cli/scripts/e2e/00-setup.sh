#!/usr/bin/env bash
# 00-setup.sh — 本地全链 E2E 环境：二进制 + 一次性 PG + 迁移 + admin + serve。
# 幂等：会先杀旧 serve（$RUN_DIR/serve.pid），重建数据库（丢弃上一轮数据）。
set -euo pipefail

RUN_DIR="${RUN_DIR:-/tmp/hive-cli-e2e}"
ORIGIN="${ORIGIN:-http://127.0.0.1:13850}"
PORT="${PORT:-13850}"
DB_NAME="${DB_NAME:-hive_cli_e2e}"
PG_URL="${PG_URL:-postgres://hive:hive@127.0.0.1:15432}"
CONTAINER="${CONTAINER:-hive-dev-db}"
ADMIN_USERNAME="${ADMIN_USERNAME:-hiveowner}"

E2E_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$E2E_DIR/../../.." && pwd)"

mkdir -p "$RUN_DIR/bin" "$RUN_DIR/home" "$RUN_DIR/logs"

echo "== [1/6] 构建 server 与 CLI 二进制（$RUN_DIR/bin）"
(cd "$REPO_ROOT/server" && go build -o "$RUN_DIR/bin/hive" ./cmd/hive)
(cd "$REPO_ROOT/cli" && go build -o "$RUN_DIR/bin/hive-cli" .)

echo "== [2/6] 重建数据库 $DB_NAME"
if command -v psql >/dev/null 2>&1; then
  PGPASSWORD="${PGPASSWORD:-hive}" psql -h 127.0.0.1 -p 15432 -U hive -d postgres -c "DROP DATABASE IF EXISTS $DB_NAME;" \
    -c "CREATE DATABASE $DB_NAME;" >/dev/null
else
  docker exec "$CONTAINER" psql -U hive -d postgres -c "DROP DATABASE IF EXISTS $DB_NAME;" \
    -c "CREATE DATABASE $DB_NAME;" >/dev/null
fi

export DATABASE_URL="$PG_URL/$DB_NAME"
echo "== [3/6] 迁移"
"$RUN_DIR/bin/hive" migrate 2>&1 | tail -2

echo "== [4/6] bootstrap admin（凭据写 $RUN_DIR/admin.env 0600，不打印）"
if [ ! -f "$RUN_DIR/admin.env" ]; then
  PW="E2e-$(openssl rand -hex 12)"
  printf 'ADMIN_USERNAME=%s\nADMIN_PASSWORD=%s\n' "$ADMIN_USERNAME" "$PW" > "$RUN_DIR/admin.env"
  chmod 600 "$RUN_DIR/admin.env"
fi
set -a; . "$RUN_DIR/admin.env"; set +a
ADMIN_USERNAME="$ADMIN_USERNAME" ADMIN_PASSWORD="$ADMIN_PASSWORD" \
  ADMIN_DISPLAY_NAME="Hive Owner (E2E)" \
  "$RUN_DIR/bin/hive" bootstrap-admin 2>&1 | grep bootstrap || true

echo "== [5/6] 写 serve.env（含 TURN_SECRET，webrtc ice 才可签发）"
cat > "$RUN_DIR/serve.env" <<EOF
DATABASE_URL=$PG_URL/$DB_NAME
HIVE_ENV=development
HOST=127.0.0.1
PORT=$PORT
AUTH_SECRET=e2e-local-$(openssl rand -hex 16)
TURN_SECRET=e2e-turn-$(openssl rand -hex 12)
TURN_HOST=webrtc.e2e.local
LOG_LEVEL=info
EOF
chmod 600 "$RUN_DIR/serve.env"

echo "== [6/6] 重启 serve"
if [ -f "$RUN_DIR/serve.pid" ]; then kill "$(cat "$RUN_DIR/serve.pid")" 2>/dev/null || true; sleep 0.5; fi
set -a; . "$RUN_DIR/serve.env"; set +a
# Background the server as a direct child of this script: `$!` is the real
# serve pid, and nothing keeps the caller's stdout pipe open (a grouping
# subshell here would hold the pipe until serve exits and make `| tail` hang).
cd "$RUN_DIR"
nohup ./bin/hive serve > logs/serve.log 2>&1 &
echo $! > serve.pid
for i in $(seq 1 50); do
  if curl -sf "$ORIGIN/healthz" >/dev/null 2>&1; then break; fi
  sleep 0.2
done
curl -sf "$ORIGIN/healthz" >/dev/null && curl -sf "$ORIGIN/v1/healthz" >/dev/null \
  && echo "serve ready: $ORIGIN (pid $(cat "$RUN_DIR/serve.pid"))"
