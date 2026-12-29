# permission-templates Specification

## Purpose

提供持久化的权限模板（能力包）：管理员维护模板、向主体或组织一次性套用并审计；模板可被邀请/应用引用，不引入实时权限组。

## ADDED Requirements

### Requirement: 权限模板模型与 CRUD

系统 SHALL 持久化 `permission_templates`（id、name、description、scope internal|external|both、slugs、builtin、created_by/at、updated_at）；slugs MUST 存在于能力目录且不超过 scope 可授予范围。管理员 SHALL 可 CRUD；种子模板 MUST 存在（客户默认、企业席位、内部员工默认、管理员）且不可删除，其中「管理员」MUST NOT 套用给非 admin。编辑模板 MUST NOT 追溯改变已套用主体/组织的既有 grants；被邀请或应用引用的模板禁止删除（409）。

#### Scenario: 编辑模板不追溯改授权

- **WHEN** 管理员修改某模板的能力列表
- **THEN** 之前套用过该模板的主体或组织的 grants 保持不变，只有后续套用使用新内容，并记录模板变更审计

#### Scenario: 删除内置或引用中模板被拒

- **WHEN** 管理员尝试删除种子模板或被邀请/应用引用的模板
- **THEN** 返回 409，模板保留，写失败审计

### Requirement: 模板套用（主体与组织）

管理员 SHALL 能把模板套用到单个或多个主体，或套用到组织：主体套用默认整套替换其直接 `capability_grants`，套用前 MUST 返回差异预览（added/removed）并经确认，另提供显式「合并追加」；组织套用 MUST 写入 `org_capability_grants` 且 MUST NOT 覆盖成员自身 grants。套用 MUST 只授予目标 realm 可授予的能力，幂等写入并写 `permission-template.apply` 审计（templateId、diff、逐项结果）。

#### Scenario: 模板套用整套替换

- **WHEN** 管理员预览确认后将模板整套套用到某主体
- **THEN** 该主体直接 grants 与模板一致，原有超出模板的直接授权按预览回收，写审计

#### Scenario: 组织套用不覆盖成员自身授权

- **WHEN** 管理员将「企业席位」模板套用到组织
- **THEN** 模板能力写入 `org_capability_grants`；成员既有自身直接 grants 保持不变，有效能力取并集

#### Scenario: 合并追加

- **WHEN** 管理员显式选择「合并追加」套用模板
- **THEN** 模板能力追加到既有 grants，原有未列出能力不被回收

### Requirement: 模板与邀请/应用关系

邀请注册 SHALL 可引用模板 id（`invite_registrations` 增 `realm`、`template_id`、`org_id`）；组织邀请可携带模板与 org 写入组织 grants。应用 SHALL 声明默认权限模板。兑换或开通时 MUST 以套用语义（默认整替、组织落 org grants）落地并在审计记录模板 id；应用授权只追加/回收本应用白名单能力，不冲掉模板或组织基线。

#### Scenario: 邀请预置模板

- **WHEN** 邀请注册选择权限模板并兑换
- **THEN** 新账号或组织成员按模板获得能力，审计记录模板 id 与兑换事件

#### Scenario: 组织邀请引用模板

- **WHEN** 组织邀请携带模板 id 且受邀成员兑换
- **THEN** 模板能力写入该组织 `org_capability_grants`，成员继承生效

### Requirement: 权限模板管理边界

权限模板管理 API MUST 仅 `realm='internal'` 且 `role='admin'` 可用（普通账号与 external 不可用），且模板内 MUST NOT 包含操作者自身没有的能力（创建/编辑校验拒绝越权 slug）；模板管理页 SHALL 放管理组公共区，覆盖五态、移动端与 `can(...)` 能力门。

#### Scenario: 非管理员不可见

- **WHEN** 非 admin 或 external 用户访问权限模板页或 API
- **THEN** 页面显示权限不足态，API 返回 403

#### Scenario: 模板不能包含操作者没有的能力

- **WHEN** 管理员创建或编辑模板，slugs 含其自身未持有的能力
- **THEN** 返回 400/403，不保存，写失败审计
