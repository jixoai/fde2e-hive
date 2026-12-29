# org-management Specification

## Purpose

企业组织（orgs）的现代模型：组织实体、成员与角色、席位上限、组织能力授予与继承、组织邀请、组织级应用授权，以及原父子子账号向组织的迁移。

## ADDED Requirements

### Requirement: 组织实体与成员角色

系统 SHALL 以 `orgs` 与 `org_members` 承载企业客户（字段与唯一键见 scenario「组织表与成员表结构」）。
`orgs.owner_account_id` 是 owner 唯一真源，`role='owner'` 成员行 MUST 与之一致；owner 转移前不得降级或移出。
一个外部账号 SHALL 可属于多个组织；组织角色只影响组织内管理动作，MUST NOT 授予 Hive 管理端权限。
旧 `accounts.kind` 与 `parent_id` 子账号模型 MUST 删除。

#### Scenario: 组织表与成员表结构

- **WHEN** 检查迁移后的 schema
- **THEN** `orgs` 含 id/name/slug/status(active|suspended)/owner_account_id/seat_limit/created_by/时间戳；`org_members` 含 org_id/account_id/role(owner|admin|member)/status(active|suspended)/invited_by/joined_at/expires_at 可空/时间戳，主键 (org_id, account_id)

#### Scenario: 创建组织并成为 owner

- **WHEN** 外部人类主账号（`realm='external'`、`actor_kind='human'`）创建一个组织
- **THEN** 落库 org（owner_account_id=主账号）与 owner 角色成员行，主账号可在 accounts 用户端管理该组织；internal 账号不能成为 org owner/member

#### Scenario: 组织角色不越权

- **WHEN** 组织 owner 或 admin 尝试访问 Hive 管理端或 internal API
- **THEN** 返回 403，不建立管理会话，不泄露内部数据

#### Scenario: owner 真源一致与转移

- **WHEN** 组织 owner 转移给另一 external 成员
- **THEN** `orgs.owner_account_id` 与该成员 `role='owner'` 行同事务更新，原 owner 降为 admin 或 member，写审计

### Requirement: 组织成员与席位上限

组织成员 SHALL 占用席位并受 `org.seat_limit`（为空时回退 `SUB_ACCOUNT_LIMIT` 默认 5，范围 1–100）约束；`status='active'` 且未过期的成员占用席位，停用/离开/到期释放；组织创建者与邀请/加入 MUST 事务内获取 advisory lock 防并发超限并锁内重读计数。成员加入 SHALL 支持管理员直接添加 external 账号或通过组织邀请（`org_invitations`：id、org_id、code_hash 唯一、code_hint、目标 username/email 可空、role、template_id、expires_at、status active|revoked、used_count/max_uses、created_by）完成；pending 邀请 MUST NOT 预占席位，核销时席位已满返回 409；邀请过期/吊销/已用 MUST 拒绝兑换；邀请凭证明文只创建时一次、库内只存 sha256、过期与限流防枚举。

#### Scenario: 席位满拒绝加入

- **WHEN** 组织活跃未过期成员数已达 seat_limit 时管理员添加新成员或兑换邀请
- **THEN** 返回 409 可读错误（含上限），不新增成员，不突破上限

#### Scenario: 组织邀请加入

- **WHEN** 被邀请的外部账号兑换未过期且有效的组织邀请且席位未满
- **THEN** 建立 org_members（role 来自邀请，status=active），写审计；邀请标记已使用不可重复；重放/吊销/过期邀请被拒

#### Scenario: 并发加成员不超限

- **WHEN** 两个请求并发把成员加入同一 seat_limit=N 的已满组织
- **THEN** 仅一个成功，另一个 409，不出现超额成员

### Requirement: 组织能力授予与继承

系统 SHALL 提供 `org_capability_grants`（org_id、capability_slug、source、expires_at、granted_by，UNIQUE (org_id, capability_slug)）承载组织级能力；成员有效能力 MUST 为自身未过期直接 grants ∪ 所属 active 组织未过期 grants 的并集，同 slug 以自身行优先（沿用自身未过期优先语义），多组织取并集。向组织授予能力 MUST 校验该能力对 external realm 可授予并写审计；internal-only 能力 MUST NOT 进入 `org_capability_grants`。

#### Scenario: 成员继承组织能力

- **WHEN** 组织被授予 external 可授予能力 chat.basic，成员自身无该授权
- **THEN** 成员 `/api/auth/me` 的 capabilities 含 chat.basic 且标注来自组织继承；非成员看不到

#### Scenario: 组织继承越界能力被拒

- **WHEN** 向组织授予 internal-only 能力或组织含 external 成员却尝试授予 internal-only slug
- **THEN** 返回 400/403，不写入 org_capability_grants，写失败审计

### Requirement: 组织应用授权与模板

组织能力 SHALL 支持通过权限模板套用到 `org_capability_grants`（不覆盖成员自身 grants），并支持组织级应用授权（组织开通应用建立 `app_authorizations` 并只追加/回收该应用白名单内能力）。组织成员继承组织能力时也继承其应用访问权（按应用发布状态与 realm 规则）。

#### Scenario: 企业席位模板套到组织

- **WHEN** 管理员将「企业席位」模板套用到组织
- **THEN** 组织获得模板内 external 能力（跳过 internal-only 并记 skipped），成员继承生效，写审计含模板 id 与 diff

#### Scenario: 组织应用授权不冲掉组织基线

- **WHEN** 管理员为组织开通 Chat 应用
- **THEN** 只追加/回收 Chat 白名单内 source='app' 的能力与 active `app_authorizations`，组织模板/其它应用能力不变

### Requirement: 组织迁移自旧子账号

迁移 MUST 把存量 `kind='sub'` 及其 `parent_id` 父账号转换为组织模型：每个有子账号的父账号生成组织（父账号为 owner_account_id；父账号按回填矩阵转 `realm='external'` human），其 sub 账号加入为成员（role=member，status=active），并保留 external 可授予能力的继承等价性（父账号 external 可授予的直接 grants 复制为组织 grants；internal-only grants 留在父账号且不得进入组织，记差异审计）。迁移 MUST 可回滚 Down（迁移前备份 legacy kind/parent），并保留 `account.sub.create` 语义映射为组织成员加入审计。

#### Scenario: 旧父子关系迁移等价

- **WHEN** 迁移执行前父账号 P 有子账号 S 且 P 持有 external 可授予能力 C（如 chat.basic）、S 无直接授权
- **THEN** 迁移后 S 的有效能力仍含 C（经所属组织继承），S 为 external human 并可正常登录；P 的 internal-only 能力不出现在 org grants

#### Scenario: 外部主账号不得继承内部能力

- **WHEN** 原父账号 P 持有 internal-only 能力（如 accounts:write），迁移为组织 owner 后
- **THEN** S（组织成员）有效能力不含该能力，且 Org grants 无 internal-only 行，写差异审计
