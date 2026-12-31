# accounts Specification (delta: feat-account-avatar-upload)

## MODIFIED Requirements

### Requirement: 功能分配与子账号承载（schema 就绪）

账户能力分配 SHALL 由 `capability_grants` 承载（来源 manual/invite/plan/template，无价格字段）；
账户 MUST 具备 `realm`（internal/external）与 `actor_kind`（human/agent）字段，`role=admin` 仅允许 internal human；
旧 `kind`（personal/sub）与 `parentId` 字段 MUST 删除，企业成员关系由 `org_members` 与
`org_capability_grants` 承载（见 `org-management`）；
本期 SHALL 提供最小管理 API 与 `/api/auth/me` 能力回声，完整产品面由员工管理/客户管理/企业管理承接。
`/api/auth/me` 的 `account` MUST 携带 `passwordUpdatedAt`（nullable RFC3339，当前密码凭证的 `updated_at`；
无密码凭证时为 `null`），供 accounts 登录与安全页展示「上次更新于」；并 MUST 携带 `avatarUrl`
（nullable 基础路径 `/api/avatars/{accountId}`，无头像为 null）与 `avatarUpdatedAt`（nullable RFC3339），
供账号菜单/首页/账号信息页头像展示（见 account-avatars）。

#### Scenario: /me 回显能力

- **WHEN** 已登录用户请求 `GET /api/auth/me`
- **THEN** 返回账户信息（含 realm、actor_kind 的人话标签）、能力清单（含自身与组织继承标注）、
  `mustChangePassword` 状态与 `passwordUpdatedAt`

#### Scenario: 改密后 passwordUpdatedAt 更新

- **WHEN** 用户调用 `POST /api/auth/password` 成功后再请求 `GET /api/auth/me`
- **THEN** `account.passwordUpdatedAt` 为最近的凭证更新时间（ISO 时间，晚于改密前值）；无密码凭证的账号为 `null`

#### Scenario: /me 回显头像字段

- **WHEN** 账号已上传头像后请求 `GET /api/auth/me`
- **THEN** `account.avatarUrl` 为 `/api/avatars/{accountId}`、`account.avatarUpdatedAt` 非空 ISO 时间；未上传或已移除时为 `null`
