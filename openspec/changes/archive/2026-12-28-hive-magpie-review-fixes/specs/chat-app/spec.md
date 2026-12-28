# chat-app delta

## MODIFIED Requirements

### Requirement: Chat 站点登录会话

Hive SHALL 提供 `POST /api/chat/auth/login`、`GET /api/chat/auth/me`、`POST /api/chat/auth/logout`：
登录 MUST 校验 Hive 用户名/邮箱与密码（限流、审计 `chat.login.ok|fail`），成功签发仅作用于
`/api/chat/*` 的 Bearer 会话令牌（`chat_sessions` 存哈希、30 天过期），MUST NOT 设置 Hive 控制台
cookie 会话；禁用/强改密账号 MUST 被拒绝。`/api/chat/*` 的 `CHAT_CLIENT_ORIGINS` CORS MUST 放行
Authorization 头并允许预检；令牌 MUST NOT 能访问 Hive 控制台 `/api/*` 受保护接口。修改密码、
邮箱重置密码、管理员重置初始密码与封禁账号 MUST 在同一事务内吊销该账号全部未吊销的 chat 会话
（`revoked_at`），其中封禁后再解封 MUST NOT 让旧 chat 令牌恢复有效；审计元数据 MUST 记录
`revokedChatSessions` 数量。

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

### Requirement: 登录者专属 Magpie Key 首次绑定

Hive SHALL 提供 `GET /api/chat/config` 与 `POST /api/chat/key/ensure`：`/api/chat/config` MUST
返回运行时配置（不含 Key 明文）与当前登录者专属 Key 的掩码状态；`balanceCents` 与 `concurrency`
MUST 始终出现在响应 JSON 中（$0 余额返回 0）。首次使用 Magpie 时（`/api/chat/key/ensure`），若该账号
尚未绑定，SHALL 使用 Hive 默认且启用的 Magpie 服务（`fde2e.aiweb.xin`）创建专属 gateway key，按
普通组默认并发与 `defaultBalanceCents` 设置并保存加密 Key；绑定 MUST 幂等（重复/并发调用只创建一个
Magpie key）；任一前置步骤（设置并发、设置 cost 上限、加密、写绑定、写审计或提交事务）失败时
MUST 删除刚创建的 Magpie Key，不留下孤儿 Key 与 Hive 绑定。响应 MUST 只返回该登录者本人的 `apiKey`，
MUST NOT 暴露共享管理员 Key、Web Key 或其他用户 Key；审计 MUST 不含 Key 明文。

#### Scenario: 首次使用绑定默认实例
- GIVEN 已配置默认 Magpie 服务且用户首次登录
- WHEN 调用 `POST /api/chat/key/ensure`
- THEN 创建一个专属 Magpie Key，返回 `bound:true`、`created:true`、本人 `apiKey` 与绑定的 baseUrl；
  再次调用返回同一 Key 且 `created:false`。

#### Scenario: 不同用户互相隔离
- GIVEN 两个 Hive 用户分别登录
- WHEN 各自调用 `/api/chat/key/ensure`
- THEN 两人得到不同的 Magpie Key，数据库只存密文，/api/chat/config 只回掩码。

#### Scenario: 未配置默认服务
- GIVEN 没有默认且启用的 Magpie 服务
- WHEN 登录用户首次确保 Key
- THEN 返回可读 503 `E_APP_NOT_CONFIGURED`，提示管理员配置 Magpie 服务。

#### Scenario: 绑定失败不遗留孤儿 Key
- GIVEN 默认 Magpie 服务可用但 Magpie 的 `concurrency-key` 调用失败
- WHEN 登录用户首次调用 `/api/chat/key/ensure`
- THEN 返回 502，Magpie 侧刚新增的 Key 已被删除，Hive 不持久化绑定。

#### Scenario: $0 余额显式返回
- GIVEN 用户已绑定普通组（余额上限 0 分、并发 4）
- WHEN 调用 `GET /api/chat/config` 与 `POST /api/chat/key/ensure`
- THEN 响应 JSON 包含 `"balanceCents":0` 与 `"concurrency":4`。

### Requirement: 控制台 Chat 应用页与 CLI 投影

Hive 控制台 SHALL 在 `/apps/chat` 维护启用开关、网关地址、默认模型、可选模型与系统提示词，
并支持临时 Key 测试连接；页面 MUST NOT 再提供保存/公开共享 API Key 的字段，MUST 提示登录用户
由 Hive 下发本人专属 Key。CLI `hive chat config get|set|test` MUST 同步移除 API Key 参数与
回显。`chat-runtime-config`（`GET /api/chat/config`）的 browser-only 投影 MUST 使用独立的登录者
运行时配置理由，不得复用匿名 `public-config` 的理由。

#### Scenario: 页面与 CLI 不再配置共享 Key
- GIVEN 管理员打开 `/apps/chat`
- WHEN 查看或保存配置
- THEN 表单无共享 API Key 输入与掩码状态，PUT 载荷不含 `apiKey`/`clearApiKey`。

#### Scenario: 管理员配置并测试
- GIVEN 管理员登录控制台
- WHEN 打开 `/apps/chat`、填写临时 API Key 并点击测试连接
- THEN 页面展示连接成功与可用模型数量；保存后界面只显示运行时配置且不回显明文。

#### Scenario: 非管理员不可达
- GIVEN 非管理员账号
- WHEN 调用三个管理接口或访问 `/apps/chat`
- THEN 接口返回 401/403，导航不显示 Chat 应用入口。
