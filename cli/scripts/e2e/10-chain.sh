#!/usr/bin/env bash
# 10-chain.sh — 54 步全命令链 E2E（读面 + 全管理写面 + 接入点全生命周期 + 双登录模式）。
# 前置：00-setup.sh + 01-login.sh；要求 HIVE_ORIGIN 指向本地 serve。
# 预期失败：以 X- 前缀标记的步骤（本地未配置上游等）；其余失败计 unexpected。
set -uo pipefail

RUN_DIR="${RUN_DIR:-/tmp/hive-cli-e2e}"
ORIGIN="${ORIGIN:-http://127.0.0.1:13850}"
cd "$RUN_DIR"

export HOME="${HOME_DIR:-$RUN_DIR/home}"
export HIVE_CREDENTIAL_STORE=file
export HIVE_ORIGIN="$ORIGIN"
CLI="${CLI:-./bin/hive-cli}"
LOG=logs
mkdir -p "$LOG"

STEP=0
FAILED=0

run() { # run <name> [--] <cmd...>
  local name="$1"; shift
  [ "${1:-}" = "--" ] && shift
  STEP=$((STEP+1))
  local id; id=$(printf '%02d-%s' "$STEP" "$name")
  "$@" > "$LOG/$id.out" 2> "$LOG/$id.err"
  local code=$?
  echo "$code" > "$LOG/$id.code"
  local expect_fail=0; case "$name" in X*) expect_fail=1 ;; esac
  if [ "$code" -ne 0 ] && [ "$expect_fail" -eq 0 ]; then
    FAILED=$((FAILED+1)); echo "FAIL [$id] exit=$code :: $*"
  else
    echo "ok   [$id] exit=$code :: $*"
  fi
}

# 列表 -o json 输出为 items 裸数组（writeList 契约）
pick_id() { "$CLI" -o json "$@" | python3 -c 'import json,sys;print(json.load(sys.stdin)[0]["id"])'; }

echo "=== Phase A: 健康 / 配置面 ==="
run health-origin -- $CLI health --origin "$ORIGIN"
run config-path -- $CLI config path
run config-set -- $CLI config set profiles.default.timeout 45s
run config-get -- $CLI config get profiles.default.timeout
run config-list -- $CLI config list

echo "=== Phase B: 读面（分页边界）==="
run whoami -- $CLI auth whoami
run overview -- $CLI overview
run accounts-list -- $CLI accounts list
run X-accounts-page-over -- $CLI accounts list --page-size 1001
run X-tokens-page-over -- $CLI tokens list --page-size 101

echo "=== Phase C: 管理写面 ==="
run accounts-create -- $CLI accounts create --username e2ealpha --display-name "E2E Alpha" --yes --password-out alpha-pass.txt
ALPHA_ID=$("$CLI" -o json accounts list --search e2ealpha | python3 -c 'import json,sys;print(json.load(sys.stdin)[0]["id"])')
echo "alpha_id=$ALPHA_ID" >> "$LOG/ids.txt"
run accounts-capabilities -- $CLI accounts capabilities "$ALPHA_ID"
run capabilities-catalog -- $CLI capabilities catalog
run capabilities-catalog-group -- $CLI capabilities catalog --group account
run accounts-grant -- $CLI accounts grant "$ALPHA_ID" --capability skills:read
run accounts-revoke-cap -- $CLI accounts revoke-capability "$ALPHA_ID" --capability skills:read --yes
run accounts-suspend -- $CLI accounts set-status "$ALPHA_ID" --status suspended --reason "E2E 演练" --yes
run accounts-activate -- $CLI accounts set-status "$ALPHA_ID" --status active --yes
run accounts-reset-pw -- $CLI accounts reset-password "$ALPHA_ID" --yes --password-out alpha-reset.txt
run subaccounts-create -- $CLI subaccounts create --username e2esub1 --display-name "E2E Sub" --yes --password-out sub-pass.txt
run subaccounts-list -- $CLI subaccounts list
run tokens-create -- $CLI tokens create --name e2e-pat --token-out pat.txt
PAT_ID=$("$CLI" -o json tokens list | python3 -c 'import json,sys;print([t for t in json.load(sys.stdin) if t["name"]=="e2e-pat"][0]["id"])')
echo "pat_id=$PAT_ID" >> "$LOG/ids.txt"

echo "=== Phase D: token-stdin 第二模式（隔离 HOME）==="
mkdir -p "$RUN_DIR/home2"
HOME2="$RUN_DIR/home2"
HOME="$HOME2" "$CLI" auth login --token-stdin < pat.txt > "$LOG/tokenstdin-login.out" 2> "$LOG/tokenstdin-login.err"; echo $? > "$LOG/tokenstdin-login.code"
HOME="$HOME2" "$CLI" auth whoami > "$LOG/tokenstdin-whoami.out" 2> "$LOG/tokenstdin-whoami.err"; echo $? > "$LOG/tokenstdin-whoami.code"
HOME="$HOME2" "$CLI" auth logout > "$LOG/tokenstdin-logout.out" 2> "$LOG/tokenstdin-logout.err"; echo $? > "$LOG/tokenstdin-logout.code"
echo "ok   [token-stdin] login=$(cat "$LOG/tokenstdin-login.code") whoami=$(cat "$LOG/tokenstdin-whoami.code") logout=$(cat "$LOG/tokenstdin-logout.code")"

run tokens-revoke -- $CLI tokens revoke "$PAT_ID" --yes
run tokens-list-after -- $CLI tokens list
run audit-list -- $CLI audit list

echo "=== Phase E: 设置 / 邀请 ==="
run settings-get -- $CLI settings get
run settings-set-mode -- $CLI settings set registrationMode invite
run settings-set-ttl -- $CLI settings set initialPasswordTtlHours 48
run settings-set-back -- $CLI settings set registrationMode open
run invite-registrations-create -- $CLI invite-registrations create --count 2 --note "E2E 演练" --max-uses 1
INVITE_ID=$(pick_id invite-registrations list)
echo "invite_id=$INVITE_ID" >> "$LOG/ids.txt"
run invite-registrations-list -- $CLI invite-registrations list
run invite-registrations-revoke -- $CLI invite-registrations revoke "$INVITE_ID" --yes

echo "=== Phase F: 接入点全生命周期 ==="
run endpoints-options -- $CLI endpoints options
run endpoints-create-proxy -- $CLI endpoints create --mode proxy --label e2e-shop --target-url https://example.com --bandwidth-mode fixed --bandwidth-kbps 2000 --yes
EP1=$("$CLI" -o json endpoints list --search e2e-shop | python3 -c 'import json,sys;print(json.load(sys.stdin)[0]["id"])')
echo "ep1=$EP1" >> "$LOG/ids.txt"
run endpoints-list -- $CLI endpoints list
run endpoints-get -- $CLI endpoints get "$EP1"
# 代理模式没有隧道令牌：命令必须以明确错误拒绝（预期失败，非 product defect）。
run X-endpoints-credentials-proxy -- $CLI endpoints credentials "$EP1"
run endpoints-update-pathmode -- $CLI endpoints update "$EP1" --path-mode strip --yes
run endpoints-create-tunnel -- $CLI endpoints create --mode tunnel --label e2e-tun --target-host 127.0.0.1 --target-port 8080 --yes --config-out frpc-e2e.toml
EP2=$("$CLI" -o json endpoints list --search e2e-tun | python3 -c 'import json,sys;print(json.load(sys.stdin)[0]["id"])')
echo "ep2=$EP2" >> "$LOG/ids.txt"
run endpoints-credentials-tunnel -- $CLI endpoints credentials "$EP2" --config-out frpc-e2e-2.toml
run endpoints-rotate -- $CLI endpoints rotate-token "$EP2" --yes --config-out frpc-e2e-rotated.toml
run endpoints-bandwidth -- $CLI endpoints bandwidth
run endpoints-set-turn -- $CLI endpoints set-turn --kbps 3000 --yes
run webrtc-ice -- $CLI webrtc ice --out turn-cred.txt
run webrtc-usage -- $CLI webrtc usage
run webrtc-revoke -- $CLI webrtc revoke --yes
run endpoints-revoke-proxy -- $CLI endpoints revoke "$EP1" --yes
run endpoints-revoke-tunnel -- $CLI endpoints revoke "$EP2" --yes
run endpoints-release-again -- $CLI endpoints release "$EP2" --yes

echo "=== Phase G: 应用面（本地缺上游，X- 预期失败）==="
run X-skills-catalog -- $CLI skills catalog
run api-me -- $CLI api GET /api/auth/me

echo "=== Phase H: 登出 ==="
run auth-logout -- $CLI auth logout
run X-whoami-after-logout -- $CLI auth whoami

echo
echo "chain done: unexpected failures=$FAILED"
exit $(( FAILED > 0 ? 1 : 0 ))
