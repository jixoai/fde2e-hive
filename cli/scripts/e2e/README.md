# CLI 本地全链 E2E（phase 2 / P7）

一次性 PG + 真 `hive serve` + 临时 HOME（文件凭据），驱动 **全部** CLI 命令族，
含 PKCE 浏览器腿真机模拟与 `--token-stdin` 双模式。

## 环境要求

- Docker（本仓 dev PG：`docker compose -f docker-compose.dev.yml up -d db`，127.0.0.1:15432）
- Go 工具链；`python3`、`curl`、`jq` 非必需（脚本用 python3）
- 端口：13850（serve），可用 `PORT=` 覆盖（脚本内统一用 `$ORIGIN`）

## 一键流程

```bash
cd cli/scripts/e2e
./00-setup.sh          # 建二进制/重建 DB/迁移/bootstrap admin/起 serve（幂等，会先杀旧 serve）
./01-login.sh          # PKCE 浏览器腿模拟：登录 → 打印授权链接 → curl 批准 → 回环回调
./10-chain.sh          # 54 步命令链（写操作齐全，结尾 logout）
# 清理：kill $(cat ${RUN_DIR:-/tmp/hive-cli-e2e}/serve.pid)
```

- `RUN_DIR`（默认 `/tmp/hive-cli-e2e`）：二进制、日志（`logs/step-*.{out,err,code}`）、
  `admin.env`（0600，临时 admin 凭据）、`serve.env`、`serve.pid` 都落在那里。
- `ORIGIN`（默认 `http://127.0.0.1:13850`）、`DB_URL`（默认 `hive_cli_e2e`）可覆盖。

## 已知预期失败（软步骤，X- 前缀）

- `skills *` / `bugsink *`：本地 serve 未配置上游（`SKILLS_*` / `BUGSINK_*`），
  期望 `E_APP_NOT_CONFIGURED` 503 —— 这是设计内的「未接入」错误映射，属断言对象。
- `X-endpoints-credentials-proxy`：代理模式接入点没有隧道令牌，`endpoints credentials`
  必须以明确错误拒绝（只有 tunnel 接入点有 frpc 配置）。
- `X-whoami-anon`：**干净** RUN_DIR 下未登录断言；复用旧凭据时会通过（环境差异，非缺陷）。

## 第一轮缺陷已修复（change `hive-cli-admin-ops`）

2026-11-14 第一轮实测的 3 处缺陷已随 change `hive-cli-admin-ops` 修复：

1. `endpoints set-turn` 已提升为扁平命令（不再挂在 `endpoints bandwidth` 下）；
2. invite-registrations/settings 接受「admin 角色的 CLI 令牌」（`issued_via=cli`；自服务 PAT 仍拒绝）；
3. `tokens list` 的 stderr 只输出契约实际存在的 `total=`（不再伪造 `page=0 pageSize=0`）。

## 脚本细节

- `01-login.sh` 用 curl 扮演浏览器：`POST /api/auth/login`（拿会话 cookie）→
  `POST /api/cli/token` 批准腿（state/codeChallenge/redirectUri/decision=approve）→
  `GET <redirectUri>?code&state` 命中 CLI 回环回调；CLI 自行完成换票。
- 每个命令的输出/错误/退出码在 `$RUN_DIR/logs/step-NN-*.{out,err,code}`，报告与排障以此为准。
