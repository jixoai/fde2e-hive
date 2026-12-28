# oidc-provider Specification

## Purpose

让 Hive 成为 Echo 及第三方应用统一接入的标准 OpenID Connect Provider：以固定 issuer 提供
Discovery/JWKS/authorize/token/userinfo/revoke/introspect/logout，授权码单次且短时有效，
public client 强制 PKCE S256，confidential client 校验 secret；账号停用、改密、撤销授权与
浏览器登出通过 RP-Initiated Logout、令牌撤销和 OIDC Back-Channel Logout 及时传播，
让各 RP 在分钟级内失效本地会话。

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

### Requirement: Back-Channel Logout

Hive SHALL 在 discovery 声明 `backchannel_logout_supported=true` 与
`backchannel_logout_session_supported=true`；管理员 SHALL 能为 client 配置精确的 HTTPS
`backchannel_logout_uri`。账号登出、停用、改密或撤销授权时，Hive MUST 向该账号已授权且配置了
URI 的 client 异步 POST 签名 `logout_token`。Token MUST 含 `iss`、`aud`、`iat`、唯一 `jti`、
`sub`、标准 backchannel-logout `events`，有会话时含 `sid`，MUST NOT 含 `nonce`。
投递 MUST 5 秒超时、最多重试 3 次、4xx 不重试；MUST NOT 记录 token 明文；失败 MUST NOT 回滚
主事务。

#### Scenario: 停用账号通知 RP

- **WHEN** 管理员停用一个已授权 Echo 的账号
- **THEN** Echo 的 backchannel URI 收到含该 `sub` 的 logout_token，Echo 终止本地会话

#### Scenario: 登出携带 sid

- **WHEN** 用户在浏览器登出 Hive
- **THEN** 通知含当前会话 `sid`，RP 只终止该会话

#### Scenario: 非法 URI 不投递

- **WHEN** client 未配置 URI 或 URI 非 HTTPS
- **THEN** 不发起投递，主流程不受影响

### Requirement: chat-web 公共客户端接入

Hive SHALL 通过迁移种子提供公共 OIDC 客户端 `chat-web`（`name=FDE2E Chat`、`kind=public`、
`require_pkce=true`、scopes `openid profile`、redirect 精确匹配 `https://chat.fde2e.com/`、
`https://alpha-chat.fde2e.com/`、`http://localhost:8090/`、`http://127.0.0.1:8090/`）。
`/oauth/token` 与 discovery（及 userinfo/revoke）MUST 对 `CHAT_CLIENT_ORIGINS` 白名单来源
返回 CORS 头并响应 `OPTIONS` 预检；CSRF `originGuard` MUST 对 `/oauth/*` 的 POST 放行
chat origins。`/oauth/token` MUST 接受 `chat-web` 的 PKCE S256 授权码兑换（无 client secret）。

#### Scenario: chat-web 授权码 + PKCE 兑换
- GIVEN `chat-web` 公共客户端已 seed，浏览器以 PKCE S256 发起 authorize 并同意
- WHEN 从 `https://chat.fde2e.com` 跨域 `POST /oauth/token`（authorization_code + code + code_verifier）
- THEN 返回 access_token；响应带该来源 ACAO；OPTIONS 预检 204 带允许头

#### Scenario: 非白名单来源无 CORS 授权
- GIVEN 来源不在 `CHAT_CLIENT_ORIGINS`
- WHEN 跨域请求 `/oauth/token` 或 `/.well-known/openid-configuration`
- THEN 响应不包含 `Access-Control-Allow-Origin`
