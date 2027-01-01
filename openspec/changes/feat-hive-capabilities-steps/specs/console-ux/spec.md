# console-ux Specification (delta: feat-hive-capabilities-steps)

## ADDED Requirements

### Requirement: Steps 步骤工作流组件

控制台 SHALL 提供可复用的 `Steps` 组件（`components/blocks/steps.tsx`），以官方底座件组合
（`Badge` 步骤标记 / `Button` 回跳触发器 / `Separator` 连接线 + lucide 单色图标）实现多阶段流程的组织方式；
MUST NOT 引入第三方 stepper 依赖，MUST NOT 手写覆盖官方件几何或自造材质。
Steps MUST 以语义化列表（`ol`/`li`）呈现步骤标题与状态（`done`/`current`/`upcoming`），
当前步 `<li>` 带 `aria-current="step"`，每步标题即步骤内容的 `aria-labelledby` 目标；已完成步骤
SHALL 可经官方 `Button`（原生键盘可达，Enter/Space 可触发）回跳（`onStepChange`），回跳后焦点交给当前步标签，
MUST NOT 锁定焦点或新增 z-index 层。
窄屏（<sm）MUST 转为纵向步骤列表且无页面级横向溢出，主操作位于步骤页脚且触控目标 ≥44px。

#### Scenario: 步骤状态与当前步

- WHEN 渲染 Steps 且 `current` 为第 2 步
- THEN 第 1 步标记为已完成（`data-status="done"`，可回跳），第 2 步 `aria-current="step"`，后续步骤为未开始（`data-status="upcoming"`）；页脚显示「上一步」与当前步主操作/「下一步」按钮。

#### Scenario: 已完成步骤回跳不丢状态

- WHEN 用户在第 3 步点击第 1 步（已完成）或按 Enter/Space 触发其按钮
- THEN `onStepChange` 被调用并切到目标步骤，已完成步骤的选择状态保留（不重新请求或重置已配置选择）。

#### Scenario: 窄屏纵向与触控

- WHEN 视口宽度 < 640px 打开步骤流页面
- THEN 步骤列表纵向排列（不横溢），步骤页脚按钮 `max-md:h-11 pointer-coarse:h-11`（≥44px）。

## MODIFIED Requirements

### Requirement: 页面状态矩阵

每个数据页面 MUST 覆盖五态：**加载**（与内容同形骨架）、**空**（引导式空态）、**错误**（可重试 + 人话原因）、**权限不足**（说明 + 归位动作）、**成功**（行内或 Toast 回执）。MUST NOT 出现无限骨架或静默失败。管理面页面（员工管理/客户管理/企业管理/应用/权限模板/系统）仅 internal admin 可访问；普通 internal 员工与 external 账号访问时 MUST 呈现权限不足态并归位到 accounts 用户端或总览。组织 role=member 访问组织成员、邀请、应用管理页时 MUST 呈现权限不足态（不渲染成员/邀请/应用列表），并归位到组织详情（返回成员或返回我的组织）或账户中心；界面统一使用「组织成员」措辞，不使用「子账号」。多阶段工作流页面（如 `/capabilities`）的加载/错误态 MUST 落在当前步骤内容区且不渲染可提交的保存入口（能力清单加载失败时隐藏保存，防误清空）。

#### Scenario: 加载态不跳动

- **WHEN** 页面数据加载中
- **THEN** 显示与最终内容同形的骨架（表格为行骨架、卡片为块骨架），布局高度稳定

#### Scenario: 空态需含引导动作

- **WHEN** 列表为空且非筛选所致
- **THEN** 呈现空态标题 + 价值说明 + 一个直达主操作的按钮（如「申请域名」「创建员工」「创建组织」）

#### Scenario: 权限不足需归位

- **WHEN** 非 admin（含普通 internal 员工或 external 账号）访问管理面页面，或组织 role=member 访问组织成员/邀请/应用管理页
- **THEN** 呈现权限不足态（标题 + 说明 + 归位动作：返回账户中心 `account.fde2e.com`、组织详情或我的组织；成员页不渲染成员列表/邀请列表/应用列表），而非裸错误

#### Scenario: 管理面新页面五态覆盖

- **WHEN** 打开企业管理/客户管理/应用/权限模板页面（分别处于加载中、空列表、接口失败、非 admin 访问、操作成功）
- **THEN** 依次呈现同形骨架、引导式空态、可重试错误、权限不足归位态与成功回执，无无限骨架或静默失败

#### Scenario: 步骤流页面的加载与错误

- WHEN 打开 `/capabilities` 且能力清单加载中或加载失败
- THEN 加载中显示与当前步骤同形骨架；失败时在当前步骤内容区显示可重试错误并隐藏保存入口（不渲染可提交的保存按钮），切换账户后旧账户的错误与选择不串入新账户。
