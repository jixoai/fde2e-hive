# employee-management Specification

## Purpose
管理内部 realm 的员工目录：统一人类员工与 AI 员工主体，支持角色、状态、凭证重置与管理动作；AI 员工仅限 internal realm 可创建。

## Requirements

### Requirement: 员工列表与主体区分

管理端 SHALL 提供员工列表，包含 internal realm 的 human 与 agent 账号，可按 actor_kind、role、状态、搜索筛选，分页稳定；列表 MUST 明确展示主体类型（人类 / AI 员工）与角色，不混入 external 客户。

#### Scenario: 按主体类型筛选

- **WHEN** 管理员筛选 actor_kind=agent
- **THEN** 仅返回 internal realm 的 AI 员工，分页与总数准确，不返回 human 或 external 账号

#### Scenario: 客户不出现在员工列表

- **WHEN** 管理员打开员工列表
- **THEN** 列表不包含 realm=external 的客户账号

### Requirement: 员工创建与邀请

管理员 SHALL 可在 internal realm 创建人类员工与 AI 员工账号；创建 MUST 记录创建者、主体类型、初始凭证（一次性展示、首登强改密）并写审计。邀请注册 SHALL 仅用于 internal 员工邀请，MUST NOT 提供公网自助注册。`actor_kind` 作为法律/社会身份标记：human 员工可填写社会身份与联系方式（可选、不做强制校验），agent 员工默认无此类字段。

#### Scenario: 创建 AI 员工

- **WHEN** 管理员在 internal realm 创建 actor_kind=agent 的员工
- **THEN** 返回一次性初始密码，账号状态 active，写创建审计；普通用户与外部客户均不可创建

#### Scenario: 创建人类员工

- **WHEN** 管理员创建人类员工
- **THEN** 返回一次性初始密码、mustChangePassword=true，可保存可空的社会身份/联系方式字段并脱敏展示

### Requirement: 统一凭证与身份约束

人类员工与 AI 员工 SHALL 使用同一套账号凭证登录机制（用户名+密码、会话、改密、禁用与重置），MUST NOT 因 `actor_kind=agent` 另走不同的技术认证分支；AI 员工能力授予 MUST 仅限 internal realm，且普通用户/外部客户 MUST NOT 创建、管理或使用 AI 员工功能。

#### Scenario: 管理员禁用 AI 员工

- **WHEN** 管理员禁用 AI 员工或重置其凭证
- **THEN** 该员工后续认证被拒或需重新改密，审计记录操作者与目标

#### Scenario: 普通用户不能创建 AI 员工

- **WHEN** 非 admin 或 external 账号调用创建 AI 员工接口
- **THEN** 返回 403，不创建账号

### Requirement: 员工二级导航分组

管理端导航 SHALL 将「员工管理」作为二级分组入口，下辖：员工列表（人类 / AI）、能力分配（原能力管理）、邮箱管理、邀请注册；并 MUST NOT 在「员工管理」中夹入客户、应用与系统治理项。

#### Scenario: 员工管理导航

- **WHEN** 管理员展开「员工管理」
- **THEN** 可见员工列表、能力分配、邮箱管理、邀请注册的二级入口，分别对应唯一 canonical 路径

### Requirement: 能力分配步骤工作流

管理端 `/capabilities` SHALL 以 3 步 Steps 工作流组织能力分配，MUST NOT 把账户选择、能力目录/变更摘要、
直接能力明细与保存入口平铺在同一长页面：步骤 1「选择账户」（搜索 + 单选账户列表，`?accountId=`
深链与从员工列表行操作直达时自动进入下一步并预选该账户）→ 步骤 2「配置能力」（主体摘要 + 能力目录
+ 变更摘要，页脚「下一步：确认并保存」）→ 步骤 3「确认并保存」（只读变更清单、直接能力明细含单项回收、
破坏性移除二次确认、主操作「保存变更」）。保存 MUST 沿用整套替换语义与 `buildGrantPayload`
（继承项不提交、既有项保留 `expiresAt`、已过期项原样保留、危险能力授予确认门）。

#### Scenario: 未选账户落在步骤 1

- WHEN 打开 `/capabilities` 且未带 `accountId`
- THEN 显示步骤 1「选择账户」与账户单选列表，不请求能力清单端点，不渲染能力目录与保存按钮。

#### Scenario: 深链直达自动进入下一步

- WHEN 打开 `/capabilities?accountId=<id>`（员工列表行操作或书签）
- THEN 显示该账户的主体摘要并进入步骤 2「配置能力」（已选账户标注），可返回步骤 1 改选其他账户。

#### Scenario: 三步确认后保存

- WHEN 用户在步骤 2 勾选/取消能力后点「下一步：确认并保存」→ 步骤 3 点「保存变更」
- THEN 发出一次 `PUT /api/admin/accounts/:id/capabilities`，payload 与变更摘要一致（继承项不提交、既有项保留 `expiresAt`），成功后回执并保留当前账户。

#### Scenario: 破坏性移除二次确认

- WHEN 用户在步骤 2 取消一个已授予的破坏性能力并进入步骤 3 保存
- THEN 弹出 AlertDialog 说明将回收的危险项与不可逆性；取消不发送 PUT，确认后以「回收 N 项并保存」提交。

#### Scenario: 能力清单加载失败隐藏保存

- WHEN 步骤 2/3 的能力清单加载失败
- THEN 当前步骤内容区显示可重试错误「能力清单暂时无法加载」，不渲染能力目录与保存入口（防空集合误清空）。
