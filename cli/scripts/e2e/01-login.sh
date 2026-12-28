#!/usr/bin/env bash
# 01-login.sh — PKCE 浏览器腿真机模拟：curl 扮演浏览器完成 /cli/authorize 批准，
# CLI 自行换票并落凭据（文件存储，隔离 HOME）。
#
# 前置：00-setup.sh 已跑（serve 在线；$RUN_DIR/admin.env 存在）。
set -euo pipefail

RUN_DIR="${RUN_DIR:-/tmp/hive-cli-e2e}"
ORIGIN="${ORIGIN:-http://127.0.0.1:13850}"
HOME_DIR="${HOME_DIR:-$RUN_DIR/home}"
DEVICE_NAME="${DEVICE_NAME:-e2e-runner-$(date +%m%d-%H%M)}"

cd "$RUN_DIR"
mkdir -p "$HOME_DIR/logs"
set -a; . "$RUN_DIR/admin.env"; set +a

export HOME="$HOME_DIR"
export HIVE_CREDENTIAL_STORE=file
export HIVE_ORIGIN="$ORIGIN"
CLI=./bin/hive-cli

echo "== 启动 CLI 登录（后台等待浏览器批准）"
rm -f logs/login.err logs/login.out
nohup "$CLI" auth login --no-browser --timeout 90s --device-name "$DEVICE_NAME" \
  > logs/login.out 2> logs/login.err &
LOGIN_PID=$!
for i in $(seq 1 100); do grep -q 'cli/authorize' logs/login.err 2>/dev/null && break; sleep 0.2; done

AUTHORIZE_URL="$(python3 - <<'PY'
import re
text = open('logs/login.err', encoding='utf-8', errors='replace').read()
url = re.search(r'http://127\.0\.0\.1:\d+/cli/authorize\?[^\s]+', text)
print(url.group(0) if url else '')
PY
)"
[ -n "$AUTHORIZE_URL" ] || { echo "未能从 logs/login.err 解析授权链接"; exit 1; }
echo "== 模拟浏览器批准：$AUTHORIZE_URL"

python3 - "$AUTHORIZE_URL" <<'PY' > approve_request.json
import json, sys, urllib.parse
u = urllib.parse.urlparse(sys.argv[1])
q = urllib.parse.parse_qs(u.query)
print(json.dumps({
    "state": q["state"][0],
    "codeChallenge": q["code_challenge"][0],
    "method": q.get("code_challenge_method", ["S256"])[0],
    "redirectUri": q["redirect_uri"][0],
    "deviceName": q.get("device_name", [""])[0],
    "decision": "approve",
}))
PY

echo "== 浏览器腿 1/3：密码登录（会话 cookie）"
curl -sS -c cookies.txt -H 'content-type: application/json' \
  -d "{\"identifier\":\"$ADMIN_USERNAME\",\"password\":\"$ADMIN_PASSWORD\",\"loginType\":\"enterprise\"}" \
  "$ORIGIN/api/auth/login" > login_response.json
grep -q '"account"' login_response.json || { echo "登录失败：$(head -c 200 login_response.json)"; exit 1; }

echo "== 浏览器腿 2/3：批准 CLI 授权（issue 腿）"
curl -sS -b cookies.txt -H 'content-type: application/json' -d @approve_request.json \
  "$ORIGIN/api/cli/token" > approve_response.json
CODE="$(python3 -c 'import json;print(json.load(open("approve_response.json")).get("code") or "")')"
REDIRECT="$(python3 -c 'import json;print(json.load(open("approve_response.json")).get("redirectUri") or "")')"
STATE="$(python3 -c 'import json;print(json.load(open("approve_request.json"))["state"])')"
[ -n "$CODE" ] && [ -n "$REDIRECT" ] || { echo "批准失败：$(head -c 200 approve_response.json)"; exit 1; }

echo "== 浏览器腿 3/3：回环回调（CLI 收到 code 后自行换票）"
curl -sS "$REDIRECT?code=$CODE&state=$STATE" -o callback.html -w 'callback HTTP %{http_code}\n'

for i in $(seq 1 60); do kill -0 "$LOGIN_PID" 2>/dev/null || break; sleep 0.5; done
kill -0 "$LOGIN_PID" 2>/dev/null && { echo "CLI 登录未在时限内结束"; exit 1; }

tail -2 logs/login.err
ls -l "$HOME_DIR/.hive/credentials.json" && echo "== 登录完成（凭据 0600）"
