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
- **THEN** `orgs` 含 id/name/slug/status(active|suspended|dissolved)/owner_account_id/seat_limit/created_by/dissolved_at 可空/dissolved_by 可空/时间戳；`org_members` 含 org_id/account_id/role(owner|admin|member)/status(active|suspended)/invited_by/joined_at/expires_at 可空/时间戳，主键 (org_id, account_id)；`status` 只允许 active/suspended（解散后成员行被移除或置 suspended）

#### Scenario: 创建组织并成为 owner

- **WHEN** 外部人类主账号（`realm='external'`、`actor_kind='human'`）创建一个组织
- **THEN** 落库 org（owner_account_id=主账号）与 owner 角色成员行，主账号可在 accounts 用户端管理该组织；internal 账号不能成为 org owner/member

#### Scenario: 组织角色不越权

- **WHEN** 组织 owner 或 admin 尝试访问 Hive 管理端或 internal API
- **THEN** 返回 403，不建立管理会话，不泄露内部数据

#### Scenario: owner 真源一致与转移

- **WHEN** 组织 owner 转移给另一 external 成员
- **THEN** `orgs.owner_account_id` 与该成员 `role='owner'` 行同事务更新，原 owner 降为 admin 或 member，写审计

### Requirement: 组织创建与个人升级为企业

external 人类账号 SHALL 可创建组织并立即成为 owner（无需改变账号类型：账号仍为 `realm='external'`、
`actor_kind='human'`，只新增 owner 成员关系；一个账号可同时拥有/属于多个组织）。个人→企业＝创建组织，
不是账号类型切换。非 owner 成员 SHALL 可退出组织并释放席位；owner 不可直接退出，MUST 先转移 owner 或解散。

#### Scenario: 个人账号创建组织即成为 owner

- **WHEN** external 人类账号 A 在 accounts 创建组织「远山设计」
- **THEN** 落库 org（owner_account_id=A，status=active）与 A 的 owner 成员行；A 的账号类型不变，仍为 external human；
  管理端客户列表中该账号因拥有/属于 active 组织显示为企业客户

#### Scenario: 成员退出组织

- **WHEN** 非 owner 成员在 accounts 组织设置中选择退出
- **THEN** 该成员 org_members 行被移除（释放席位），其自身 grants 不变、不再继承组织 grants 与应用授权；
  owner 尝试退出返回 400 并提示先转移 owner 或解散

### Requirement: 组织解散与管理员停用

组织 owner SHALL 能解散组织（键入组织名确认）：解散 MUST 同事务把 org 置 `status='dissolved'` 并记
`dissolved_at/dissolved_by`、移除全部成员、吊销全部组织邀请、停止组织 grants 继承、回收组织级
`app_authorizations`（释放席位），写审计；slug 可重新使用，dissolved 不可恢复，成员个人 grants 不受影响。
管理员 SHALL 能停用/恢复 active 组织（`status='suspended'`）：suspended 期间成员保留但组织 grants/应用授权
暂停生效、邀请不可核销、席位冻结；dissolved 不可恢复。解散 MUST 仅由 owner 执行（管理员不可解散，仅停用/恢复；紧急风险可封禁 owner 账号）。

#### Scenario: owner 解散组织

- **WHEN** owner 键入组织名确认解散组织
- **THEN** org 置 status='dissolved'、记录 dissolved_at/dissolved_by；成员关系与邀请失效、组织 grants 与组织级
  应用授权停止生效并回收、席位释放，写审计；成员个人 grants 不变；owner 若无其它 active 组织则回到个人客户

#### Scenario: 管理员停用与恢复组织

- **WHEN** 管理员停用/恢复 active 组织
- **THEN** status 在 suspended 与 active 间切换；suspended 期间组织 grants/应用授权暂停生效、邀请不可核销、
  不可新增成员；dissolved 组织不可恢复

### Requirement: 组织迁移自旧子账号

迁移 MUST 把存量 `kind='sub'` 及其 `parent_id` 父账号转换为组织模型：每个有子账号的父账号生成组织（父账号为 owner_account_id；父账号按回填矩阵转 `realm='external'` human），其 sub 账号加入为成员（role=member，status=active），并保留 external 可授予能力的继承等价性（父账号 external 可授予的直接 grants 复制为组织 grants；internal-only grants 留在父账号且不得进入组织，记差异审计）。迁移 MUST 可回滚 Down（迁移前备份 legacy kind/parent），并保留 `account.sub.create` 语义映射为组织成员加入审计。

#### Scenario: 旧父子关系迁移等价

- **WHEN** 迁移执行前父账号 P 有子账号 S 且 P 持有 external 可授予能力 C（如 chat.basic）、S 无直接授权
- **THEN** 迁移后 S 的有效能力仍含 C（经所属组织继承），S 为 external human 并可正常登录；P 的 internal-only 能力不出现在 org grants

#### Scenario: 外部主账号不得继承内部能力

- **WHEN** 原父账号 P 持有 internal-only 能力（如 accounts:write），迁移为组织 owner 后
- **THEN** S（组织成员）有效能力不含该能力，且 Org grants 无 internal-only 行，写差异审计
