# api-tokens Specification (delta: feat-token-in-url-auth)

## MODIFIED Requirements

### Requirement: 令牌鉴权与授权

系统 SHALL 接受 `Authorization: Bearer <token>` 作为 cookie 会话的替代鉴权，用于 API 请求；
令牌的授权范围 MUST 不超过签发账户的当前有效能力（`can(capability)` 语义），
且 MUST 受与被禁用账户一致的封禁/限流约束。前端 MUST NOT 参与授权判定。
URL 令牌身份（`X-Hive-Token` 头或 GET/HEAD 的 `token` 查询）MUST 同样按令牌 scopes 逐请求封顶（`HasScope` 生效），
不得因取得身份而放大作用域；挂靠令牌（`issued_via=attachment`）MUST 不出现在属主自服务
`GET /api/tokens` 列表与 `DELETE /api/tokens/:id` 吊销面，只经挂靠接口管理。

#### Scenario: Bearer 鉴权等价会话

- **WHEN** 以有效 Bearer 令牌请求受保护 API
- **THEN** 请求被接受，权限按签发账户的**当前**能力判定（能力被回收后令牌同步失效于该能力）

#### Scenario: 账户禁用令牌失效

- **WHEN** 签发账户被禁用后使用其令牌
- **THEN** 请求被拒（401/403），不因令牌仍存续而绕过封禁

#### Scenario: URL 令牌身份作用域封顶

- **WHEN** 以仅含 `mail:read` 的 URL 令牌身份请求 `POST /api/mail/webmail/send` 或 `/api/admin/*`
- **THEN** 按令牌 scopes 返回 403（无 `mail:send` / 无管理权限），作用域不因取得身份而放大；以无 scope 限制的浏览器登录会话访问同样接口不受本封顶影响

#### Scenario: 挂靠令牌不出现在自服务令牌面

- **WHEN** 属主 AI 员工或任何账号调用 `GET /api/tokens` 或 `DELETE /api/tokens/{挂靠令牌 id}`
- **THEN** 列表不包含 attachment 来源令牌；吊销返回 404（只能经挂靠接口撤销）

### Requirement: 令牌签发来源标记与 console-only 操作豁免

`api_tokens` SHALL 持久化签发来源 `issued_via ∈ {self_service, cli, attachment}`：
自服务通道为 `self_service`；CLI 浏览器授权（`POST /api/cli/token` 换票腿）为 `cli`；
AI 员工挂靠签发者为 `attachment`（带 `attachment_id`）。签发来源 MUST NOT 出现在任何响应体中。
挂靠令牌与 `self_service` 同等：仅可访问属主账号 scope 允许的自助资源，
MUST NOT 进入 `requireAdminConsole` 保护的全局策略操作，也不享受 admin `cli` 令牌豁免。
`requireAdminConsole` 保护的全局策略操作（邀请注册/settings）SHALL 接受浏览器管理员会话
或 **admin 角色账户的 `cli` 来源令牌**；`self_service`、`attachment`、URL 令牌身份与非 admin 账户的令牌 MUST 拒绝。

#### Scenario: 自服务 PAT 仍被拒绝

- **WHEN** 以 `POST /api/tokens` 创建的令牌（self_service）请求 `GET /api/admin/invite-registrations`
- **THEN** 返回 403（`E_FORBIDDEN`，提示「管理员操作不支持 API 令牌」），不产生任何变更

#### Scenario: admin 的 CLI 令牌可执行 console 操作

- **WHEN** 管理员经浏览器批准 `hive auth login` 取得 CLI 令牌后请求
  `GET /api/admin/invite-registrations` 或 `PUT /api/admin/settings/auth`
- **THEN** 请求被接受（等价浏览器管理员会话），并按既有规则写入审计

#### Scenario: 非 admin 的 CLI 令牌仍被角色拦截

- **WHEN** 非 admin 账户的 CLI 令牌请求 `GET /api/admin/invite-registrations`
- **THEN** 返回 403（角色不足），与浏览器会话路径一致

#### Scenario: 来源标记不影响令牌生命周期

- **WHEN** 检查令牌列表/吊销/过期行为
- **THEN** 与既有规格完全一致；`issued_via` 不出现在任何响应

#### Scenario: 挂靠令牌不能执行 console 操作

- **WHEN** 以 `issued_via=attachment` 的令牌请求 `/api/admin/*` 控制台操作
- **THEN** 返回 403（非 admin/无豁免），不产生变更；即使其属主是 admin 角色 AI 员工亦按角色与来源双重拒绝

#### Scenario: 挂靠令牌作用域封顶且不可铸造新令牌

- **WHEN** 以挂靠令牌或其 URL 令牌身份请求控制台全局策略操作、`POST /api/tokens`
- **THEN** 分别返回 403「管理员操作不支持 API 令牌」「挂靠令牌不能创建新的 API 令牌」/「令牌登录身份不能创建新的 API 令牌」；挂靠令牌仅可访问属主自 service 资源与 scope 允许的自助资源
