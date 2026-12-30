# Tasks: rename-accounts-host

## S. 规格契约

- [ ] S1 13 个 capability 的 delta MODIFIED（account-realms/console-ux/webauthn/oidc-provider/oidc-admin-ui/hive-cli/hive-env/email-identity/password-reset/customer-management/chat-app/token-api/auth-worker）逐条替换 `accounts.fde2e.com`→`account.fde2e.com`
- [ ] S2 `account-realms` 增加旧域 `accounts.fde2e.com` 302 → `account.fde2e.com` 且不服务登录/API/OIDC/会话的 Requirement/Scenario
- [ ] S3 `openspec validate rename-accounts-host --strict`（warning 与基线 parity），不引入新的 >500 字 WARNING

## C. 核心（server / cli / scripts / 迁移）

- [ ] C1 server 默认值：`config.go` `OIDC_ISSUER` 默认 `https://account.fde2e.com`（RP 派生随之改）；`config_test.go` 默认 RPID/RPOrigins 与 alpha 覆盖改 `account.fde2e.com`/`alpha-account.fde2e.com`
- [ ] C2 server HTTP 文案：`middleware.go`/`models_ws.go`/`tokenapi_members.go`/`tokenapi_ws.go`/`auth_webauthn.go`/`chat_auth.go` 登录域改 `account.fde2e.com`；`tokenapi_members_test.go` 断言同步；`session.go` 注释
- [ ] C3 迁移 0043：`newIssuer` 字面量与文案改 `https://account.fde2e.com`（不新增迁移文件，不改 reason 常量）
- [ ] C4 CLI：`DefaultAccountsOrigin` 改 `https://account.fde2e.com`；`config.go`/`auth.go` 帮助文案与 `cli/README.md`；`config_cmd_test.go` 断言
- [ ] C5 脚本：`scripts/hive-login.sh` 默认值与注释、`scripts/hive-login.test.mjs`（默认 + `alpha-account.fde2e.com`）、`scripts/hive-env-check` 默认值与校验文案
- [ ] C6 测试：`cd server && go test ./internal/config ./internal/httpapi`（隔离库）与 `cd cli && go test ./...` 相关包通过

## D. 部署（nginx / compose / env / 运维脚本）

- [ ] D1 主 vhost：`deploy/hive/nginx/accounts.fde2e.com.conf` 重命名为 `account.fde2e.com.conf`，全部 `server_name`/issuer/注释改 `account.fde2e.com`
- [ ] D2 旧域 vhost：`deploy/hive/nginx/accounts.fde2e.com.conf` 仅 80/443 `return 302 https://account.fde2e.com$request_uri;`（不代理、不写 cookie）
- [ ] D3 `hive.fde2e.com.conf` 未登录 302 目标改 `https://account.fde2e.com/?redirectTo=…`，注释同步
- [ ] D4 `nginx-config.test.mjs` 更新主 vhost 断言并新增旧域 302 断言（路径/查询保留、无 proxy_pass/API 端点）；`node --test deploy/hive/nginx/nginx-config.test.mjs` 通过
- [ ] D5 `deploy-go.sh`：tar 含两份 vhost；安装主 vhost 与旧域重定向（旧 `accounts.fde2e.com.conf` 若为旧主 vhost 也覆盖成重定向）；smoke 断言 account 200 且旧域 302 到 account
- [ ] D6 `docker-compose.go.yml` 默认值、`env.example`、`sync-admin.sh`（`ACCOUNTS_HOST`/`ACCOUNTS_ORIGIN`/注释）、`deploy/hive/README.md` 全量主机名更新（含 smoke 命令）

## W. Web

- [ ] W1 `apps/web/src/lib/entry.ts`：`ACCOUNTS_DEFAULT_ORIGIN = "https://account.fde2e.com"`；`resolveEntry` 首段 `account`/`alpha-account`/`local-account` → accounts，旧 `accounts`/`*-accounts` 兜底仍 → accounts；注释更新
- [ ] W2 `app-sidebar.tsx` 主机名标签 `account.fde2e.com`；`router.tsx`/`nav-items.ts` 注释同步
- [ ] W3 测试：`entry.test.ts`（account/alpha-account、旧域兜底、默认 origin）、`external-redirect.test.tsx`、`guards.test.tsx` 期望 URL 更新
- [ ] W4 `pnpm --filter @fde2e-hive/web test`（相关文件）、`typecheck`、`build` 通过

## X. 文档与设计

- [x] X1 `docs/identity/hive-oidc.md`、`docs/identity/hive-oidc-conformance.md` 主机名更新（issuer、端点表、示例、env 表）
- [x] X2 `design/accounts-domains/accounts-portal/{README.md,portal.html}`、`design/accounts-domains/admin-console/{README.md,console.html,src/actions.js,src/dialogs.js,src/pages-system.js}` 主机名更新（保持 console.html 与 src 一致）

## V. 验证、复核与收尾

- [ ] V1 全仓 grep：非历史归档与脚本测试外不再有活跃 `accounts.fde2e.com` 主域名引用（旧域仅 302 vhost/测试/说明）
- [ ] V2 独立子代理复核（core/deploy/web/docs diff + 漏改扫描），P0/P1 清零
- [ ] V3 PR 合并 main，归档 change，fde2e 主仓指针更新
- [ ] V4 部署前本地 env 主机值切换（ACCOUNTS_ORIGIN/HIVE_ORIGIN/BETTER_AUTH_URL/OIDC_ISSUER/BETTER_AUTH_ALLOWED_HOSTS/WEB_ORIGINS/WEBAUTHN_RP_*；不入库、不打印密钥）；部署后公网断言见 deploy/hive/README.md
