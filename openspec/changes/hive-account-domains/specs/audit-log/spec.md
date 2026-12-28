# audit-log Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 审计事件字段与敏感信息边界

审计事件 SHALL 至少含：`id`、`actorId`、`actorUsername`、`action`、`targetType`、`targetId`、
`result`（成功/失败）、`reason`（可选）、`createdAt`（timestamptz）。响应 MUST NOT 包含
cookie、authorization、会话令牌、API 令牌明文或密码；任何凭据类字段 MUST 以哈希/前缀/省略
形式呈现或不返回。新增的员工/客户/应用/权限模板管理动作 MUST 落审计（含 realm、主体 kind、
模板 id、应用 key 与发布状态、客户归属企业等元数据），失败管理动作 MUST 记录 `result=failed` 与可读原因。

#### Scenario: 敏感字段不外泄

- **WHEN** 检查任一审计响应体
- **THEN** 不含 cookie/authorization/令牌明文/密码字段；涉及凭据的动作仅出现前缀或动作名

#### Scenario: 失败事件可审

- **WHEN** 某管理动作被拒（如非 admin 调管理接口或外部账号越界调用）
- **THEN** 审计中存在该动作的失败事件（`result=failed`），且带可读 `reason`

#### Scenario: 新域管理动作可追溯

- **WHEN** 管理员套用权限模板、切换应用发布状态或禁用客户
- **THEN** 审计事件包含操作者、目标主体/模板/应用、结果与必要元数据（不含凭据）
