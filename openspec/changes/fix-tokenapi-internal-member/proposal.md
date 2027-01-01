# Proposal: fix-tokenapi-internal-member

## Why

生产 Hive 的 Token API 在 `hive-account-domains` 重构（2026-12-30）后完全不可用：成员登录
`POST /api/token-api/member/login` 与成员 WS 握手都把成员账号强制要求为
`realm='external'` 且属于访问属主担任 owner/admin 的 active 组织。但存量 `token_api_codes`
（`kind='member'`）中，管理员启用的内部 human 账号（`realm='internal'`、无组织成员关系）
是合法历史数据——生产库现有 2 条 active member access 均指向 internal human 账号；重构后
登录/WS 全部 403 `org_membership_invalid`，Token API 桌面端无法连接。

同时成员创建允许管理员启用任意 active 账号（包括 agent），与登录门不一致。本 change 让
成员账号资格在创建、登录、WS 三处使用同一口径：只允许 human；internal human 由管理员启用
时无需组织关系；external human 仍必须满足组织成员校验；agent 一律拒绝。

## What Changes

1. 新增 `tokenAPIMemberAccountAllowed(realm, actorKind, memberInOwnerOrg)`：
   - `actorKind != "human"` → 拒绝；
   - `realm == "internal"` → 允许（管理员启用的内部员工/自用账号，不要求组织关系）；
   - `realm == "external"` → 仅 `memberInOwnerOrg` 为真时允许（active 且未过期的组织成员，
     组织 active，访问属主为 owner/admin 或内部 admin）。
2. `tokenAPIMemberLogin` 与 `tokenAPIWSBindMemberSession` 改用该 helper；外部组织成员失效
   仍写 `token-api.member.gate.denied` 审计并返回可读错误。
3. `tokenAPICreateMember` 对所有管理员/非管理员统一拒绝 `actor_kind != "human"` 的目标；
   非管理员仍要求 external human 且属于其 owner/admin 的组织。
4. 测试：新增 `TestTokenAPIMemberInternalHumanAccountLoginAndWS`（管理员启用 internal human
   无组织成员 → member/login 200 + WS welcome；internal agent 创建 400）；既有外部组织成员
   失效与管理员/组织管理员路径回归保持通过。
5. 规格：更新 `openspec/specs/token-api/spec.md` 的成员资格与映射要求/场景。

## Capabilities

### Modified Capabilities
- `token-api`: 成员账号必须为 human；管理员可启用 internal human（不要求组织关系）；external
  成员必须保持有效组织成员关系；agent 不可作为成员启用。

## Impact

- 后端：`server/internal/httpapi/tokenapi_members.go`（创建资格 + 登录门 helper）、
  `server/internal/httpapi/tokenapi_ws.go`（WS 门 helper）、`tokenapi_members_test.go`。
- 规格：`openspec/specs/token-api/spec.md`。
- 部署：需重新构建并发布 Hive API 镜像；无数据库迁移（现有 member 行无需改写）。

## Non-Goals

- 不把 internal human 账号转换为 external，也不改写现有 `token_api_codes` 数据。
- 不放宽 agent 或非 human 账号；不改变 external 组织成员校验与停服/应用门策略。
