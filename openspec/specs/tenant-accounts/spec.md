# tenant-accounts Specification

## Purpose
TBD - created by archiving change tenant-domains-and-site-worker. Update Purpose after archive.

## Requirements

### Requirement: 子账号开通

系统 SHALL 将原子账号模型收敛为企业组织成员/席位：企业成员由 `org_members`（org_id、account_id、role owner|admin|member、status active|invited|suspended）承载，不再有 `kind=sub` 与 `parent_id` 父子账号。原 `POST /api/accounts/sub` MUST 按 Alpha 零兼容收敛为组织成员/席位 API（如 `POST /api/orgs/:orgId/members` 与组织邀请）；新增成员 MUST 为 `realm='external'`、`actor_kind='human'` 账号，用户名规则不变（小写归一、`^[a-z0-9]{3,30}$`、保留字拒绝、不可改），初始密码一次性并强制首登改密。成员 SHALL 受组织 `seat_limit`（回退 `SUB_ACCOUNT_LIMIT`）约束；成员不再存在嵌套开通。内部员工账号 MUST NOT 作为外部组织席位成员。

#### Scenario: 主账号给自己开子账号

- **WHEN** 已登录 external 组织 owner（或 org admin）提交合法用户名到组织成员 API（`POST /api/orgs/:orgId/members` 或组织邀请兑换）
- **THEN** 创建或加入 external human 账号并写入 `org_members`（role 来自请求/邀请、status=active）、返回一次性初始密码、`mustChangePassword=true`，写组织成员加入与 `account.sub.create` 语义映射审计

#### Scenario: 越权与嵌套拒绝

- **WHEN** 非 admin 账号向他人组织添加成员、组织 member 尝试添加成员、成员尝试再开成员，或目标不是 external 账号/组织
- **THEN** 返回 403/400，不建号或不建成员关系，不产生审计成功事件；组织角色 MUST NOT 换取 Hive 管理端权限

#### Scenario: 配置上限

- **WHEN** 组织活跃成员数（含席位占用）已达到 `org.seat_limit`（为空回退 `SUB_ACCOUNT_LIMIT`）
- **THEN** 开通被拒（409，响应含上限），不得因并发请求突破上限

### Requirement: 子账号列表与可见性

系统 SHALL 提供组织成员列表 API（旧 `GET /api/accounts/sub` 收敛）：管理员可查看全部组织或按组织过滤成员；组织 owner/admin 只能查看本组织成员；组织 role=member 与无组织关系的账号 SHALL NOT 查看成员列表。响应含组织信息、席位上限与成员角色/状态。

#### Scenario: 可见范围

- **WHEN** 组织 owner 请求本组织成员列表
- **THEN** 仅返回本组织 `org_members`（含角色、状态与席位占用），响应含组织与席位上限；不返回其他组织成员

### Requirement: 能力继承与有效能力（can 语义）

系统 SHALL 区分「直接分配能力」与「有效能力」：账号有效能力 ＝ 自身未过期直接 `capability_grants` ∪ 所属 status=active 组织未过期 `org_capability_grants`；同 slug 以自身未过期行优先（自身过期不覆盖组织行），账号属多组织时取并集。`GET /api/auth/me` SHALL 返回有效能力并标注是否继承自组织（`inherited from org`）；前端 SHALL 以 `can(capability)` 统一判断，不依赖账号类型分支。组织角色 MUST NOT 参与能力判定或授予管理端权限。

#### Scenario: 子账号继承父能力

- **WHEN** 组织被授予 `chat.basic`，组织成员未被单独授予
- **THEN** 成员 `/api/auth/me` 的 `capabilities` 含 `chat.basic` 且标注 `inherited from org`

#### Scenario: 同名覆盖

- **WHEN** 组织成员自身与所属组织都持有 `chat.basic` 且自身行未过期
- **THEN** 成员有效能力中该能力标记为非继承（自身行优先）

#### Scenario: 多组织并集

- **WHEN** 账号同时属于两个 active 组织，分别被授予不同能力
- **THEN** 有效能力为两个组织能力的并集；非 active 组织或已过期 grants 不计入

### Requirement: 能力整套分配 API

系统 SHALL 提供 `GET/PUT /api/admin/accounts/:id/capabilities`：GET 返回直接分配（含过期）与有效能力（含组织继承来源）；PUT 以整套替换语义幂等写入直接 grants（未列出的直接能力被回收、列出的被授予/更新），并逐项落 `capability.grant`/`capability.revoke` 审计。组织级能力 SHALL 由组织 grants API/权限模板套用写入 `org_capability_grants`，MUST NOT 覆盖成员自身 grants。能力数据与事件 MUST NOT 包含价格字段。

#### Scenario: 整套替换幂等

- **WHEN** 管理员以 `[a, b]` PUT，随后再次以 `[a, b]` PUT
- **THEN** 两次结果一致（`a/b` 存在、其余直接能力被回收），重复请求不产生重复行；组织继承能力不受影响

#### Scenario: 非管理员拒绝

- **WHEN** 非 admin 会话（含 external 账号或组织 role）调用能力管理接口
- **THEN** 403，且不修改任何能力
