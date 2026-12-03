# Proposal: feat-hive-oidc-admin-ui

## Why

Hive 已上线标准 OIDC Provider，`admin-oauth-client-*` API 与 `hive oauth clients ...` CLI
已可用，但管理面只有 API/CLI：

- 管理员无法在控制台查看、注册、停用应用或轮换 secret；
- 普通账号无法查看「哪些应用正在使用我的 Hive 账号」，也无法在账户中心撤销授权；
- 随着 Echo 及更多应用接入，靠命令行管理会成为交付与支持瓶颈。

本 change 补齐 OIDC 的应用管理 UI 与普通账号的已授权应用管理，并把新增的
「列出我的授权」纳入 API/CLI 平价。

## What Changes

- 管理面 `/oauth-clients`：
  - 应用列表（搜索/类型/状态筛选/分页、五态）；
  - 注册向导（public/confidential、回调、scopes、PKCE）；
  - 详情抽屉（停用、轮换 secret、一次性 secret 展示、复制 CLI 命令）。
- 账户中心「已授权应用」：
  - 新增 `GET /api/oauth/consents`（当前账号的 active consents）；
  - 列表展示应用、scopes、授权时间；撤销复用现有 DELETE；
  - CLI 新增 `hive oauth consents list`，与 API 一一对应。
- 复用现有 admin OIDC API、capability/audit、shadcn/solid-glass 设计语言；
  不新增授权模型，不改 OIDC 协议端点。
- 设计参考 OpenDesign「Hive OIDC 应用与授权管理台」原型（1440/390、亮暗、五态）。

## Impact

- Affected specs: `oidc-admin-ui`（新增）、`hive-cli`（新增 list 操作）。
- Affected code: `server/internal/httpapi/oidc_clients.go`、`cli_operations.go`、
  `cli/internal/cmd/oauth.go`、`apps/web/src/routes/{admin,account}`、`apps/web/src/lib/api.ts`。
- 数据：只读 `oidc_consents`/`oidc_clients`；无迁移。
- 安全：secret 仅创建/轮换响应出现一次；列表永不回显 secret；撤销授权立即吊销该 client
  下的 access/refresh token（沿用服务端事务）。
