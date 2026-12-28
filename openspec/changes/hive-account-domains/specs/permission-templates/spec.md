# permission-templates Specification

## Purpose

提供持久化的权限模板（能力包）：管理员维护模板、向员工/客户/应用/邀请一次性套用并审计；模板可共享，不引入实时权限组。

## ADDED Requirements

### Requirement: 权限模板模型与 CRUD

系统 SHALL 持久化权限模板：id、名称、描述、适用范围（internal/external/both）、能力 slug 集合（必须存在于能力目录且不越过适用范围）、种子模板标记。管理员 SHALL 可创建、编辑、删除模板；种子模板 MUST 存在（如「客户默认」「企业席位」「内部员工默认」「管理员」）并标明内置/不可删除，其中「管理员」模板 MUST NOT 可套用给非 admin 账号。模板删除或编辑 MUST 不静默改变已被套用主体的直接授权；被邀请/应用引用的模板禁止删除（409/可读提示）。

#### Scenario: 编辑模板不追溯改授权

- **WHEN** 管理员修改某模板的能力列表
- **THEN** 之前套用过该模板的主体的 `capability_grants` 保持不变，只有后续套用使用新内容，并记录模板变更审计

#### Scenario: 删除内置模板被拒

- **WHEN** 管理员尝试删除种子模板或被引用的模板
- **THEN** 返回 409/400，模板保留

### Requirement: 模板套用与批量套用

管理员 SHALL 能将模板一次性套用到单个或多个主体；套用默认**整套替换**主体直接授予（与现有 PUT capabilities 一致），套用前 MUST 有差异预览（added/removed）并可确认；另提供显式「合并追加」选项。套用 MUST 只授予该主体 realm 可授予的能力（越界拒绝或文档化裁剪），幂等写入 `capability_grants`，写审计 `permission-template.apply`（含 templateId、diff、逐项结果）。批量套用 MUST 逐主体独立事务并返回逐项结果（不做整批长事务）。

#### Scenario: 套用模板到客户

- **WHEN** 管理员将 external 范围模板套用到 external 客户
- **THEN** 该客户获得模板内全部 external 能力，原有超出模板的直接授权按整套替换语义回收（预览确认），写审计

#### Scenario: 越界能力被拒

- **WHEN** 套用模板时模板包含 external 不可授予能力
- **THEN** 明确失败或按文档化裁剪并提示，不写入 internal-only 能力

### Requirement: 模板与邀请/应用的关系

邀请注册 SHALL 可预置一个权限模板（`invite_registrations` 增加 `realm`、`template_id`）而非仅散列 slug；应用 SHALL 声明默认权限模板。兑换/开通时 MUST 以套用语义落 `capability_grants`，并在审计中记录模板 id。应用授权与模板分两层：应用开通只追加/回收该应用白名单内的能力，不冲掉其它应用或模板基线。

#### Scenario: 邀请预置模板

- **WHEN** 邀请注册选择权限模板并兑换
- **THEN** 新账号获得模板能力，审计记录模板 id 与兑换事件

### Requirement: 权限模板管理边界

权限模板管理 API MUST 仅 internal admin 可用（不得授予给普通账号或 external），且模板内不得包含操作者自身没有的能力；模板管理页 SHALL 放在管理组公共区（员工/客户/应用/邀请均可引用），页面 MUST 覆盖五态、移动端、能力门 `can(...)`。

#### Scenario: 非管理员不可见

- **WHEN** 非 admin 或 external 用户访问权限模板页或 API
- **THEN** 页面显示权限不足态，API 返回 403
