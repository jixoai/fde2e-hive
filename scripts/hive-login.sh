#!/usr/bin/env bash
# scripts/hive-login.sh — show how to log in to the Hive admin console.
#
# Never prints the password: it only reports the username, the env file that
# holds the credential, and the key name to look up locally.
#
# Usage (repo root):
#   pnpm hive:login [--env-file PATH]
set -euo pipefail
umask 077

REPO_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
ENV_FILE=""

while [ $# -gt 0 ]; do
  case "$1" in
    --env-file)
      [ $# -ge 2 ] || { echo "hive-login: --env-file needs a path" >&2; exit 2; }
      ENV_FILE=$2
      shift 2
      ;;
    --env-file=*)
      ENV_FILE=${1#--env-file=}
      shift
      ;;
    -h|--help)
      sed -n '2,11p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      echo "hive-login: unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

resolve_env_file() {
  if [ -n "$ENV_FILE" ]; then
    printf '%s\n' "$ENV_FILE"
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

read_env_value() {
  local key=$1 line value
  line=$(grep -E "^[[:space:]]*${key}=" "$ENV_FILE" | tail -n 1 || true)
  [ -n "$line" ] || return 1
  value=${line#*=}
  value=${value%$'\r'}
  case "$value" in
    \"*\") value=${value#\"}; value=${value%\"} ;;
    \'*\') value=${value#\'}; value=${value%\'} ;;
  esac
  printf '%s' "$value"
}

ENV_FILE=$(resolve_env_file)
if [ ! -f "$ENV_FILE" ]; then
  echo "hive-login: env file not found: ${ENV_FILE}" >&2
  echo "           set HIVE_ENV_FILE or run: bash deploy/hive/deploy-go.sh --skip-web" >&2
  exit 1
fi

USERNAME=$(read_env_value HIVE_ADMIN_USERNAME || read_env_value ADMIN_USERNAME || true)
if [ -z "${USERNAME:-}" ]; then
  echo "hive-login: HIVE_ADMIN_USERNAME is not set in ${ENV_FILE}" >&2
  echo "           add the HIVE_ADMIN_* keys (see deploy/hive/env.example)" >&2
  exit 1
fi

if read_env_value HIVE_ADMIN_PASSWORD >/dev/null 2>&1; then
  PASSWORD_KEY=HIVE_ADMIN_PASSWORD
elif read_env_value ADMIN_PASSWORD >/dev/null 2>&1; then
  PASSWORD_KEY=ADMIN_PASSWORD
else
  echo "hive-login: no HIVE_ADMIN_PASSWORD (or legacy ADMIN_PASSWORD) in ${ENV_FILE}" >&2
  exit 1
fi

ORIGIN=${HIVE_LOGIN_URL:-$(read_env_value BETTER_AUTH_URL || true)}
[ -n "${ORIGIN:-}" ] || ORIGIN=https://hive.fde2e.com
ORIGIN=${ORIGIN%/}

DISPLAY_NAME=$(read_env_value HIVE_ADMIN_DISPLAY_NAME || read_env_value ADMIN_DISPLAY_NAME || true)

echo "Hive 管理员登录"
echo "  登录地址: ${ORIGIN}/login"
echo "  用户名:   ${USERNAME}"
if [ -n "${DISPLAY_NAME:-}" ]; then
  echo "  显示名:   ${DISPLAY_NAME}"
fi
echo "  密码:     见 ${ENV_FILE} 的 ${PASSWORD_KEY}（脚本不打印值）"
echo
echo "  同步/重置凭据: bash deploy/hive/deploy-go.sh   # 部署时幂等执行 hive admin set-password"
echo "  校验 env:     pnpm hive:env-check"
echo
echo "  提示：首次部署后如无法登录，先运行 pnpm hive:env-check；"
echo "        管理员凭据以 ${ENV_FILE} 为唯一来源，服务器 .env 由部署脚本生成。"
