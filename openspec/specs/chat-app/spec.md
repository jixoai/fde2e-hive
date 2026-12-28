# chat-app Specification

## Purpose
Hive 托管的 chat.fde2e.com 运行时配置与 chat 站点登录/专属 Magpie Key 下发能力：管理员维护模型/提示词配置，
登录用户通过 chat 专用 Bearer 会话获得本人专属 Magpie gateway key。

## Requirements

### Requirement: Chat 应用运行时配置管理

Hive SHALL 提供仅管理员可调用的 `GET /api/apps/chat/config`、`PUT /api/apps/chat/config`
与 `POST /api/apps/chat/test`。读取响应 MUST 只含运行时模型/提示词/网关配置，MUST NOT 包含任何
API Key 字段；保存 MUST 写入启用开关、默认网关地址（https，仅回环允许 http）、默认模型、可选模型
与附加系统提示词并审计（不含任何 Key）。测试接口 MUST 请求 `<baseUrl>/v1/models` 并返回模型
id 与展示名，请求中的 `apiKey` MUST 仅用于本次探测，不得被保存或写入审计。

#### Scenario: 配置不含共享 Key
- GIVEN 管理员读取或保存 Chat 配置
- WHEN 调用 `GET`/`PUT /api/apps/chat/config`
- THEN 响应不含 `apiKey` 字段，存储与审计中也不出现任何共享 Key。

#### Scenario: 读取只回显掩码
- GIVEN 管理员读取 Chat 配置
- WHEN 调用 `GET /api/apps/chat/config`
- THEN 响应只含运行时配置字段（enabled/baseUrl/model/models/systemPrompt），不含任何共享 Key。

#### Scenario: 启用校验与清除 Key
- GIVEN 管理员保存 Chat 配置
- WHEN 提交 `enabled`、`baseUrl`、`model` 与 `systemPrompt`
- THEN 校验通过后写入配置并返回运行时配置；启用不再要求共享 API Key。

#### Scenario: 加密入库与审计脱敏
- GIVEN 管理员保存 Chat 配置
- WHEN 读取 settings 与最新审计事件
- THEN settings 只含运行时配置字段，审计 meta 只含 enabled/baseUrl/model/modelsCount/systemPromptSize。

#### Scenario: 连通性测试
- GIVEN 管理员提供 `baseUrl` 与临时 `apiKey`
- WHEN 调用 `POST /api/apps/chat/test`
- THEN 返回模型列表；未提供 Key 时返回 400；修改配置的 PUT 不携带该 Key。

### Requirement: 公共运行时配置匿名下发

Hive SHALL 提供匿名 `GET /api/chat/public-config` 与 `OPTIONS` 预检，响应 MUST 带
`Cache-Control: no-store`；CORS 仅对 `CHAT_CLIENT_ORIGINS` 白名单来源返回
`Access-Control-Allow-Origin`（默认含 `https://chat.fde2e.com` 等）。配置启用时 MUST 只返回
`enabled:true` 与 baseUrl/model/models/systemPrompt，MUST NOT 返回任何共享 API Key；未启用时
MUST 返回 `{"enabled":false}`。该接口 MUST 不要求登录会话。

#### Scenario: 启用也只下发运行时配置
- GIVEN 管理员已启用 Chat 配置
- WHEN 白名单来源请求 `GET /api/chat/public-config`
- THEN 返回 `enabled:true` 与模型/提示词，响应不含 `apiKey`。

#### Scenario: 启用后下发完整配置
- GIVEN 管理员已启用配置
- WHEN 白名单来源请求 `GET /api/chat/public-config`
- THEN 返回 200 与 baseUrl/model/models/systemPrompt、ACAO 等于该来源、`Cache-Control: no-store`，不含 `apiKey`。

#### Scenario: 非白名单来源无 CORS 授权
- GIVEN 来源不在白名单
- WHEN 请求 `GET /api/chat/public-config`
- THEN 响应不包含 `Access-Control-Allow-Origin`。

#### Scenario: 未启用或未配置 Key 时关闭
- GIVEN 配置未启用
- WHEN 请求 `GET /api/chat/public-config`
- THEN 返回 `{"enabled":false}` 且响应不包含 Key。

#### Scenario: 预检
- GIVEN 白名单来源
- WHEN 请求 `OPTIONS /api/chat/public-config`
- THEN 返回 204，带 ACAO 与 `Access-Control-Allow-Methods: GET, OPTIONS`。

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

### Requirement: Chat 站点登录会话

Hive SHALL 提供 `POST /api/chat/auth/login`、`GET /api/chat/auth/me`、`POST /api/chat/auth/logout`：
登录 MUST 校验 Hive 用户名/邮箱与密码（限流、审计 `chat.login.ok|fail`），签发仅作用于 `/api/chat/*`
的 Bearer 令牌（`chat_sessions` 存哈希、30 天过期），MUST NOT 设置 Hive cookie 会话；禁用/强改密账号
MUST 被拒绝；CORS MUST 放行 Authorization 并允许预检；令牌 MUST NOT 访问 Hive 控制台 `/api/*`。改密、
邮箱重置、管理员重置初始密码与封禁 MUST 同事务吊销该账号全部 chat 会话（`revoked_at`），封禁后解封
MUST NOT 复活旧令牌；审计 MUST 记录 `revokedChatSessions`。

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

Hive SHALL 提供 `GET /api/chat/config` 与 `POST /api/chat/key/ensure`：前者 MUST 返回运行时配置
（不含 Key 明文）与当前登录者专属 Key 的掩码状态；`balanceCents`/`concurrency` MUST 始终出现在响应
JSON（$0 返回 0）。首次使用 Magpie 时，未绑定账号 SHALL 在默认且启用的 Magpie 服务上创建专属 gateway
key，按普通组默认并发与 `defaultBalanceCents` 设置并加密保存；绑定 MUST 幂等；任一前置步骤（并发、
上限、加密、写绑定/审计、提交）失败 MUST 删除刚创建的 Magpie Key。响应 MUST 只返回登录者本人
`apiKey`，MUST NOT 暴露共享管理员 Key、Web Key 或其他用户 Key；审计 MUST 不含 Key 明文。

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
