# Proposal: 邀请码 → 邀请注册命名重构

## Why

- 功能长期被命名为「邀请码」，把**凭证**（code）与**功能**（invite registration）混为一谈；
  导航、页面、能力组、审计分类与搜索关键词同一概念多种叫法。
- API/CLI/React 路由/类型仍使用 `invites`，英文产品名与「Invite registration」不一致。
- Owner 要求相关英文与关键词一起改；Alpha 阶段零兼容，不保留旧路径/旧命令/旧字段。

## What Changes

- **用户面命名**：导航、页面标题/描述、按钮、空态、错误文案、注册页、命令面板关键词、
  能力组名与描述、审计分类统一为「邀请注册」/「Invite registration」。
  单张凭证的输入框、复制按钮、列标题仍可称「邀请码」/「Invite code」。
- **React 路由**：`/invites` → `/invite-registrations`；页面组件、文件名、测试同步改名。
- **API**：`/api/admin/invites` → `/api/admin/invite-registrations`；
  operationId → `security-admin-invite-registrations-list|create|revoke`；
  创建/吊销响应字段 `invite` → `inviteRegistration`；不保留旧路径别名。
- **CLI**：Go 命令 `hive invites …` → `hive invite-registrations list|create|revoke`；
  OpenAPI parity 元数据、生成命令表、legacy 生成式 CLI 产物同步更新。
- **DTO/类型/查询键**：`Invite` → `InviteRegistration`、`InvitesPage` →
  `InviteRegistrationsPage`、`useAdminInvites` 等 hooks 改名、React Query key
  `["admin","invites",…]` → `["admin","invite-registrations",…]`。
- **DB**：表 `invites` → `invite_registrations`、`invite_redemptions` →
  `invite_registration_redemptions`；列 `invite_id` → `invite_registration_id`；
  索引/约束同步；新增编号迁移，sqlc 重新生成。
- **文档与规格**：CLI/Server/根 README 与当前 `openspec/specs` 同步术语；历史 archive 文档不改。

## Decisions

- **凭证边界**：`inviteCode` 请求字段、`code` 响应字段、`邀请码` 输入框/复制按钮保留，
  因为它们是凭证本名；周边文案必须体现「邀请注册」，且不出现「输入邀请注册」类病句。
- **保留的内部枚举**：注册模式 `open|invite|closed`、`createdVia='invite'`、能力授予来源
  `invite` 保持不变。它们是既存数据枚举而非功能路由名；UI 标签统一显示「邀请注册」。
- **保留的权限标识**：能力 slug `invites:read|write|revoke` 保持不变。它们是已落库的授权
  标识（`capability_grants` / `api_tokens.scopes`），重命名会波及存量授权与令牌作用域；
  本 change 只改能力组显示名与描述为「邀请注册」。这与「功能名统一」不冲突：
  权限 ID 是授权命名空间，不是用户面功能名。
- **保留的审计事件 ID**：`invite.create|revoke|redeem|reject`、`register.invite` 保持不变，
  因为它们是已落库的历史事实标识；展示层标签/摘要改为「邀请注册」。
- **零兼容**：不保留 `/invites`、`/api/admin/invites`、`hive invites` 别名或迁移垫片。

## Impact

- 破坏性变更：管理 API、Go CLI 命令、React canonical 路由、DTO/类型/查询键、DB 表名。
- 受影响代码：`apps/web`、`server`、`cli`、`apps/cli` 生成物、`openapi/`、README、当前 specs。
- 验证：Web typecheck/vitest；Go server tests；Go CLI tests + 生成表/覆盖；spec emit/check；
  CLI 生成漂移门；OpenSpec validate --strict。

## Non-goals

- 不改变邀请码格式、熵、归一化与核销事务语义。
- 不改变注册模式枚举、账户创建来源值与能力授予来源值。
- 不重命名权限 slug/审计事件 ID（理由见 Decisions）。
- 不修改 `openspec/changes/archive/` 历史档案，也不迁移 `attic/` 旧实现。
