# chat-app Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: Chat 站点 OIDC 登录会话

Hive SHALL 提供 `GET /api/chat/auth/me`、`POST /api/chat/auth/logout` 与
`POST /api/chat/auth/oidc/exchange`，并 SHALL NOT 提供 chat 站点密码直登接口（旧
`POST /api/chat/auth/login` 移除）。exchange MUST 以 `Authorization: Bearer <OIDC access_token>`
接收经统一登录中心 OIDC（issuer `https://accounts.fde2e.com`，客户端 `chat-web`、`realm_scope=both`）
签发的 opaque access token，校验 `client_id=chat-web`、未撤销未过期、scopes 含 `openid`、账号
active 非 banned 非 mustChangePassword；成功 MUST 签发仅作用于 `/api/chat/*` 的 chat Bearer
令牌（`chat_sessions` 存哈希、30 天过期）。internal 员工与 external 客户均通过 accounts 域
OIDC 授权 `chat-web` 登录；external 客户仅当 Chat 应用发布状态为 `public_on` 或处于 `beta`
主体/组织名单内时允许登录与访问；MUST NOT 设置或接受 Hive cookie 会话，chat 令牌 MUST NOT
访问 Hive 管理端 `/api/*`。

#### Scenario: 登录与令牌隔离
- GIVEN 合法账号（internal 员工或允许的 external 客户）与 chat 站点来源，且用户已通过 accounts OIDC 授权 `chat-web`
- WHEN 调用 `POST /api/chat/auth/oidc/exchange` 成功
- THEN 返回 token 与账号、无 Hive cookie；用该 token 调 `/api/chat/auth/me` 返回账号，
  调 `/api/auth/me` 返回 401；退出后 token 失效。

#### Scenario: 外部客户通过 Chat 登录

- GIVEN external 客户账号已完成 accounts 域 OIDC 授权，且 Chat 应用为 public_on 或 beta 名单允许
- WHEN external 客户调用 `POST /api/chat/auth/oidc/exchange`
- THEN 登录成功并返回 chat Bearer 令牌，不获得 hive 管理会话；若 Chat 应用停止服务或不在名单内则 exchange 被拒并可读提示指向 accounts 域

### Requirement: Chat 登录响应、审计与隔离

exchange 成功响应 MUST 为 `{token, account:{id,username,displayName}, expiresAt}`，且 MUST NOT
设置 Hive cookie 会话。成功审计 `chat.login.ok`（meta 含 `via:"oidc"`、`clientId:"chat-web"`、
`issuer:"accounts"`），失败审计 `chat.login.fail` 并返回统一 401 不泄露原因。CORS MUST 放行
Authorization 并允许预检；chat 令牌 MUST NOT 访问 Hive 控制台 `/api/*`。停止服务或 beta 名单外
external 账号的 exchange MUST 返回可读错误并写失败审计，不得签发 chat 令牌。

#### Scenario: 错误密码与限流
- GIVEN `POST /api/chat/auth/login` 已移除
- WHEN chat 站点调用旧 password 登录路径
- THEN 返回 404/405；OIDC exchange 收到无效/已撤销/过期/非 chat-web 或 issuer 非 accounts 的 access token 时返回统一 401 并写 `chat.login.fail` 审计；停止服务或名单外的 external 账号 exchange 返回可读拒绝并写失败审计。

### Requirement: Chat 会话吊销

改密、邮箱重置、管理员重置初始密码、封禁、OIDC 授权撤销 MUST 同事务吊销该账号全部 chat 会话
（`revoked_at`），封禁后解封 MUST NOT 复活旧令牌；Chat 应用置为 `public_off`（对外部停止服务）时 MUST 立即吊销全部 external 账号 chat 会话并拒绝新 exchange（立即生效，恢复 public_on 后需重新登录）；审计 MUST 记录对应
`revokedChatSessions` 与停止服务吊销计数。

#### Scenario: 凭据变更吊销 chat 会话
- GIVEN 账号存在有效的 chat 站点 Bearer 令牌
- WHEN 该账号修改密码、经邮箱重置密码、被管理员重置初始密码或被封禁
- THEN 事务提交后该账号不再有 `revoked_at IS NULL` 的 `chat_sessions` 记录；解封也不会恢复旧令牌。

#### Scenario: 停止服务吊销外部 chat 会话

- GIVEN 管理员将 Chat 应用置为 `public_off` 且存在 external 账号有效 chat 会话
- WHEN 变更提交
- THEN 该 external 账号 `chat_sessions` 全部 `revoked_at` 非空并写审计；后续 exchange 被拒

## ADDED Requirements

### Requirement: Chat 外部客户开放与停止服务

Chat 应用 SHALL 在应用目录中声明发布状态与可授予能力；仅 `public_on` 或 `beta` 名单内的外部客户可用，internal 员工按内部应用规则使用；外部客户的默认能力与配额 MUST 来自应用权限模板，不得授予 internal 能力。应用停止服务（`public_off`）时 MUST 拒绝外部客户 OIDC exchange 并展示停止服务状态，按既定策略吊销既有外部 chat 会话并审计。

#### Scenario: 外部客户首次使用 Chat

- GIVEN external 客户已登录 accounts 域且 Chat 为 public_on
- WHEN external 客户完成 OIDC 授权并打开 Chat 请求运行时配置
- THEN 可按应用模板获得运行时配置与专属 Magpie Key，且不暴露内部管理配置

#### Scenario: Chat 停止服务

- GIVEN 管理员将 Chat 置为 public_off
- WHEN external 客户请求 Chat 登录（OIDC exchange）或配置
- THEN 返回可读停止服务错误，不继续新会话或下发 Key；既有 external chat 会话按文档化策略吊销并写审计
