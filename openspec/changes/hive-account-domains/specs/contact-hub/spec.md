# contact-hub Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 后台必须使用 Hive 会话与管理员权限

联系线索列表、状态流转、CSV 导出、订阅管理与实时事件流 MUST 使用 Hive 既有
session/CSRF/审计，不得再引入独立 admin token。权限 MUST 能力化：`contact:read`
允许列表/导出/订阅查看/事件流，`contact:write` 配合 read 允许状态流转，
`contact:manage` 配合 read 允许订阅新增/停用；admin MUST 直通，普通 internal 账号 MUST 按有效
能力判定——自身未过期直接 grants 与所属 active 组织的未过期 `org_capability_grants` 的并集，
同 slug 以自身未过期优先、多组织取并集。`contact:*` 为 internal-only 能力（`realm_scope='internal'`），
external 客户 MUST NOT 被授予或经组织继承 `contact:*`，也不得访问 `/api/admin/contact/*`；
组织角色 MUST NOT 参与判定或换取管理端权限。页面入口与动作 MUST 使用
`can("contact:*")`/`CapabilityGate`，后端 MUST 对每个端点再次校验（fail-closed）。
管理响应 MUST `Cache-Control: no-store`；导出 MUST 为 18 列并中和公式/CR。

#### Scenario: 能力委派

- **WHEN** 管理员给某 internal 账号授予 `contact:read` + `contact:write`（不授予 manage）
- **THEN** 该账号可进入 `/contact`、查看/导出线索并改状态，但看不到订阅管理写操作；
  external 账号即使被组织授予同 slug 请求也会被 403 拒绝（internal-only 能力不可授予 external）

#### Scenario: 非授权访问

- **WHEN** 未登录、非 admin 且有效能力不含 `contact:read` 的账号，或任意 external 账号请求 `/api/admin/contact/submissions`
- **THEN** 返回 401/403，且不返回任何线索数据
