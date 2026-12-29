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
- **THEN** `orgs` 含 id/name/slug/status(active|suspended|dissolved)/owner_account_id/seat_limit/created_by/dissolved_at 可空/dissolved_by 可空/时间戳；`org_members` 含 org_id/account_id/role(owner|admin|member)/status(active|suspended)/invited_by/joined_at/expires_at 可空/时间戳，主键 (org_id, account_id)；`org_creation_requests` 含 id/requester_account_id/name/note/status(pending|approved|rejected|withdrawn)/reviewed_by/reviewed_at/reject_reason/org_id/时间戳，同账号至多一条 pending（部分唯一索引）；创建组织时 `seat_limit` 默认 5（范围 1–100）

#### Scenario: 管理员直接创建组织（已审核）

- **WHEN** Hive 管理员为 external 人类账号 A 直接创建组织
- **THEN** 落库 org（owner_account_id=A、seat_limit 默认 5）与 owner 成员行，A 可在 accounts 用户端管理该组织；internal 账号不能成为 org owner/member

#### Scenario: 组织角色不越权

- **WHEN** 组织 owner 或 admin 尝试访问 Hive 管理端或 internal API
- **THEN** 返回 403，不建立管理会话，不泄露内部数据

#### Scenario: owner 真源一致与转移

- **WHEN** 组织 owner 转移给另一 external 成员
- **THEN** `orgs.owner_account_id` 与该成员 `role='owner'` 行同事务更新，原 owner 降为 admin 或 member，写审计

### Requirement: 组织创建申请与管理员审核

external 人类账号 MUST NOT 自助创建 active 组织：创建组织 MUST 走管理员审核。用户提交创建申请
（组织名称 + 可选用途说明）落 `org_creation_requests(status pending|approved|rejected|withdrawn)`，
同一账号同时最多一条 pending；管理员审核批准 MUST 同事务创建 active org（owner_account_id=申请人、
owner 成员行、`seat_limit` 默认 5）并写审计；拒绝 MUST 记录原因并写审计；申请人可撤销待审核申请。
管理员直接创建组织（`POST /api/admin/orgs`）视为已审核，同样套用默认席位上限。个人→企业＝申请并
获批创建组织，账号类型不变（仍为 `realm='external'`、`actor_kind='human'`）。

#### Scenario: 提交创建组织申请

- **WHEN** external 人类账号 A 提交创建组织申请（名称「远山设计」+ 可选说明）
- **THEN** 落库 org_creation_requests（status=pending, requester_account_id=A），返回「审核中」；
  A 此时尚无 active 组织；同账号再次提交返回 409

#### Scenario: 管理员批准创建申请

- **WHEN** Hive 管理员批准 A 的创建申请
- **THEN** 同事务建立 org（status=active、owner_account_id=A、seat_limit 默认 5、created_from request）
  + A 的 owner 成员行，request 置 approved 并关联 org_id，写审计；A 在 accounts 成为企业客户与 owner

#### Scenario: 管理员拒绝创建申请

- **WHEN** Hive 管理员拒绝创建申请并填写原因
- **THEN** request 置 rejected 并记录 reject_reason，不创建 org，写审计；A 收到可读拒绝原因并可重新申请

#### Scenario: 申请人撤销待审核申请

- **WHEN** A 撤销自己的 pending 申请
- **THEN** request 置 withdrawn，不可再被批准；A 可重新提交

#### Scenario: 直接自助创建被拒

- **WHEN** external 账号尝试调用直接创建组织入口（不经过申请审核）
- **THEN** 返回 403/404（不提供自助建组织接口），引导走创建申请

### Requirement: 个人升级企业的路径

外部个人账号成为企业客户（拥有组织）MUST 仅通过「创建组织申请获批」或「加入既有组织成为成员」；
账号本身仍是 `realm='external'`、`actor_kind='human'`，不发生账号类型切换。非 owner 成员 SHALL
可退出组织并释放席位；owner 不可直接退出，MUST 先转移 owner 或解散。

#### Scenario: 个人账号获批后成为 owner

- **WHEN** external 人类账号 A 的创建申请获批
- **THEN** A 的账号类型不变，仍为 external human；管理端客户列表中 A 因拥有 active 组织显示为企业客户；
  A 可进入 accounts「我的组织」管理（成员与席位/邀请/应用/设置）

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
