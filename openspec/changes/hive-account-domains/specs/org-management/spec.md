# org-management Specification

## Purpose

企业组织（orgs）的现代模型：组织实体、成员与角色、席位上限、组织能力授予与继承、组织邀请、组织级应用授权，以及原父子子账号向组织的迁移。

## ADDED Requirements

### Requirement: 组织实体与成员角色

系统 SHALL 以 `orgs`（id、name、slug、status active|suspended、owner_account_id、seat_limit、created_by、时间戳）和 `org_members`（org_id、account_id、role owner|admin|member、status active|invited|suspended、invited_by、joined_at，UNIQUE org_id+account_id）承载企业客户。一个外部账号 SHALL 可属于多个组织；组织角色只影响组织内管理动作，MUST NOT 授予 Hive 管理端权限或绕过 realm 边界。旧 `accounts.kind` 与 `parent_id` 子账号模型 MUST 删除，企业成员一律由 org_members 表达。

#### Scenario: 创建组织并成为 owner

- **WHEN** 外部企业主账号创建一个组织
- **THEN** 落库 org（owner_account_id=主账号）与 owner 角色成员行，主账号可在 accounts 用户端管理该组织

#### Scenario: 组织角色不越权

- **WHEN** 组织 owner 或 admin 尝试访问 Hive 管理端或 internal API
- **THEN** 返回 403，不建立管理会话，不泄露内部数据

### Requirement: 组织成员与席位上限

组织成员 SHALL 占用席位并受 `org.seat_limit`（为空时回退 `SUB_ACCOUNT_LIMIT` 默认 5，范围 1–100）约束；组织创建者与邀请/加入必须事务内获取 advisory lock 防并发超限；离开/停用/过期成员释放席位。成员加入 SHALL 支持管理员直接添加 external 账号或通过组织邀请（`org_invitations`：目标、role、expires_at、used/revoked、归组织）完成；邀请过期/吊销/已用 MUST 拒绝兑换。

#### Scenario: 席位满拒绝加入

- **WHEN** 组织活跃成员数已达 seat_limit 时管理员添加新成员或兑换邀请
- **THEN** 返回 409 可读错误（含上限），不新增成员，不突破上限

#### Scenario: 组织邀请加入

- **WHEN** 被邀请的外部账号兑换未过期且有效的组织邀请
- **THEN** 建立 org_members（role 来自邀请，status=active），写审计；邀请标记已使用不可重复

### Requirement: 组织能力授予与继承

系统 SHALL 提供 `org_capability_grants`（org_id、capability_slug、source、expires_at、granted_by）承载组织级能力；成员有效能力 MUST 为自身未过期直接 grants ∪ 所属 active 组织未过期 grants 的并集，同 slug 以自身行优先（沿用自身未过期优先语义），多组织取并集。向组织授予能力 MUST 校验该能力对 external realm 可授予并写审计。

#### Scenario: 成员继承组织能力

- **WHEN** 组织被授予 external 可授予能力 chat.basic，成员自身无该授权
- **THEN** 成员 `/api/auth/me` 的 capabilities 含 chat.basic 且标注来自组织继承；非成员看不到

#### Scenario: 组织继承越界能力被拒

- **WHEN** 向组织授予 internal-only 能力
- **THEN** 返回 400/403，不写入 org_capability_grants，写失败审计

### Requirement: 组织应用授权与模板

组织能力 SHALL 支持通过权限模板套用到 `org_capability_grants`（不覆盖成员自身 grants），并支持组织级应用授权（组织开通应用只追加/回收该应用白名单内能力）。组织成员继承组织能力时也继承其应用访问权（按应用发布状态与 realm 规则）。

#### Scenario: 企业席位模板套到组织

- **WHEN** 管理员将「企业席位」模板套用到组织
- **THEN** 组织获得模板内 external 能力，成员继承生效，写审计含模板 id 与 diff

### Requirement: 组织迁移自旧子账号

迁移 MUST 把存量 `kind='sub'` 及其 `parent_id` 父账号转换为组织模型：每个有子账号的父账号生成组织（父账号为 owner_account_id），其 sub 账号加入为成员（role=member，status=active），并保留原能力继承等价性（父账号原直接能力迁移为组织 grants 或父账号 grants，按测试验证有效能力等价）。迁移 MUST 可回滚 Down，并保留 `account.sub.create` 语义映射为组织成员加入审计。

#### Scenario: 旧父子关系迁移等价

- **WHEN** 迁移执行前父账号 P 有子账号 S 且 P 持有能力 C、S 无直接授权
- **THEN** 迁移后 S 的有效能力仍含 C（经所属组织继承），子账号账号名为 external human 并可正常登录
