# chat-app Specification (delta: rename-accounts-host)

## MODIFIED Requirements

### Requirement: Chat 站点 OIDC 登录会话

Hive SHALL 提供 `GET /api/chat/auth/me`、`POST /api/chat/auth/logout` 与 `POST /api/chat/auth/oidc/exchange`，并 SHALL NOT 提供 chat 密码直登接口（旧 `POST /api/chat/auth/login` 移除）。exchange MUST 以 `Authorization: Bearer <OIDC access_token>` 接收经统一登录中心 OIDC（issuer `https://account.fde2e.com`，客户端 `chat-web`、`realm_scope=both`）签发的 opaque access token，校验 `client_id=chat-web`、未撤销未过期、scopes 含 `openid`、账号 active 非 banned 非 mustChangePassword；成功 MUST 签发仅作用于 `/api/chat/*` 的 chat Bearer 令牌（`chat_sessions` 存哈希、30 天过期）。

#### Scenario: 登录与令牌隔离
- GIVEN 合法账号（internal 员工或允许的 external 客户）与 chat 站点来源，且用户已通过 accounts OIDC 授权 `chat-web`
- WHEN 调用 `POST /api/chat/auth/oidc/exchange` 成功
- THEN 返回 token 与账号、无 Hive cookie；用该 token 调 `/api/chat/auth/me` 返回账号，
  调 `/api/auth/me` 返回 401；退出后 token 失效。
