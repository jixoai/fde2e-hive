#!/usr/bin/env bash
# deploy/hive/sync-admin.sh — 生产 hive admin 凭据对齐（本地 .env 为唯一真源）
#
# 意图（Owner 2026-11-11）：把 /opt/fde2e/hive/secrets/admin-initial 与生产 DB 的 admin
# 账号统一为本地 apps/api/.env 的 ADMIN_USERNAME / ADMIN_PASSWORD / ADMIN_DISPLAY_NAME。
#
# 用法：
#   bash deploy/hive/sync-admin.sh --dry-run    # 只打印计划，不改任何东西
#   bash deploy/hive/sync-admin.sh              # 实跑（幂等）
# 可覆盖环境变量：
#   ENV_FILE          本地真源文件（默认 apps/api/.env）
#   SERVER_ALIAS      ssh 别名（默认 fde2e-cloud）
#   REMOTE_ROOT       服务器 hive 根目录（默认 /opt/fde2e/hive）
#   PUBLIC_HOST       验活域名（默认 hive.fde2e.com）
#   SOURCE_USERNAME   库内存在多个 admin 时，显式指定要重命名哪一个（默认不猜）
#
# 行为（幂等）：
#   1. 读本地 env；缺项即退出；任何日志不打印密码。
#   2. 远程备份 secrets/admin-initial 与 .env 为 <file>.bak.<UTC 时间戳>（600）。
#   3. 目标用户名不存在且库内恰有一个 admin → 事务内重命名（username/displayUsername/
#      name/email；email 由 username 派生，见 apps/api/src/auth/index.ts synthesizeEmail）；
#      目标已存在 → 跳过；admin 多于一个 → 报错，须 SOURCE_USERNAME 显式指定。
#   4. 密码对齐：优先 API（旧密码只从服务器 secret 文件读取，经回环 443 登录后改密）；
#      旧密码不可用 → 本地 @node-rs/argon2 生成 argon2id PHC 直写 DB，并删除该账号
#      会话/API 令牌（等价「改密全吊销」）。
#   5. 写 secrets/admin-initial（600 root:root）为本地三项值。
#   6. 验证：新用户名+本地密码登录 200 且 role=admin；旧用户名登录失败；非目标账号不变。
#   7. --dry-run 只打印计划；失败打印已执行步骤与回滚命令（用备份文件还原），退出非零。
#
# 安全纪律：
#   - 明文密码只经 ssh stdin / 远程 600 临时文件 / 远端 secret 文件流转，绝不进 argv 与日志；
#   - 本地/远程临时目录跑完即删；失败时本地仅保留回滚 SQL（旧密码哈希，600）供还原。
#   - 登录/改密全部在服务器回环完成（curl --resolve ...:443:127.0.0.1），避免本机代理干扰。

set -euo pipefail
umask 077

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO_ROOT=$(cd "${SCRIPT_DIR}/../.." && pwd)

ENV_FILE=${ENV_FILE:-"${REPO_ROOT}/apps/api/.env"}
SERVER_ALIAS=${SERVER_ALIAS:-fde2e-cloud}
REMOTE_ROOT=${REMOTE_ROOT:-/opt/fde2e/hive}
PUBLIC_HOST=${PUBLIC_HOST:-hive.fde2e.com}
PUBLIC_ORIGIN=${PUBLIC_ORIGIN:-"https://${PUBLIC_HOST}"}
PG_CONTAINER=${PG_CONTAINER:-fde2e-hive-pg}
PG_USER=${PG_USER:-hive}
PG_DB=${PG_DB:-hive}
API_HEALTH_URL=${API_HEALTH_URL:-http://127.0.0.1:8804/healthz}
SOURCE_USERNAME=${SOURCE_USERNAME:-}
DRY_RUN=0

SSH_OPTS=(-o BatchMode=yes -o ConnectTimeout=15 -o ServerAliveInterval=15 -o ServerAliveCountMax=4 -o LogLevel=ERROR)

ADMIN_USERNAME=""
ADMIN_PASSWORD=""
ADMIN_DISPLAY_NAME=""
USERS_BEFORE=""
USERS_AFTER=""
TARGET_EXISTS=0
TARGET_ID=""
TARGET_ROLE=""
TARGET_BANNED=""
SECRET_CONTENT=""
RENAME_NEEDED=0
RENAME_FROM=""
RENAME_ID=""
RENAME_OLD_DISPLAY=""
RENAME_OLD_NAME=""
RENAME_OLD_EMAIL=""
RENAME_DONE=0
SECRET_MODE=""
SECRET_USER=""
SECRET_PW_MATCH="no"
SECRET_CONTENT_MATCH="no"
PASSWORD_MODE=""
PASSWORD_CHANGED=0
BACKUP_SECRET=""
BACKUP_ENV=""
WORK_DIR=""
REMOTE_WORK=""
STEPS_DONE=()
CONTAINERS_BEFORE=""
PUBLIC_SMOKE_BEFORE=""
API_HEALTH_BEFORE=""

log() { printf '[sync-admin] %s\n' "$*"; }
die() {
  printf '[sync-admin] ERROR: %s\n' "$*" >&2
  print_rollback >&2
  exit 1
}
on_err() {
  local line=$1
  set +e
  trap - ERR
  printf '[sync-admin] 未预期的失败（行 %s）\n' "$line" >&2
  print_rollback >&2
  exit 1
}
trap 'on_err $LINENO' ERR

cleanup() {
  local rc=$?
  if [ -n "${REMOTE_WORK}" ]; then
    ssh "${SSH_OPTS[@]}" "$SERVER_ALIAS" "rm -rf '${REMOTE_WORK}'" >/dev/null 2>&1 || true
  fi
  if [ -n "${WORK_DIR}" ]; then
    if [ "$rc" -eq 0 ]; then
      rm -rf "$WORK_DIR"
    else
      printf '[sync-admin] 回滚产物保留：%s\n' "$WORK_DIR" >&2
    fi
  fi
}
trap cleanup EXIT

usage() {
  sed -n '2,30p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

parse_args() {
  while [ $# -gt 0 ]; do
    case "$1" in
      --dry-run) DRY_RUN=1 ;;
      -h|--help) usage; exit 0 ;;
      *) printf '[sync-admin] 未知参数：%s\n' "$1" >&2; usage; exit 2 ;;
    esac
    shift
  done
}

require_tools() {
  local cmd
  for cmd in ssh curl node shasum mktemp sed awk grep; do
    command -v "$cmd" >/dev/null 2>&1 || die "缺少本地命令：$cmd"
  done
}

read_env_value() {
  local key=$1 line
  line=$(grep -E "^[[:space:]]*${key}=" "$ENV_FILE" | tail -n 1 || true)
  [ -n "$line" ] || return 1
  line=${line#*=}
  line=$(printf '%s' "$line" | tr -d '\r')
  case "$line" in
    \"*\") line=${line#\"}; line=${line%\"} ;;
    \'*\') line=${line#\'}; line=${line%\'} ;;
  esac
  printf '%s' "$line"
}

load_env_file() {
  [ -f "$ENV_FILE" ] || die "找不到本地 env 文件：${ENV_FILE}"
  ADMIN_USERNAME=$(read_env_value ADMIN_USERNAME) || die "env 缺少 ADMIN_USERNAME"
  ADMIN_PASSWORD=$(read_env_value ADMIN_PASSWORD) || die "env 缺少 ADMIN_PASSWORD"
  ADMIN_DISPLAY_NAME=$(read_env_value ADMIN_DISPLAY_NAME) || die "env 缺少 ADMIN_DISPLAY_NAME"

  [[ "$ADMIN_USERNAME" =~ ^[a-z0-9]{3,30}$ ]] || die "ADMIN_USERNAME 不合法（须 ^[a-z0-9]{3,30}$）"
  [ "${#ADMIN_PASSWORD}" -ge 10 ] && [ "${#ADMIN_PASSWORD}" -le 128 ] || die "ADMIN_PASSWORD 长度须为 10-128 位"
  case "$ADMIN_PASSWORD" in
    *[[:cntrl:]]*) die "ADMIN_PASSWORD 含控制字符（env 值须单行）" ;;
  esac
  [ -n "$ADMIN_DISPLAY_NAME" ] || die "ADMIN_DISPLAY_NAME 为空"
  case "$ADMIN_DISPLAY_NAME" in
    *[[:cntrl:]]*) die "ADMIN_DISPLAY_NAME 含控制字符" ;;
  esac

  local mode
  mode=$(stat -f %Lp "$ENV_FILE" 2>/dev/null || stat -c %a "$ENV_FILE" 2>/dev/null || printf '?')
  if [ "$mode" != "600" ]; then
    log "WARN: ${ENV_FILE} 权限为 ${mode}（期望 600）"
  fi
  log "本地真源：${ENV_FILE}（ADMIN_USERNAME=${ADMIN_USERNAME}，密码 ${#ADMIN_PASSWORD} 位，未回显）"
}

remote() {
  ssh "${SSH_OPTS[@]}" "$SERVER_ALIAS" "$@"
}

# 远程脚本走 stdin，参数走 argv（只传非敏感值）
remote_script() {
  local a args=""
  for a in "$@"; do args+=" $(printf '%q' "$a")"; done
  ssh "${SSH_OPTS[@]}" "$SERVER_ALIAS" "bash -s --${args}"
}

remote_sql() {
  ssh "${SSH_OPTS[@]}" "$SERVER_ALIAS" \
    "sudo -n docker exec -i ${PG_CONTAINER} psql -U ${PG_USER} -d ${PG_DB} -q -v ON_ERROR_STOP=1 -A -t -F '|'"
}

psql_lit() {
  printf '%s' "$1" | sed "s/'/''/g"
}

state_get() {
  printf '%s\n' "$1" | sed -n "s/^$2=//p" | tail -n 1
}

public_smoke() {
  local root health
  root=$(curl -s --noproxy '*' --max-time 20 -o /dev/null -w '%{http_code}' "https://${PUBLIC_HOST}/" || true)
  health=$(curl -s --noproxy '*' --max-time 20 -o /dev/null -w '%{http_code}' "https://${PUBLIC_HOST}/healthz" || true)
  printf '%s:%s' "$root" "$health"
}

api_health() {
  remote "curl -s --max-time 10 -o /dev/null -w '%{http_code}' '${API_HEALTH_URL}'"
}

container_snapshot() {
  # 只取稳定字段（名字/重启计数/启动时刻/健康态）：Status 里的 "Up X hours" 会随时间变化
  remote 'sudo -n docker ps --filter name=fde2e-hive- --format "{{.Names}}" | sort; printf "%s\n" "--inspect--"; sudo -n docker inspect --format "{{.Name}}|{{.RestartCount}}|{{.State.StartedAt}}|{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}" $(sudo -n docker ps -q --filter name=fde2e-hive-) | sort'
}

snapshot_users() {
  remote_sql <<'SQL'
SELECT id, username, COALESCE("displayUsername", ''), name, email, COALESCE(role, ''), COALESCE(banned::text, 'false'), COALESCE(kind, ''), COALESCE("createdVia", '') FROM "user" ORDER BY "createdAt";
SQL
}

secret_state() {
  remote_script "$REMOTE_ROOT" "$1" "$2" <<'SH'
set -u
ROOT=$1; PWSHA=$2; CSHA=$3
F="$ROOT/secrets/admin-initial"
if ! sudo -n test -s "$F"; then
  echo "SECRET_MISSING=yes"
  exit 0
fi
echo "SECRET_MODE=$(sudo -n stat -c '%a %U:%G' "$F")"
echo "SECRET_USER=$(sudo -n sed -n 's/^ADMIN_USERNAME=//p' "$F")"
SPW=$(sudo -n sed -n 's/^ADMIN_PASSWORD=//p' "$F")
SPWSHA=$(printf '%s' "$SPW" | sha256sum | awk '{print $1}')
REMOTE_CSHA=$(sudo -n sha256sum "$F" | awk '{print $1}')
if [ "$SPWSHA" = "$PWSHA" ]; then echo "SECRET_PW_MATCH=yes"; else echo "SECRET_PW_MATCH=no"; fi
if [ "$REMOTE_CSHA" = "$CSHA" ]; then echo "SECRET_CONTENT_MATCH=yes"; else echo "SECRET_CONTENT_MATCH=no"; fi
SH
}

login_probe() {
  remote_script "$REMOTE_WORK" "$PUBLIC_ORIGIN" "$PUBLIC_HOST" "$1" "$2" <<'SH'
set -u
WORK=$1; ORIGIN=$2; HOST=$3; USER=$4; PWFILE=$5
if [ ! -s "$PWFILE" ]; then
  echo "LOGIN_CODE=missing-pwfile"
  exit 0
fi
PW=$(cat "$PWFILE")
json_escape() { printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'; }
BODY=$(printf '{"identifier":"%s","password":"%s","loginType":"enterprise"}' "$(json_escape "$USER")" "$(json_escape "$PW")")
RESP="$WORK/login-resp.$$"
JAR="$WORK/login-jar.$$"
CODE=$(printf '%s' "$BODY" | curl -sS --max-time 20 -o "$RESP" -w '%{http_code}' \
  --resolve "$HOST:443:127.0.0.1" "$ORIGIN/api/auth/login" \
  -H 'Content-Type: application/json' -H "Origin: $ORIGIN" -c "$JAR" --data @-) || CODE=000
echo "LOGIN_CODE=$CODE"
if [ "$CODE" = "200" ] && grep -Eq '"role"[[:space:]]*:[[:space:]]*"admin"' "$RESP" 2>/dev/null; then
  echo "LOGIN_ROLE_ADMIN=yes"
else
  echo "LOGIN_ROLE_ADMIN=no"
fi
if [ "$CODE" = "200" ]; then
  LCODE=$(curl -sS --max-time 20 -o /dev/null -w '%{http_code}' --resolve "$HOST:443:127.0.0.1" \
    "$ORIGIN/api/auth/logout" -H "Origin: $ORIGIN" -b "$JAR" -X POST) || LCODE=000
  echo "LOGOUT_CODE=$LCODE"
fi
rm -f "$RESP" "$JAR"
SH
}

api_change_password() {
  remote_script "$REMOTE_WORK" "$REMOTE_ROOT" "$PUBLIC_ORIGIN" "$PUBLIC_HOST" "$ADMIN_USERNAME" <<'SH'
set -u
WORK=$1; ROOT=$2; ORIGIN=$3; HOST=$4; USER=$5
NEWPW_FILE="$WORK/new-password"
OLD_PW=$(sudo -n sed -n 's/^ADMIN_PASSWORD=//p' "$ROOT/secrets/admin-initial")
NEW_PW=$(cat "$NEWPW_FILE")
json_escape() { printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'; }
LOGIN_BODY=$(printf '{"identifier":"%s","password":"%s","loginType":"enterprise"}' "$(json_escape "$USER")" "$(json_escape "$OLD_PW")")
RESP="$WORK/api-login-resp.$$"
JAR="$WORK/api-login-jar.$$"
CODE=$(printf '%s' "$LOGIN_BODY" | curl -sS --max-time 20 -o "$RESP" -w '%{http_code}' \
  --resolve "$HOST:443:127.0.0.1" "$ORIGIN/api/auth/login" \
  -H 'Content-Type: application/json' -H "Origin: $ORIGIN" -c "$JAR" --data @-) || CODE=000
echo "API_OLD_LOGIN_CODE=$CODE"
if [ "$CODE" != "200" ]; then
  rm -f "$RESP" "$JAR"
  echo "API_CHANGE=old-login-unusable"
  exit 0
fi
CHANGE_BODY=$(printf '{"oldPassword":"%s","newPassword":"%s"}' "$(json_escape "$OLD_PW")" "$(json_escape "$NEW_PW")")
PRESP="$WORK/api-change-resp.$$"
CCODE=$(printf '%s' "$CHANGE_BODY" | curl -sS --max-time 30 -o "$PRESP" -w '%{http_code}' \
  --resolve "$HOST:443:127.0.0.1" "$ORIGIN/api/auth/password" \
  -H 'Content-Type: application/json' -H "Origin: $ORIGIN" -b "$JAR" --data @-) || CCODE=000
echo "API_CHANGE_CODE=$CCODE"
if [ "$CCODE" = "200" ]; then
  echo "API_CHANGE=ok"
elif grep -q '不能与当前密码相同' "$PRESP" 2>/dev/null; then
  echo "API_CHANGE=already-aligned"
else
  ERRCODE=$(grep -oE '"code"[[:space:]]*:[[:space:]]*"[^"]+"' "$PRESP" 2>/dev/null | head -n 1 || true)
  echo "API_CHANGE=error ${ERRCODE}"
fi
rm -f "$RESP" "$JAR" "$PRESP"
SH
}

preflight() {
  remote 'true' >/dev/null || die "无法 ssh ${SERVER_ALIAS}（检查 ~/.ssh/config）"

  PUBLIC_SMOKE_BEFORE=$(public_smoke)
  log "前置 smoke：https://${PUBLIC_HOST}/ 与 /healthz -> ${PUBLIC_SMOKE_BEFORE}"
  [ "$PUBLIC_SMOKE_BEFORE" = "200:200" ] || die "前置 smoke 失败（期望 200:200），中止"

  API_HEALTH_BEFORE=$(api_health)
  log "API /healthz（服务器回环）-> ${API_HEALTH_BEFORE}"
  [ "$API_HEALTH_BEFORE" = "200" ] || die "API /healthz 非 200，中止"

  CONTAINERS_BEFORE=$(container_snapshot)
  local running
  running=$(printf '%s\n' "$CONTAINERS_BEFORE" | grep -c '^fde2e-hive-' || true)
  log "容器快照：${running} 个 fde2e-hive-* 容器"
}

inspect_state() {
  USERS_BEFORE=$(snapshot_users)
  [ -n "$USERS_BEFORE" ] || die "数据库用户列表为空（异常）"

  local target_count admin_count admin_rows target_row source_row
  target_count=$(printf '%s\n' "$USERS_BEFORE" | awk -F'|' -v u="$ADMIN_USERNAME" '$2 == u { n++ } END { print n + 0 }')
  admin_rows=$(printf '%s\n' "$USERS_BEFORE" | awk -F'|' '$6 == "admin"')
  admin_count=$(printf '%s\n' "$USERS_BEFORE" | awk -F'|' '$6 == "admin" { n++ } END { print n + 0 }')

  if [ "$target_count" -gt 1 ]; then
    die "数据库存在多个 ${ADMIN_USERNAME}（数据异常），请人工处理"
  fi

  if [ "$target_count" -eq 1 ]; then
    TARGET_EXISTS=1
    target_row=$(printf '%s\n' "$USERS_BEFORE" | awk -F'|' -v u="$ADMIN_USERNAME" '$2 == u')
    IFS='|' read -r TARGET_ID _ _ _ _ TARGET_ROLE TARGET_BANNED _ _ <<< "$target_row"
    [ "$TARGET_ROLE" = "admin" ] || die "目标账号 ${ADMIN_USERNAME} 存在但 role=${TARGET_ROLE}（不是 admin），请人工处理"
    [ "$TARGET_BANNED" != "true" ] || die "目标账号 ${ADMIN_USERNAME} 已被禁用，请人工处理"
  else
    [ "$admin_count" -ge 1 ] || die "库内没有 admin 账号可重命名"
    source_row=""
    if [ "$admin_count" -eq 1 ]; then
      source_row="$admin_rows"
    elif [ -n "$SOURCE_USERNAME" ]; then
      source_row=$(printf '%s\n' "$admin_rows" | awk -F'|' -v u="$SOURCE_USERNAME" '$2 == u')
      [ -n "$source_row" ] || die "SOURCE_USERNAME=${SOURCE_USERNAME} 不是库内 admin"
    else
      die "库内有 ${admin_count} 个 admin（$(printf '%s' "$admin_rows" | awk -F'|' '{ printf "%s ", $2 }')）；请用 SOURCE_USERNAME=<username> 显式指定要重命名的账号"
    fi
    IFS='|' read -r RENAME_ID RENAME_FROM RENAME_OLD_DISPLAY RENAME_OLD_NAME RENAME_OLD_EMAIL _ _ _ _ <<< "$source_row"
    TARGET_ID="$RENAME_ID"
    TARGET_ROLE="admin"
    RENAME_NEEDED=1
  fi

  local pw_sha content_sha state
  pw_sha=$(printf '%s' "$ADMIN_PASSWORD" | shasum -a 256 | awk '{print $1}')
  content_sha=$(printf '%s' "$SECRET_CONTENT" | shasum -a 256 | awk '{print $1}')
  state=$(secret_state "$pw_sha" "$content_sha")
  if [ "$(state_get "$state" SECRET_MISSING)" = "yes" ]; then
    die "服务器 ${REMOTE_ROOT}/secrets/admin-initial 不存在"
  fi
  SECRET_MODE=$(state_get "$state" SECRET_MODE)
  SECRET_USER=$(state_get "$state" SECRET_USER)
  SECRET_PW_MATCH=$(state_get "$state" SECRET_PW_MATCH)
  SECRET_CONTENT_MATCH=$(state_get "$state" SECRET_CONTENT_MATCH)
  log "服务器 secret：模式 ${SECRET_MODE}，用户名 ${SECRET_USER}，密码匹配=${SECRET_PW_MATCH}，内容匹配=${SECRET_CONTENT_MATCH}"
}

build_secret_content() {
  SECRET_CONTENT=$(printf 'ADMIN_USERNAME=%s\nADMIN_PASSWORD=%s\nADMIN_DISPLAY_NAME=%s\n' \
    "$ADMIN_USERNAME" "$ADMIN_PASSWORD" "$ADMIN_DISPLAY_NAME")
}

print_plan() {
  log "----- 计划 -----"
  if [ "$RENAME_NEEDED" -eq 1 ]; then
    log "重命名 admin：${RENAME_FROM} -> ${ADMIN_USERNAME}（id ${RENAME_ID}；更新 username/displayUsername/name/email）"
  else
    log "账号 ${ADMIN_USERNAME} 已存在（role=${TARGET_ROLE}），跳过重命名"
  fi
  if [ "$SECRET_PW_MATCH" = "yes" ] && [ "$SECRET_USER" = "$ADMIN_USERNAME" ]; then
    log "密码疑似已对齐（secret 文件用户名/密码与本地一致）；实跑仍会登录校验"
  else
    log "密码对齐：优先 API 改密（旧密码取自服务器 secret 文件）；不可用则回退 argon2id 直写 DB + 吊销会话/API 令牌"
  fi
  log "备份：${REMOTE_ROOT}/secrets/admin-initial.bak.<UTC> 与 ${REMOTE_ROOT}/.env.bak.<UTC>（600）"
  log "写入：${REMOTE_ROOT}/secrets/admin-initial（600 root:root）为本地三项值"
  log "验证：${ADMIN_USERNAME}+本地密码登录 200 且 role=admin；旧用户名登录失败；非目标账号不变"
  log "----------------"
}

prepare_work() {
  WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/fde2e-hive-admin-sync.XXXXXX")
  chmod 700 "$WORK_DIR"
  REMOTE_WORK=$(remote "umask 077; mktemp -d /tmp/fde2e-hive-admin-sync.XXXXXX")
  case "$REMOTE_WORK" in
    /tmp/fde2e-hive-admin-sync.*) ;;
    *) die "远程临时目录异常：${REMOTE_WORK}" ;;
  esac
  printf '%s' "$ADMIN_PASSWORD" | ssh "${SSH_OPTS[@]}" "$SERVER_ALIAS" "umask 077; cat > '${REMOTE_WORK}/new-password'"
  log "工作目录：本地 ${WORK_DIR}，远程 ${REMOTE_WORK}"
}

backup_remote() {
  local ts
  ts=$(date -u +%Y%m%dT%H%M%SZ)
  BACKUP_SECRET="${REMOTE_ROOT}/secrets/admin-initial.bak.${ts}"
  BACKUP_ENV="${REMOTE_ROOT}/.env.bak.${ts}"
  remote "set -e; sudo -n install -m 600 -o root -g root '${REMOTE_ROOT}/secrets/admin-initial' '${BACKUP_SECRET}'; sudo -n install -m 600 -o root -g root '${REMOTE_ROOT}/.env' '${BACKUP_ENV}'; sudo -n stat -c '%a %U:%G %s %n' '${BACKUP_SECRET}' '${BACKUP_ENV}'"
  log "备份完成：${BACKUP_SECRET} / ${BACKUP_ENV}"
  STEPS_DONE+=("备份 secret 与 .env -> *.bak.${ts}")
}

write_rename_rollback_sql() {
  {
    printf "\\set target '%s'\n" "$(psql_lit "$RENAME_FROM")"
    printf "\\set display '%s'\n" "$(psql_lit "$RENAME_OLD_DISPLAY")"
    printf "\\set name '%s'\n" "$(psql_lit "$RENAME_OLD_NAME")"
    printf "\\set email '%s'\n" "$(psql_lit "$RENAME_OLD_EMAIL")"
    printf "\\set uid '%s'\n" "$(psql_lit "$RENAME_ID")"
    cat <<'SQL'
BEGIN;
UPDATE "user" SET username = :'target', "displayUsername" = :'display', name = :'name', email = :'email', "updatedAt" = now() WHERE id = :'uid';
COMMIT;
SQL
  } > "${WORK_DIR}/rollback-rename.sql"
  chmod 600 "${WORK_DIR}/rollback-rename.sql"
}

do_rename() {
  local out
  write_rename_rollback_sql
  out=$({
    printf "\\set target '%s'\n" "$(psql_lit "$ADMIN_USERNAME")"
    printf "\\set display '%s'\n" "$(psql_lit "$ADMIN_DISPLAY_NAME")"
    printf "\\set email '%s'\n" "$(psql_lit "${ADMIN_USERNAME}@users.hive.internal")"
    printf "\\set uid '%s'\n" "$(psql_lit "$RENAME_ID")"
    printf "\\set from '%s'\n" "$(psql_lit "$RENAME_FROM")"
    cat <<'SQL'
BEGIN;
UPDATE "user" SET username = :'target', "displayUsername" = :'target', name = :'display', email = :'email', "updatedAt" = now() WHERE id = :'uid' AND username = :'from' RETURNING username;
COMMIT;
SQL
  } | remote_sql)
  [ "$out" = "$ADMIN_USERNAME" ] || die "重命名未命中唯一目标（psql 输出异常）"
  RENAME_DONE=1
  log "已重命名 admin：${RENAME_FROM} -> ${ADMIN_USERNAME}"
  STEPS_DONE+=("重命名 admin ${RENAME_FROM} -> ${ADMIN_USERNAME}")
}

capture_old_credentials() {
  local row old_hash old_must old_exp
  row=$(remote_sql <<SQL
SELECT a.password, COALESCE(u."mustChangePassword"::text, ''), COALESCE(u."initialPasswordExpiresAt"::text, '')
FROM account a JOIN "user" u ON u.id = a."userId"
WHERE a."userId" = '$(psql_lit "$TARGET_ID")' AND a."providerId" = 'credential';
SQL
)
  IFS='|' read -r old_hash old_must old_exp <<< "$row"
  [ -n "$old_hash" ] || die "找不到目标账号的 credential 密码行，无法建立回滚点"
  {
    printf "\\set hash '%s'\n" "$(psql_lit "$old_hash")"
    printf "\\set uid '%s'\n" "$(psql_lit "$TARGET_ID")"
    printf "\\set must '%s'\n" "$(psql_lit "$old_must")"
    printf "\\set exp '%s'\n" "$(psql_lit "$old_exp")"
    cat <<'SQL'
BEGIN;
UPDATE account SET password = :'hash', "updatedAt" = now() WHERE "userId" = :'uid' AND "providerId" = 'credential';
UPDATE "user" SET "mustChangePassword" = NULLIF(:'must', '')::boolean, "initialPasswordExpiresAt" = NULLIF(:'exp', '')::timestamptz, "updatedAt" = now() WHERE id = :'uid';
COMMIT;
SQL
  } > "${WORK_DIR}/rollback-password.sql"
  chmod 600 "${WORK_DIR}/rollback-password.sql"
  log "已保存密码回滚点（旧哈希仅存本地 600 文件）"
}

generate_argon2_hash() {
  local hash
  hash=$(printf '%s' "$ADMIN_PASSWORD" | (cd "${REPO_ROOT}/apps/api" && node --input-type=module -e '
import { hash, verify } from "@node-rs/argon2";
const chunks = [];
for await (const chunk of process.stdin) chunks.push(chunk);
const password = Buffer.concat(chunks).toString("utf8");
const digest = await hash(password, { algorithm: 2 });
if (!(await verify(digest, password))) {
  console.error("argon2 self-check failed");
  process.exit(1);
}
process.stdout.write(digest);
') || die "argon2id 哈希生成失败（检查 apps/api 依赖 @node-rs/argon2）")
  case "$hash" in
    '$argon2id$v=19$m=19456,t=2,p=1$'*) ;;
    *) die "argon2id 哈希形态异常（未匹配既有参数 m=19456,t=2,p=1）" ;;
  esac
  [ "${#hash}" -eq 97 ] || die "argon2id 哈希长度异常（期望 97）"
  printf '%s' "$hash"
}

hash_align_password() {
  local hash out
  hash=$(generate_argon2_hash)
  out=$({
    printf "\\set hash '%s'\n" "$(psql_lit "$hash")"
    printf "\\set uid '%s'\n" "$(psql_lit "$TARGET_ID")"
    cat <<'SQL'
BEGIN;
UPDATE account SET password = :'hash', "updatedAt" = now() WHERE "userId" = :'uid' AND "providerId" = 'credential' RETURNING "userId";
DELETE FROM session WHERE "userId" = :'uid';
DELETE FROM apikey WHERE "referenceId" = :'uid';
COMMIT;
SQL
  } | remote_sql)
  [ "$out" = "$TARGET_ID" ] || die "密码更新未命中唯一账号（psql 输出异常）"
  PASSWORD_MODE="hash-db"
  PASSWORD_CHANGED=1
  log "已直写 argon2id 哈希并吊销该账号会话/API 令牌"
  STEPS_DONE+=("密码对齐：argon2id 直写 DB + 吊销会话/API 令牌")
}

align_password() {
  local probe code role
  probe=$(login_probe "$ADMIN_USERNAME" "${REMOTE_WORK}/new-password")
  code=$(state_get "$probe" LOGIN_CODE)
  role=$(state_get "$probe" LOGIN_ROLE_ADMIN)
  if [ "$code" = "200" ]; then
    [ "$role" = "yes" ] || die "登录成功但 role 不是 admin（状态异常），中止"
    PASSWORD_MODE="already-aligned"
    log "密码已对齐（${ADMIN_USERNAME} 用本地密码登录 200），跳过改密"
    return 0
  fi
  if [ "$code" = "429" ]; then
    die "登录命中限流（429）：同一用户名 15 分钟窗口限 5 次，请稍后重跑"
  fi
  case "$code" in
    401) ;;
    403) die "登录被拒（403：账号禁用或初始密码过期），请人工处理" ;;
    *) die "登录探测异常（code=${code}），中止；请检查 API/OpenResty 状态" ;;
  esac

  capture_old_credentials

  if [ "$SECRET_USER" = "$ADMIN_USERNAME" ] || { [ "$RENAME_NEEDED" -eq 1 ] && [ "$SECRET_USER" = "$RENAME_FROM" ]; }; then
    local change
    change=$(api_change_password)
    log "API 改密探测：$(printf '%s' "$change" | tr '\n' ' ')"
    case "$(state_get "$change" API_CHANGE)" in
      ok)
        PASSWORD_MODE="api"
        PASSWORD_CHANGED=1
        STEPS_DONE+=("密码对齐：API 改密（旧密码来自服务器 secret 文件）")
        return 0
        ;;
      already-aligned)
        PASSWORD_MODE="already-aligned"
        return 0
        ;;
      old-login-unusable)
        log "旧密码不可用，回退 argon2id 直写 DB"
        ;;
      error*)
        die "API 改密失败（$(state_get "$change" API_CHANGE_CODE)），未回退直写；请人工核查"
        ;;
      *)
        die "API 改密返回异常：${change}"
        ;;
    esac
  else
    log "服务器 secret 用户名与目标/被重命名账号均不匹配，回退 argon2id 直写 DB"
  fi

  hash_align_password
}

write_secret_file() {
  local local_sha remote_sha perms
  printf '%s' "$SECRET_CONTENT" | ssh "${SSH_OPTS[@]}" "$SERVER_ALIAS" \
    "set -e; umask 077; tmp=\$(mktemp /tmp/fde2e-hive-admin-secret.XXXXXX); trap 'rm -f \"\$tmp\"' EXIT; cat > \"\$tmp\"; sudo -n install -m 600 -o root -g root \"\$tmp\" '${REMOTE_ROOT}/secrets/admin-initial'"
  local_sha=$(printf '%s' "$SECRET_CONTENT" | shasum -a 256 | awk '{print $1}')
  remote_sha=$(remote "sudo -n sha256sum '${REMOTE_ROOT}/secrets/admin-initial' | awk '{print \$1}'")
  [ "$local_sha" = "$remote_sha" ] || die "secret 文件内容校验失败（写入后哈希不一致）"
  perms=$(remote "sudo -n stat -c '%a %U:%G' '${REMOTE_ROOT}/secrets/admin-initial'")
  [ "$perms" = "600 root:root" ] || die "secret 文件权限异常：${perms}（期望 600 root:root）"
  log "已写入 secret 文件（600 root:root，内容哈希匹配）"
  STEPS_DONE+=("写 secrets/admin-initial（600 root:root）")
}

verify_all() {
  local probe code role old_exists old_code probe_old
  probe=$(login_probe "$ADMIN_USERNAME" "${REMOTE_WORK}/new-password")
  code=$(state_get "$probe" LOGIN_CODE)
  role=$(state_get "$probe" LOGIN_ROLE_ADMIN)
  [ "$code" = "200" ] || die "验证失败：${ADMIN_USERNAME}+本地密码登录=$code（期望 200）"
  [ "$role" = "yes" ] || die "验证失败：${ADMIN_USERNAME} 登录响应 role 不是 admin"
  log "验证通过：${ADMIN_USERNAME} 本地密码登录 200，role=admin"

  if [ "$RENAME_NEEDED" -eq 1 ] && [ -n "$RENAME_FROM" ] && [ "$RENAME_FROM" != "$ADMIN_USERNAME" ]; then
    old_exists=$(remote_sql <<< "SELECT count(*) FROM \"user\" WHERE username = '$(psql_lit "$RENAME_FROM")';")
    probe_old=$(login_probe "$RENAME_FROM" "${REMOTE_WORK}/new-password")
    old_code=$(state_get "$probe_old" LOGIN_CODE)
    log "旧用户名检查：${RENAME_FROM} 行数=${old_exists}，本地密码登录=${old_code}"
    [ "$old_code" != "200" ] || die "验证失败：旧用户名 ${RENAME_FROM} 仍可用本地密码登录"
    if [ "$old_code" = "429" ]; then
      die "旧用户名登录命中限流（429），无法完成验证；请稍后重跑"
    fi
    if [ "$old_exists" != "0" ]; then
      log "WARN: 旧用户名 ${RENAME_FROM} 仍存在（非目标账号），已确认其不能登录"
    fi
  fi

  USERS_AFTER=$(snapshot_users)
  local before_other after_other
  before_other=$(printf '%s\n' "$USERS_BEFORE" | grep -v "^${TARGET_ID}|" | sort || true)
  after_other=$(printf '%s\n' "$USERS_AFTER" | grep -v "^${TARGET_ID}|" | sort || true)
  [ "$before_other" = "$after_other" ] || die "验证失败：非目标账号发生变化（散列行不一致）"
  log "验证通过：非目标账号未变化"

  [ "$(api_health)" = "200" ] || die "验证失败：API /healthz 非 200"
}

postcheck() {
  local smoke after
  smoke=$(public_smoke)
  log "后置 smoke：https://${PUBLIC_HOST}/ 与 /healthz -> ${smoke}"
  [ "$smoke" = "200:200" ] || log "WARN: 后置 smoke 异常（${smoke}），请人工核查"
  after=$(container_snapshot)
  if [ "$after" = "$CONTAINERS_BEFORE" ]; then
    log "容器快照：无变化（无重启）"
  else
    log "WARN: 容器快照发生变化，请人工核查："
    printf '%s\n' "$after" >&2
  fi
}

print_rollback() {
  local has=0
  if [ "${#STEPS_DONE[@]}" -gt 0 ]; then has=1; fi
  if [ -n "$BACKUP_SECRET" ]; then has=1; fi
  if [ "$RENAME_DONE" -eq 1 ]; then has=1; fi
  if [ "$PASSWORD_CHANGED" -eq 1 ]; then has=1; fi
  if [ "$has" -eq 0 ]; then return 0; fi

  printf '\n[sync-admin] 已执行步骤：\n'
  local s
  if [ "${#STEPS_DONE[@]}" -gt 0 ]; then
    for s in "${STEPS_DONE[@]}"; do printf '  - %s\n' "$s"; done
  else
    printf '  - （无已完成的变更步骤）\n'
  fi
  printf '[sync-admin] 回滚命令（按需执行）：\n'
  if [ -n "$BACKUP_SECRET" ]; then
    printf "  ssh %s 'sudo -n install -m 600 -o root -g root %s %s/secrets/admin-initial'\n" \
      "$SERVER_ALIAS" "$BACKUP_SECRET" "$REMOTE_ROOT"
  fi
  if [ -n "$BACKUP_ENV" ]; then
    printf "  ssh %s 'sudo -n install -m 600 -o root -g root %s %s/.env'\n" \
      "$SERVER_ALIAS" "$BACKUP_ENV" "$REMOTE_ROOT"
  fi
  if [ -n "$WORK_DIR" ] && [ -f "${WORK_DIR}/rollback-rename.sql" ]; then
    printf "  ssh %s \"sudo -n docker exec -i %s psql -U %s -d %s -v ON_ERROR_STOP=1\" < %s/rollback-rename.sql\n" \
      "$SERVER_ALIAS" "$PG_CONTAINER" "$PG_USER" "$PG_DB" "$WORK_DIR"
  fi
  if [ -n "$WORK_DIR" ] && [ -f "${WORK_DIR}/rollback-password.sql" ]; then
    printf "  ssh %s \"sudo -n docker exec -i %s psql -U %s -d %s -v ON_ERROR_STOP=1\" < %s/rollback-password.sql\n" \
      "$SERVER_ALIAS" "$PG_CONTAINER" "$PG_USER" "$PG_DB" "$WORK_DIR"
    printf '  （密码回滚不恢复已吊销的会话/API 令牌：回滚后需重新登录）\n'
  fi
}

summary() {
  log "===== 完成 ====="
  log "账号：${ADMIN_USERNAME}（id ${TARGET_ID}，role=${TARGET_ROLE}）"
  if [ "$RENAME_NEEDED" -eq 1 ]; then
    log "重命名：${RENAME_FROM} -> ${ADMIN_USERNAME}"
  else
    log "重命名：未发生（目标已存在）"
  fi
  log "密码对齐方式：${PASSWORD_MODE}"
  log "secret 文件：${REMOTE_ROOT}/secrets/admin-initial（600 root:root，内容哈希匹配）"
  log "备份：${BACKUP_SECRET} / ${BACKUP_ENV}"
  log "验证：新凭据登录 200 + role=admin；旧用户名登录失败；非目标账号未变"
}

main() {
  parse_args "$@"
  require_tools
  load_env_file
  build_secret_content
  preflight
  inspect_state
  print_plan

  if [ "$DRY_RUN" -eq 1 ]; then
    log "dry-run：未做任何修改"
    exit 0
  fi

  prepare_work
  backup_remote
  if [ "$RENAME_NEEDED" -eq 1 ]; then
    do_rename
  fi
  align_password
  write_secret_file
  verify_all
  postcheck
  summary
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
