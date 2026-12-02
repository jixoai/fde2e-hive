# api-tokens Specification

## MODIFIED Requirements

### Requirement: 令牌签发来源标记与 console-only 操作豁免

`api_tokens` SHALL 持久化签发来源 `issued_via ∈ {self_service, cli}`：
经 `POST /api/tokens` 等自服务通道创建者为 `self_service`；经 CLI 浏览器授权
（`POST /api/cli/token` 换票腿）签发者为 `cli`。签发来源 MUST NOT 出现在任何响应体中。

被 `requireAdminConsole` 保护的全局策略操作（邀请注册/settings）SHALL 接受：
浏览器管理员会话，或 **admin 角色账户的 `cli` 来源令牌**。`self_service` 令牌与
非 admin 账户的令牌 MUST 维持拒绝（分别返回「管理员操作不支持 API 令牌」与角色 403）。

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
