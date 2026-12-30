# Proposal: rename-accounts-host

## Why

统一登录中心/用户端的主机名定为 `accounts.fde2e.com`（复数）与产品语义不符：这里承载的是「用户中心/我的账号」而非「多账户管理」（Owner 2026-12-30 裁决改为单数 `account.fde2e.com`）。当前尚未部署（生产仍为 `go-202612292225`、schema 39，0040–0046 未应用；`*.fde2e.com` 泛解析与泛证书已覆盖 `account.fde2e.com`），没有线上 issuer、token、cookie、DNS 或证书需要迁移，Alpha 零兼容窗口内一次性改正是成本最低的时机。

Owner 同时要求保留旧主机名作为入口别名：`accounts.fde2e.com` → 302 → `account.fde2e.com`（保留路径与查询串），避免旧链接/旧文档失效，但旧主机不服务登录、API、OIDC 与会话。

## What Changes

1. **主域名 `account.fde2e.com`**：统一登录中心与用户端、OIDC issuer、Passkey RP、`/cli/authorize` 与 `POST /api/cli/token` 的主机名一律改为 `account.fde2e.com`（原 `accounts.fde2e.com`）。
   - Web 入口判定：`account.fde2e.com` 与 `*-account.fde2e.com`（如 `alpha-account.fde2e.com`）走用户端入口；旧 `accounts.*` / `*-accounts.*` 若未经边缘重定向仍按用户端渲染（兜底）。默认 origin 常量改为 `https://account.fde2e.com`；侧栏主机名标签显示 `account.fde2e.com`。
   - 后端默认值/文案与 CLI：`OIDC_ISSUER`、`HIVE_ORIGIN` 并列的 accounts 侧默认 origin（`ACCOUNTS_ORIGIN`）、Passkey RP 默认派生（RPID=`account.fde2e.com`、RPOrigins=`https://account.fde2e.com`）、错误文案中的登录域、CLI `DefaultAccountsOrigin` 与命令帮助、`hive auth login` 授权页说明、`scripts/hive-login.sh`/`hive-env-check` 默认值与提示。
   - 迁移 0043（本 change 引入、未上生产）：issuer 迁移审计的 `newIssuer` 字面量改为 `https://account.fde2e.com`（Alpha 零兼容，不保留第二 issuer，不新增迁移文件）。
2. **旧域 302 重定向**：新增旧域 vhost（`deploy/hive/nginx/accounts.fde2e.com.conf`）对 80/443 全部路径 `return 302 https://account.fde2e.com$request_uri;`（含 `/api/*`、`/.well-known/*`、`/oauth/*` 与页面）；不代理、不写 cookie、不暴露任何会话/OIDC 端点。主 vhost 文件重命名为 `deploy/hive/nginx/account.fde2e.com.conf`（`server_name account.fde2e.com;`）。
3. **hive 管理端跳转**：`hive.fde2e.com` 未登录页面 302 目标、`?redirectTo=` 由 `https://accounts.fde2e.com/?redirectTo=…` 改为 `https://account.fde2e.com/?redirectTo=…`；旧 `/.well-known/*` 的 410 注释同步。
4. **部署与运维**：`deploy/hive/docker-compose.go.yml` 默认值、`deploy/hive/env.example`、`deploy/hive/sync-admin.sh` 默认 `ACCOUNTS_HOST=account.fde2e.com`、`deploy/hive/deploy-go.sh`（投递/安装两份 vhost、清理/保留 legacy 重定向、smoke 断言 `https://account.fde2e.com/` 200 与 `https://accounts.fde2e.com/` 302→`account.fde2e.com`）、`deploy/hive/README.md` 与 `docs/identity/hive-oidc*.md`、`cli/README.md`。
5. **规格与文档**：`openspec/specs/` 中 13 个 capability 的主机名全部更新（delta MODIFIED），`account-realms` 增加「旧域 `accounts.fde2e.com` 302 到 `account.fde2e.com`、不服务端点」条款；`design/accounts-domains/` 原型与 README 同步。
6. **测试**：`entry.test.ts`（`account`/`alpha-account` 与旧域兜底、默认 origin）、`external-redirect`/`guards` 期望 URL、`config_test.go`（WebAuthN 默认 RP 与 alpha 覆盖）、`tokenapi_members_test.go` 文案断言、`scripts/hive-login.test.mjs`（默认与 alpha origin）、`nginx-config.test.mjs`（新主 vhost 断言 + 旧域 302 断言）。

## Capabilities

### Modified Capabilities
- `account-realms`: 统一登录中心与用户端主机 `account.fde2e.com`；旧域 `accounts.fde2e.com` 302 到 `account.fde2e.com` 且不服务登录/API/OIDC/会话。
- `console-ux`: 双入口 Host 说明与常量改 `account.fde2e.com`。
- `webauthn`: Passkey 宿主与 RP 默认派生改 `account.fde2e.com`。
- `oidc-provider`: issuer `https://account.fde2e.com` 与协议端点/客户端说明同步。
- `oidc-admin-ui`: issuer 说明与「关联的应用」宿主文案同步。
- `hive-cli`: CLI accounts origin 默认 `https://account.fde2e.com`。
- `hive-env`: 登录 URL 默认指向 `account.fde2e.com`。
- `email-identity`: 登录/验证码宿主改 `account.fde2e.com`。
- `password-reset`: 找回宿主改 `account.fde2e.com`。
- `customer-management`: 外部注册宿主改 `account.fde2e.com`。
- `chat-app`: Chat OIDC issuer 改 `https://account.fde2e.com`。
- `token-api`: 改密提示宿主改 `account.fde2e.com`。
- `auth-worker`: 登录中心宿主改 `account.fde2e.com`。

## Impact

- 后端：`server/internal/config/config.go`（默认 issuer）、`server/internal/httpapi/*` 文案与测试、`server/db/migrations/0043_oidc_sessions_invites_webauthn.sql`（审计 meta 字面量）、`server/internal/session/session.go` 注释。
- CLI：`cli/internal/config/config.go`、`cli/internal/cmd/{config,auth}.go`、测试与 `cli/README.md`。
- 前端：`apps/web/src/lib/entry.ts`、`app-sidebar.tsx`、测试与注释。
- 部署：`deploy/hive/nginx/{account,accounts,hive}.fde2e.com.conf` 与 `nginx-config.test.mjs`、`deploy-go.sh`、`docker-compose.go.yml`、`env.example`、`sync-admin.sh`、`README.md`；`scripts/hive-login.{sh,test.mjs}`、`scripts/hive-env-check`。
- 文档/设计：`docs/identity/hive-oidc*.md`、`design/accounts-domains/*`。
- 规格：上述 13 个 capability 的 delta MODIFIED。
- 本地运行 env（`../../fde2e-hive-v0/.env`，不入库）在部署时同步改主机值（不在本 change 提交入库）。

## Non-Goals

- 不重命名内部标识符与配置键名：`Entry="accounts"`、`sessions.audience='accounts'`、env 键 `ACCOUNTS_ORIGIN`/`HIVE_ACCOUNTS_ORIGIN`/`VITE_ACCOUNTS_ORIGIN`、常量名 `ACCOUNTS_DEFAULT_ORIGIN`、`accounts` 路由组与能力名保持不变（本次只改对外主机名）。
- 不做旧域到新域的双 issuer/双 cookie 兼容层；旧域只做边缘 302，不服务任何端点。
- 不改写历史归档（`openspec/changes/archive/` 既有 change 文本保留历史记录）。
- 不在此 change 部署上线（部署另行执行）。
