# Proposal: feat-hive-oidc-provider（Hive 标准 OIDC Provider）

## Why

Hive 已有真实账号、邮箱身份、会话、审计与能力门，但只能作为 Hive 控制台自身登录。
Echo 及后续产品需要把 Hive 当作 Google/GitHub 同级的账号商：标准 OIDC 协议、一次对接、
多产品复用。私有 token 共享会把认证耦合进每个产品，无法被标准客户端库消费。

本 change 把 Hive 做成 **标准 OIDC Provider**，并输出可给 Echo/第三方开发者使用的对接文档。
Echo 侧的外部登录/设备证明由 Echo issue #3 承接。

## What Changes

- **标准协议**：OIDC Core 1.0、OAuth 2.1、PKCE、Discovery、JWKS、Token Revocation、
  Introspection、RP-Initiated Logout；使用成熟库（zitadel/oidc 或 fosite），不手写签名/状态机。
- **Issuer**：`https://hive.fde2e.com`（发布后不可变）；端点：
  `/.well-known/openid-configuration`、`/.well-known/jwks.json`、`/oauth/authorize`、
  `/oauth/token`、`/oauth/userinfo`、`/oauth/revoke`、`/oauth/introspect`、`/oauth/logout`。
- **客户端**：`oidc_clients`（client_id、public/confidential、redirect_uris、scopes、
  require_pkce、secret_hash、disabled）；管理 API + CLI `hive oauth clients ...`。
- **授权码**：`oidc_authorization_codes`（code hash、client、account、redirect、scope、
  nonce、PKCE challenge、expiry、consumed）；5 分钟、单次消费、精确 redirect。
- **Token**：opaque access token + refresh token（哈希存储、轮换、撤销）；ID token JWT
  RS256/ES256，`kid` + JWKS；access 5–15 分钟，refresh 30 天。
- **Claims**：`sub`=Hive account UUID、`email`/`email_verified` 来自 account_emails、
  `name`、`preferred_username`；scopes `openid profile email`。
- **授权/同意**：复用 Hive 登录会话；未登录跳 `/login?next=...`；首次授权显示 consent；
  consent 记录可撤销；CSRF 防护；拒绝返回 `access_denied`。
- **撤销**：改密/封禁/邮箱停用 → 撤销 access/refresh；introspect `active=false`；
  Echo/第三方在 refresh 时失效（目标 ≤5 分钟）。
- **安全**：state/nonce/PKCE、redirect 精确匹配、code/ticket 单次、client secret 哈希、
  限流、审计、token 不上日志/URL；JWKS 轮换；独立安全评审。
- **文档**：`docs/identity/hive-oidc.md`（标准 profile + Echo 对接示例 + curl/Go/TS）；
  `docs/identity/hive-oidc-conformance.md`（测试矩阵/结果）。
- **CLI parity**：client 管理默认暴露 CLI；authorize/consent 是 browser-only 例外并写 reason。

## Impact

- 新增 migration（clients/codes/tokens/consents）；新增 Go `internal/oidc` + HTTP 挂载；
- 新增 OIDC 管理 API/CLI；OpenAPI/CLI 生成表更新；
- 新增登录 return URL 支持（`/login?next=`）；
- 新增文档与 conformance 测试；不改现有密码/邮箱登录行为。

## Non-goals

- 不做 SAML/SCIM/企业 SSO。
- 不做上游 Google/Apple/GitHub 登录 Hive（单独 broker change；Echo 可直连各 provider）。
- 不做动态客户端注册（DCR）；client 由 admin API/CLI 注册。
- 不把 Hive 邮箱密码/客户端密码作为 OIDC 凭据。
