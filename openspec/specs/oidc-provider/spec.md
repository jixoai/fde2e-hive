# oidc-provider Specification

## Purpose
TBD - created by archiving change feat-hive-oidc-provider. Update Purpose after archive.

## Requirements

### Requirement: 标准 OIDC Provider

Hive SHALL 在 issuer `https://hive.fde2e.com` 提供 OIDC Core 1.0 + OAuth 2.1 + PKCE
Provider：Discovery、JWKS、authorize、token、userinfo、revoke、introspect、logout。
授权码 MUST 单次、5 分钟过期；redirect URI MUST 精确匹配；public client MUST 使用 PKCE S256；
confidential client MUST 校验 secret hash。协议 MUST 由成熟库实现，不得手写签名/状态机。

#### Scenario: Authorization Code + PKCE

- **WHEN** 标准 client 以 `response_type=code`、合法 redirect、state/nonce、PKCE S256 发起授权并同意
- **THEN** 返回 code；client 以 code+verifier 换得 access/refresh/ID token；userinfo 返回 `sub/email/email_verified`
- **AND** code 再次兑换失败；错误 verifier 失败

#### Scenario: 非法 redirect/state/nonce

- **WHEN** redirect URI 不在注册列表、state/nonce 不匹配或缺失
- **THEN** 请求被拒；不发放 code/token；写审计

### Requirement: 身份 claims

ID token/userinfo SHALL 使用 `sub` = Hive account UUID；`email`/`email_verified` 来自
`account_emails` 的 active 主邮箱；`name` 来自 display_name；`preferred_username` 为 username。
邮箱未验证/停用 MUST NOT 返回 `email_verified=true`。不得把邮箱作为 `sub`。

#### Scenario: 邮箱停用

- **WHEN** 账号主邮箱被停用或删除
- **THEN** 新 token 不再返回该 email 或 `email_verified=false`；现有 refresh 被撤销

### Requirement: 同意与撤销

首次授权 SHALL 展示 consent（scopes/客户端）；拒绝返回 `access_denied`；consent 可记录/撤销。
Hive 改密、封禁、邮箱停用 SHALL 撤销该账号的 access/refresh token；introspect SHALL
返回 `active=false`。目标传播延迟 ≤5 分钟。

#### Scenario: 拒绝授权

- **WHEN** 用户在 consent 页拒绝
- **THEN** 302 回 redirect_uri 带 `error=access_denied&state=...`；不发 code；写审计

#### Scenario: 封禁传播

- **WHEN** 管理员封禁账号后 client refresh/introspect
- **THEN** 返回 invalid_grant/active=false；Echo/第三方无法继续使用

### Requirement: 客户端管理与 CLI 平价

admin SHALL 能注册/查看/更新/停用/轮换 OIDC client；client secret 只显示一次。
client 管理操作 MUST 默认暴露 CLI（`hive oauth clients ...`）；authorize/consent 是
browser-only 例外并写 `hive-cli:ignore` 理由。

#### Scenario: 注册 Echo client

- **WHEN** 管理员创建 public client `echo-web`，redirect 精确为 Echo callback，scopes `openid profile email`
- **THEN** 返回 client_id（public 无 secret）；CLI/API 均可管理；authorize 只接受该 redirect

### Requirement: 对接文档

仓库 SHALL 提供 `docs/identity/hive-oidc.md`，包含 discovery、端点、scopes/claims、
client 注册、PKCE 示例（curl/Go/TS）、token 校验、错误码、撤销、Echo 对接与设备 Key 边界；
并提供 conformance 测试矩阵/结果。

#### Scenario: 文档示例可运行

- **WHEN** 按文档用标准库对接 alpha issuer
- **THEN** 完成登录并校验 ID token；示例中的 issuer/client/redirect 与实际一致
