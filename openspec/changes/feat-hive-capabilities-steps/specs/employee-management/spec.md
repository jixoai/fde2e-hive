# employee-management Specification (delta: feat-hive-capabilities-steps)

## ADDED Requirements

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
