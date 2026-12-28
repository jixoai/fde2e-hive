# customer-management Specification

## Purpose

管理外部 realm 的客户账号与客户组织：支持散户与企业、企业席位（子账号）、客户模板套用、线索转客户以及外部注册策略。

## ADDED Requirements

### Requirement: 客户列表与散户/企业

外部客户 SHALL 出现在「客户管理」列表，可按类型（个人 / 企业）、状态、应用授权、搜索筛选。客户账号 MUST 与内部员工列表隔离。企业客户 SHALL 具备企业实体（`orgs`）与主账号（`org.owner_account_id` 且为 external human personal），可拥有多个企业席位。

#### Scenario: 区分散户与企业客户

- **WHEN** 管理员查看客户列表
- **THEN** 可区分个人客户与企业客户，企业客户显示主账号与席位数，不出现 internal 员工

#### Scenario: 外部客户不可进入员工列表

- **WHEN** 管理员在员工列表搜索某客户用户名
- **THEN** 员工列表不返回该客户

### Requirement: 企业席位（子账号）

系统 SHALL 支持企业主账号开通子账号作为企业席位，沿用 `account_kind='sub'` + `parentAccountId` 关系与能力继承语义；席位 SHALL 归属 external realm，父账号 MUST 为 external 企业主账号。子账号 SHALL NOT 再开子账号。

#### Scenario: 企业主账号开通席位

- **WHEN** 企业主账号在客户域开通一个子账号席位
- **THEN** 子账号落库为 external realm、account_kind=sub、parent=主账号，返回一次性初始密码并强制首登改密

#### Scenario: 内部账号不能作为客户席位父账号

- **WHEN** 尝试以 internal 员工账号作为 external 子账号的父账号
- **THEN** 请求被拒，不创建账号

### Requirement: 客户模板与应用授权

客户管理 SHALL 支持为客户套用权限模板（v1 使用「客户默认」等种子模板）并查看其应用授权（启用中的 public/beta 应用）；模板套用 MUST 显式写入 `capability_grants` 并写审计。应用授权与模板分两层：应用开通只追加/回收该应用白名单能力，模板是主体基线。

#### Scenario: 新客户套用默认模板

- **WHEN** 管理员将「客户默认」模板套用到 external 客户
- **THEN** 该客户获得模板内的 external 可授予能力，应用授权可见，写审计

### Requirement: 线索转客户

客户管理 SHALL 支持把联系线索标记/关联为客户，并保留来源线索 id（新增关联字段/表）；转客户 SHALL 明确开户路径（创建 external 客户并可选发送邀请/生成初始密码，记录 created_via 与来源线索 id）；MUST NOT 改变 contact-hub 的收件箱与订阅模型。

#### Scenario: 线索转客户

- **WHEN** 管理员从联系线索选择一个线索转为客户
- **THEN** 创建或关联一个 external 客户记录并保留来源线索 id；原线索与订阅行为不变

### Requirement: 外部注册策略

外部注册 SHALL 使用独立于内部员工邀请策略的注册策略（如 open-on-accounts / invite / closed），新外部账号 MUST 落 realm=external、actor_kind=human，且默认应用能力来自客户模板，不得获得 internal 能力或工作邮箱。邀请表需增加 realm/template_id 支持外部邀请。

#### Scenario: 外部开放注册

- **WHEN** 外部注册策略为 open 且访客在 accounts.fde2e.com 完成注册
- **THEN** 建号 realm=external、actor_kind=human、createdVia 可审计，默认获得客户模板能力；无工作邮箱自动开通
