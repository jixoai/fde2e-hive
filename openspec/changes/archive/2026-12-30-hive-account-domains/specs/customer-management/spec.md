# customer-management Specification

## Purpose

管理外部 realm（external）的客户账号与客户组织视图：散户与企业客户列表、企业组织归属与席位汇总（组织/成员/角色/席位细则由 org-management 承载）、客户模板与应用授权、线索转客户以及外部注册策略。

## ADDED Requirements

### Requirement: 客户列表与散户/企业

外部客户 SHALL 出现在「客户管理」列表，可按类型（个人散户 / 企业）、状态、应用授权、所属组织、搜索筛选。客户账号 MUST 仅含 realm=external 且与内部员工列表隔离。企业客户 SHALL 以组织（orgs）实体呈现，显示组织、主账号/owner、席位数、组织授权与应用授权；组织、成员、角色与席位细则由 org-management 承载。

#### Scenario: 区分散户与企业客户

- **WHEN** 管理员查看客户列表
- **THEN** 可区分个人客户与企业客户，企业客户显示组织、主账号、席位与授权信息，不出现 internal 员工；**判据定稿**：账号拥有或属于至少一个非 dissolved 组织即列为企业客户（并展示组织链接），否则为个人客户（散户）

#### Scenario: 个人创建组织后自动列为企业客户

- **WHEN** 原个人客户账号 A 在 accounts 创建组织或接受组织邀请并加入
- **THEN** A 的账号仍是 external human（不切换账号类型），管理端客户列表中 A 出现企业客户标记与所属/拥有组织；组织解散后 A 若无其它非 dissolved 组织则回落到个人客户

#### Scenario: 外部客户不可进入员工列表

- **WHEN** 管理员在员工列表搜索某客户用户名
- **THEN** 员工列表不返回该客户

### Requirement: 企业客户组织归属视图

客户管理 SHALL 展示外部客户的企业组织归属与席位汇总（组织状态、owner、活跃成员数/`seat_limit`、主账号）；企业席位创建/邀请/角色/移除等成员治理 MUST 由 org-management 承担，客户管理 MUST NOT 保留旧 `account_kind='sub'`/`parentAccountId` 父子模型或覆盖组织规则。一个外部账号可属于多个组织，列表与详情 MUST 按组织分别展示归属。

#### Scenario: 企业客户显示组织与席位

- **WHEN** 管理员查看企业客户详情
- **THEN** 显示其所属组织、owner、活跃席位/席位上限与组织授权，不出现旧子账号字段

#### Scenario: 旧子账号字段不再返回

- **WHEN** 管理员读取任一客户详情
- **THEN** 响应不含 `kind`/`parentAccountId` 旧父子字段，企业关系仅以组织与成员视图表达

### Requirement: 客户模板与应用授权

客户管理 SHALL 支持为客户或企业组织套用权限模板（v1 使用「客户默认」「企业席位」等种子模板，套用规则见 permission-templates）并查看其应用授权（按应用发布状态 public_on/beta 可见可授权，internal_only 不可授予）；模板套用 MUST 显式写入 `capability_grants` 或 `org_capability_grants` 并写审计。应用授权与模板分两层：应用开通只追加/回收本应用白名单能力，模板/组织基线不被冲掉。

#### Scenario: 新客户套用默认模板

- **WHEN** 管理员将「客户默认」模板套用到 external 客户
- **THEN** 该客户获得模板内的 external 可授予能力，应用授权可见，写审计

### Requirement: 线索转客户

客户管理 SHALL 支持把联系线索标记/关联为客户并保留来源线索 id（新增关联字段/关系表，不改 contact-hub 收件箱与订阅模型）；转客户 SHALL 提供开户路径（创建 external 客户，可选发送邀请或生成初始密码，记录 created_via 与来源线索 id）并写审计。已开户线索 MUST 不重复创建账号，关联操作幂等。

#### Scenario: 线索转客户

- **WHEN** 管理员从联系线索选择一个线索转为客户
- **THEN** 创建或关联一个 external 客户并保留来源线索 id；原线索与订阅行为不变

#### Scenario: 重复转客户幂等

- **WHEN** 管理员对已关联客户的线索再次执行转客户
- **THEN** 不重复创建账号，保留原关联并返回对应客户

### Requirement: 外部注册策略

外部注册 SHALL 使用独立于内部员工邀请策略的注册策略（`open` / `invite` / `closed`，可配置）；新外部账号 MUST 落 realm=external、actor_kind=human，默认能力来自「客户默认」模板，MUST NOT 获得 internal 能力或工作邮箱。邀请注册表扩展 `realm`、`template_id`、`org_id` 以支持外部邀请；internal 员工 MUST NOT 通过外部注册入口建号。

#### Scenario: 外部开放注册

- **WHEN** 外部注册策略为 open 且访客在 accounts.fde2e.com 完成注册
- **THEN** 建号 realm=external、actor_kind=human、createdVia 可审计，默认获得客户模板能力；不自动开通工作邮箱
