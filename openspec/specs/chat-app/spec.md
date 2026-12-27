# chat-app Specification

## Purpose
TBD - created by archiving change hive-chat-app. Update Purpose after archive.

## Requirements

### Requirement: Chat 应用运行时配置管理

Hive SHALL 提供仅管理员可调用的 `GET /api/apps/chat/config`、`PUT /api/apps/chat/config`
与 `POST /api/apps/chat/test`。读取响应 MUST 只含 `apiKeyConfigured` 与掩码 `••••••••`，
MUST NOT 返回 API Key 明文；保存时 `apiKey` 留空 MUST 保持现有 Key，`clearApiKey=true`
MUST 清除 Key，启用时 MUST 存在可用 Key；API Key MUST 以 AES-256-GCM 加密存于 settings
`chat.app_config`；审计 MUST NOT 包含 Key 明文。网关地址 MUST 为 https（仅 localhost/
127.0.0.1 允许 http）。测试接口 MUST 请求 `<baseUrl>/v1/models` 并返回模型 id 与展示名。

#### Scenario: 读取只回显掩码
- GIVEN 管理员已保存包含 API Key 的 Chat 配置
- WHEN 调用 `GET /api/apps/chat/config`
- THEN 返回 `apiKeyConfigured:true` 与 `apiKeyMask:"••••••••"`，响应不包含 Key 明文。

#### Scenario: 启用校验与清除 Key
- GIVEN 未配置 API Key 或请求携带 `clearApiKey:true`
- WHEN 管理员提交 `enabled:true`
- THEN 返回 400 且不写入配置；`enabled:false` 且 `clearApiKey:true` 保存成功并清除 Key。

#### Scenario: 加密入库与审计脱敏
- GIVEN 管理员保存新的 API Key
- WHEN 读取 `settings` 的 `chat.app_config` 与最新审计事件
- THEN 数据库只存 `apiKeySealed` 密文；审计 meta 仅含 `apiKeyChanged` 等标记，不含 Key 明文。

#### Scenario: 连通性测试
- GIVEN 提供 baseUrl 与 apiKey（或已保存配置）
- WHEN 管理员调用 `POST /api/apps/chat/test`
- THEN 服务端请求 `<baseUrl>/v1/models` 并返回模型 id 与展示名列表；上游非 200 返回可读错误。

### Requirement: 公共运行时配置匿名下发

Hive SHALL 提供匿名 `GET /api/chat/public-config` 与 `OPTIONS` 预检，响应 MUST 带
`Cache-Control: no-store`；CORS 仅对 `CHAT_CLIENT_ORIGINS` 白名单来源返回
`Access-Control-Allow-Origin`（默认含 `https://chat.fde2e.com` 等）。配置启用且 Key
可解密时 MUST 返回 `enabled:true` 与 baseUrl/apiKey/model/models/systemPrompt；否则
MUST 返回 `enabled:false` 且不含 Key；该接口 MUST 不要求登录会话。

#### Scenario: 启用后下发完整配置
- GIVEN 管理员已启用配置并保存 Key
- WHEN 白名单来源请求 `GET /api/chat/public-config`
- THEN 返回 200 与完整配置、ACAO 等于该来源、`Cache-Control: no-store`。

#### Scenario: 非白名单来源无 CORS 授权
- GIVEN 来源不在白名单
- WHEN 请求 `GET /api/chat/public-config`
- THEN 响应不包含 `Access-Control-Allow-Origin`。

#### Scenario: 未启用或未配置 Key 时关闭
- GIVEN 配置未启用或已清除 Key
- WHEN 请求 `GET /api/chat/public-config`
- THEN 返回 `{"enabled":false}` 且响应不包含 Key。

#### Scenario: 预检
- GIVEN 白名单来源
- WHEN 请求 `OPTIONS /api/chat/public-config`
- THEN 返回 204，带 ACAO 与 `Access-Control-Allow-Methods: GET, OPTIONS`。

### Requirement: 控制台 Chat 应用页与 CLI 投影

Hive 控制台 SHALL 在「应用」导航组提供仅管理员可见的 `/apps/chat` 页面，维护启用开关、
网关地址、API Key、默认模型、可选模型与系统提示词，并支持测试连接；页面 MUST 明示
API Key 会公开下发到聊天站的风险与掩码状态。OpenAPI 与 CLI 投影 MUST 覆盖三个管理
操作（admin 受众，保存为破坏性确认操作），且 CLI 生成表 MUST 与契约一致。

#### Scenario: 管理员配置并测试
- GIVEN 管理员登录控制台
- WHEN 打开 `/apps/chat`、填写 API Key 并点击测试连接
- THEN 页面展示连接成功与可用模型数量；保存后界面只显示掩码且不回显明文。

#### Scenario: 非管理员不可达
- GIVEN 非管理员账号
- WHEN 调用三个管理接口或访问 `/apps/chat`
- THEN 接口返回 401/403，导航不显示 Chat 应用入口。
