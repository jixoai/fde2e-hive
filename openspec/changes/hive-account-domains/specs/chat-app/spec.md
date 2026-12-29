# chat-app Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: Chat 站点登录会话

Hive SHALL 提供 `POST /api/chat/auth/login`、`GET /api/chat/auth/me`、`POST /api/chat/auth/logout`：
登录 MUST 校验统一账号（realm=internal 与 realm=external 均适用）的用户名/邮箱与密码
（限流、审计 `chat.login.ok|fail`），签发仅作用于 `/api/chat/*` 的 Bearer 令牌
（`chat_sessions` 存哈希、30 天过期），MUST NOT 设置 Hive cookie 会话；禁用/强改密账号
MUST 被拒绝；CORS MUST 放行 Authorization 并允许预检；令牌 MUST NOT 访问 Hive 管理端 `/api/*`。
改密、邮箱重置、管理员重置初始密码与封禁 MUST 同事务吊销该账号全部 chat 会话（`revoked_at`），
封禁后解封 MUST NOT 复活旧令牌；审计 MUST 记录 `revokedChatSessions`。外部客户
（realm=external）SHALL 可在应用发布状态允许（public_on 或 beta 名单内主体/组织）时通过 Chat
登录使用，且 MUST 由 accounts.fde2e.com 统一账号登录；改密/强改密/停止服务提示 MUST NOT
再硬编码「先登录 hive.fde2e.com 改密码」，MUST 指向 accounts 域或当前入口。

#### Scenario: 登录与令牌隔离
- GIVEN 合法 Hive 账号与 chat 站点来源
- WHEN `POST /api/chat/auth/login` 成功
- THEN 返回 token 与账号、无 Hive cookie；用该 token 调 `/api/chat/auth/me` 返回账号，
  调 `/api/auth/me` 返回 401；退出后 token 失效。

#### Scenario: 错误密码与限流
- GIVEN 错误密码
- WHEN 连续登录失败
- THEN 返回 401/429 并写 `chat.login.fail` 审计，不泄露账号是否存在。

#### Scenario: 凭据变更吊销 chat 会话
- GIVEN 账号存在有效的 chat 站点 Bearer 令牌
- WHEN 该账号修改密码、经邮箱重置密码、被管理员重置初始密码或被封禁
- THEN 事务提交后该账号不再有 `revoked_at IS NULL` 的 `chat_sessions` 记录；解封也不会恢复旧令牌。

#### Scenario: 外部客户通过 Chat 登录

- GIVEN 外部客户账号且 Chat 应用为 public_on 或 beta 名单允许
- WHEN 外部客户在 Chat 站点登录
- THEN 登录成功并返回 chat Bearer 令牌，不获得 hive 管理会话；若 Chat 应用停止服务或不在名单内则登录/访问被拒并可读提示指向 accounts 域

## ADDED Requirements

### Requirement: Chat 外部客户开放与停止服务

Chat 应用 SHALL 在应用目录中声明发布状态与可授予能力；仅 public_on 或 beta 名单内的外部客户可用，普通 internal 员工与 AI 员工按内部应用规则使用；外部客户的默认能力与配额 MUST 来自应用权限模板，不得授予 internal 能力。应用停止服务（`public_off`）时 MUST 拒绝外部客户登录与配置接口并展示停止服务状态，按既定策略立即吊销或拒绝续期既有外部 chat 会话并审计。

#### Scenario: 外部客户首次使用 Chat

- GIVEN 外部客户已登录 accounts 域且 Chat 为 public_on
- WHEN 外部客户打开 Chat 并请求运行时配置
- THEN 可按应用模板获得运行时配置与专属 Magpie Key，且不暴露内部管理配置

#### Scenario: Chat 停止服务

- GIVEN 管理员将 Chat 置为 public_off
- WHEN 外部客户请求 Chat 登录或配置
- THEN 返回可读停止服务错误，不继续新会话或下发 Key；既有外部 chat 会话按文档化策略吊销并写审计
