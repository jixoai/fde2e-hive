# Tasks: rename-accounts-host

## S. 规格契约

- [x] S1 13 个 capability 的 delta MODIFIED（account-realms/console-ux/webauthn/oidc-provider/oidc-admin-ui/hive-cli/hive-env/email-identity/password-reset/customer-management/chat-app/token-api/auth-worker）逐条替换 `accounts.fde2e.com`→`account.fde2e.com`
- [x] S2 `account-realms` 增加旧域 `accounts.fde2e.com` 302 → `account.fde2e.com` 且不服务登录/API/OIDC/会话的 Requirement/Scenario
- [x] S3 `openspec validate rename-accounts-host --strict`（warning 与基线 parity），不引入新的 >500 字 WARNING

## C. 核心（server / cli / scripts / 迁移）

- [x] C1 server 默认值：`config.go` `OIDC_ISSUER` 默认 `https://account.fde2e.com`（RP 派生随之改）；`config_test.go` 默认 RPID/RPOrigins 与 alpha 覆盖改 `account.fde2e.com`/`alpha-account.fde2e.com`
- [x] C2 server HTTP 文案：`middleware.go`/`models_ws.go`/`tokenapi_members.go`/`tokenapi_ws.go`/`auth_webauthn.go`/`chat_auth.go` 登录域改 `account.fde2e.com`；`tokenapi_members_test.go` 断言同步；`session.go` 注释
- [x] C3 迁移 0043：`newIssuer` 字面量与文案改 `https://account.fde2e.com`（不新增迁移文件，不改 reason 常量）
- [x] C4 CLI：`DefaultAccountsOrigin` 改 `https://account.fde2e.com`；`config.go`/`auth.go` 帮助文案与 `cli/README.md`；`config_cmd_test.go` 断言
- [x] C5 脚本：`scripts/hive-login.sh` 默认值与注释、`scripts/hive-login.test.mjs`（默认 + `alpha-account.fde2e.com`）、`scripts/hive-env-check` 默认值与校验文案
- [x] C6 测试：`cd server && go test ./internal/config ./internal/httpapi`（隔离库）与 `cd cli && go test ./...` 相关包通过

## D. 部署（nginx / compose / env / 运维脚本）

- [x] D1 主 vhost：`deploy/hive/nginx/accounts.fde2e.com.conf` 重命名为 `account.fde2e.com.conf`，全部 `server_name`/issuer/注释改 `account.fde2e.com`
- [x] D2 旧域 vhost：`deploy/hive/nginx/accounts.fde2e.com.conf` 仅 80/443 `return 302 https://account.fde2e.com$request_uri;`（不代理、不写 cookie）
- [x] D3 `hive.fde2e.com.conf` 未登录 302 目标改 `https://account.fde2e.com/?redirectTo=…`，注释同步
- [x] D4 `nginx-config.test.mjs` 更新主 vhost 断言并新增旧域 302 断言（路径/查询保留、无 proxy_pass/API 端点）；`node --test deploy/hive/nginx/nginx-config.test.mjs` 通过
- [x] D5 `deploy-go.sh`：tar 含两份 vhost；安装主 vhost 与旧域重定向（旧 `accounts.fde2e.com.conf` 若为旧主 vhost 也覆盖成重定向）；smoke 断言 account 200 且旧域 302 到 account
- [x] D6 `docker-compose.go.yml` 默认值、`env.example`、`sync-admin.sh`（`ACCOUNTS_HOST`/`ACCOUNTS_ORIGIN`/注释）、`deploy/hive/README.md` 全量主机名更新（含 smoke 命令）

## W. Web

- [x] W1 `apps/web/src/lib/entry.ts`：`ACCOUNTS_DEFAULT_ORIGIN = "https://account.fde2e.com"`；`resolveEntry` 首段 `account`/`alpha-account`/`local-account` → accounts，旧 `accounts`/`*-accounts` 兜底仍 → accounts；注释更新
- [x] W2 `app-sidebar.tsx` 主机名标签 `account.fde2e.com`；`router.tsx`/`nav-items.ts` 注释同步
- [x] W3 测试：`entry.test.ts`（account/alpha-account、旧域兜底、默认 origin）、`external-redirect.test.tsx`、`guards.test.tsx` 期望 URL 更新
- [x] W4 `pnpm --filter @fde2e-hive/web test`（相关文件）、`typecheck`、`build` 通过

## X. 文档与设计

- [x] X1 `docs/identity/hive-oidc.md`、`docs/identity/hive-oidc-conformance.md` 主机名更新（issuer、端点表、示例、env 表）
- [x] X2 `design/accounts-domains/accounts-portal/{README.md,portal.html}`、`design/accounts-domains/admin-console/{README.md,console.html,src/actions.js,src/dialogs.js,src/pages-system.js}` 主机名更新（保持 console.html 与 src 一致）

## V. 验证、复核与收尾

- [x] V1 全仓 grep：非历史归档与脚本测试外不再有活跃 `accounts.fde2e.com` 主域名引用（旧域仅 302 vhost/测试/说明）
- [x] V2 独立子代理复核（round1 NO-MERGE：P1 deploy-go vhost 回滚改成按改动集 + P2 legacy RP 拒绝/alpha RP 用例/nginx 双块断言/issuer 字面锁 → 修复 25d1e4b；round2 delta 复核 MERGE，P0/P1=0）
- [ ] V3 PR 合并 main，归档 change，fde2e 主仓指针更新
- [ ] V4 部署前本地 env 主机值切换（ACCOUNTS_ORIGIN/HIVE_ORIGIN/BETTER_AUTH_URL/OIDC_ISSUER/BETTER_AUTH_ALLOWED_HOSTS/WEB_ORIGINS/WEBAUTHN_RP_*；不入库、不打印密钥）；部署后公网断言见 deploy/hive/README.md

## 归档记录（2026-12-30）

- 最终 HEAD `25d1e4b`（rename 修复）+ 归档提交；基线 `0de98f2`。
- 复核：round1 `hive-account-host-review`（`d097586`）**NO-MERGE**：P1 `deploy-go.sh` vhost 回滚不区分改动集（nginx -t 失败可能删未改 live vhost 或用陈旧 `.pre-deploy` 复活旧 accounts 主 vhost）；P2 legacy `accounts.fde2e.com` 仍可作显式 WebAuthN RP；P2 alpha RP 覆盖用例 origin 不合法且未过 ValidateForServe；P2 nginx 主 conf 断言不拦半改；P2 OIDC issuer 默认与 0043 `newIssuer` 缺字面锁。修复 `25d1e4b`：CHANGED_VHOSTS 只记录本轮改动、回滚只遍历改动集；validateWebAuthNOrigins 拒绝 legacy accounts RP（RPID 与 origin，边界安全）；alpha 用例改 `alpha-account.fde2e.com` 并断言 ValidateForServe；nginx 主 conf 断言 80/443 双块恰 2 次且无 active 旧 host；TestLoadDefaults 与迁移测试直断 issuer/newIssuer 字面量。round2 delta 复核（`25d1e4b`）**MERGE**：P1 与 4 P2 均 FIXED 且非恒真（含 mutation 验证），无新 P0/P1；仅留非阻塞注记（origin legacy-host 检查大小写不敏感，与既有 hive 检查同源）。
- 归档校验：`openspec validate --specs` 48/48 passed、22 warnings（与归档前基线逐 spec 同数：added 1、modified 25）；`openspec validate rename-accounts-host --strict` 通过（0 issues）。旧 `accounts.fde2e.com` 字面量在基线 spec 中仅存于新增的「旧登录域 302 重定向」Requirement 与场景（合法 legacy 语义）。
- 门禁：nginx-config 9/9、hive-login 4/4、bash -n 全脚本 OK；server internal/config + internal/httpapi（隔离库 hive_acct_rename）ok；spec check OK；cli tests + gen --check OK；web 89 文件/886 tests、typecheck、build 全绿。
- 未验证：真实服务器 nginx -t/reload 与公网 smoke（部署时验证）；本地 env 主机值切换（V4，部署前执行）。
