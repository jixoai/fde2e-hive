# chat-app delta

## MODIFIED Requirements

### Requirement: Chat 站点登录会话

Hive SHALL 提供 `GET /api/chat/auth/me`、`POST /api/chat/auth/logout` 与
`POST /api/chat/auth/oidc/exchange`，并 SHALL NOT 提供 chat 站点密码直登接口
（旧 `POST /api/chat/auth/login` 移除）。`POST /api/chat/auth/oidc/exchange` MUST 以
`Authorization: Bearer <OIDC access_token>` 接收经 Hive OIDC（客户端 `chat-web`）签发的
opaque access token，校验 `client_id=chat-web`、未撤销未过期、scopes 含 `openid`、账号
active 非 banned 非 mustChangePassword；成功 MUST 签发仅作用于 `/api/chat/*` 的 chat Bearer
令牌（`chat_sessions` 存哈希、30 天过期），响应形状 `{token, account:{id,username,displayName},
expiresAt}`，审计 `chat.login.ok`（meta 含 `via:"oidc"`、`clientId:"chat-web"`），失败审计
`chat.login.fail` 并返回统一 401 不泄露原因；MUST NOT 设置 Hive cookie 会话。CORS MUST 放行
Authorization 并允许预检；chat 令牌 MUST NOT 访问 Hive 控制台 `/api/*`。改密、邮箱重置、管理员
重置初始密码与封禁 MUST 同事务吊销该账号全部 chat 会话（`revoked_at`），封禁后解封 MUST NOT
复活旧令牌；审计 MUST 记录 `revokedChatSessions`。

#### Scenario: 登录与令牌隔离
- GIVEN 合法 Hive 账号与 chat 站点来源，且用户已通过 Hive OIDC 授权 `chat-web`
- WHEN 调用 `POST /api/chat/auth/oidc/exchange` 成功
- THEN 返回 token 与账号、无 Hive cookie；用该 token 调 `/api/chat/auth/me` 返回账号，
  调 `/api/auth/me` 返回 401；退出后 token 失效。

#### Scenario: 错误密码与限流
- GIVEN `POST /api/chat/auth/login` 已移除
- WHEN chat 站点调用旧 password 登录路径
- THEN 返回 404/405；OIDC exchange 收到无效/已撤销/过期/非 chat-web 的 access token 时返回统一 401 并写 `chat.login.fail` 审计。

#### Scenario: 凭据变更吊销 chat 会话
- GIVEN 账号存在有效的 chat 站点 Bearer 令牌
- WHEN 该账号修改密码、经邮箱重置密码、被管理员重置初始密码或被封禁
- THEN 事务提交后该账号不再有 `revoked_at IS NULL` 的 `chat_sessions` 记录；解封也不会恢复旧令牌。
