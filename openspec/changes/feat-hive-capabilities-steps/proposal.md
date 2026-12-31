# Proposal: feat-hive-capabilities-steps

## Why

Owner 2026-12-31 指令：以「hive 能力分配」页面为试点，这类多阶段工作流应当用 Steps 组件组织，
而不是在一个长页面里平铺。当前 `/capabilities` 把「选择账户」「能力目录 + 变化摘要（整套保存）」
「直接能力明细」三块一次性铺在同一页：没有阶段划分、没有下一步引导，用户要在 3 列布局里
自己找起点；页面的主任务（为某员工选定能力并保存）本质上是 3 步线性流程。

本 change 以 `/capabilities` 为 Steps 组件试点（**第一阶段**），把页面重构为明确的步骤工作流，
同时把 Steps 抽成可复用的官方底座件组合（shadcn 官方 registry 无现成 steps/stepper，按
`shadcn-first.md`「官方件缺失时用官方底座件组合＋OpenSpec 立项收编」）。全站其他页面是否做
类似重构与 Shift-Left 方案属第二阶段，不在本 change 范围。

## What Changes

1. **新组件 `Steps`（`apps/web/src/components/blocks/steps.tsx`，官方底座件组合）**：
   - 基于官方 `Badge`（步骤序号/完成勾标记）/ `Button`（已完成步骤的回跳触发器，`ghost`/`sm`）/
     `Separator`（连接线）底座与 lucide 单色图标，不引入第三方 stepper 依赖、不手写仿制官方件几何。
   - API：`steps: { id, title, description? }[]`、`current`（受控 id）、
     `onStepChange?`（可选：允许点击已完成/可访问步骤跳转）、`ariaLabel`、`children`（当前步内容）、
     `footer`（上一步/下一步/主操作区）。
   - 语义：根 `nav`/`ol` + 每步 `data-status=done|current|upcoming`，`aria-current="step"` 落在 `<li>`；
     每步显示 Badge 序号/完成勾、标题与可选描述；桌面横向 / 窄屏（`sm` 以下）纵向列表。
   - 键盘可达：已完成步骤可用官方 `Button` 回跳（`onStepChange`），回跳后焦点交给新当前步标签
     （`step-label`，`tabIndex=-1`，不落回 body）；当前步内容容器带 `aria-labelledby` 指向当前步标题。
     不锁焦点、不引入新 z-index。
   - 纯展示 + 导航回调；步骤状态机由调用方持有（本页为选账户→配能力→确认保存）。

2. **`/capabilities` 重构为 3 步工作流（`apps/web/src/routes/admin/capabilities-page.tsx`）**：
   - **步骤 1·选择账户**：账户搜索 + 单选列表（沿用现有字段与文案、`?accountId=` 深链；
     从员工列表行操作带 `?accountId=` 直达时自动进入下一步并预选该账户，可经已完成步骤或「上一步」返回改选）。
   - **步骤 2·配置能力**：复用 `PermissionPicker`（`variant="page"`，主体面板 + 能力目录 + 变更摘要）
     的**目录与摘要**部分，但外层不再一次平铺三栏：本步呈现主体摘要 + 能力目录 + 变更摘要；
     「保存变更」主操作移入步骤页脚（`下一步：确认并保存`），避免在目录中间直接保存。
   - **步骤 3·确认并保存**：只读回顾——将保存的变更摘要（新增/回收逐项清单）＋
     已授予直接能力明细（来源/有效期/状态，含单项回收）＋ 破坏性移除二次确认；主操作「保存变更」
     调 `PUT /api/admin/accounts/:id/capabilities`（payload 与既有 `buildGrantPayload` 完全一致）。
     保存成功后就地回执（行内「已保存 N 项能力」+ Toast），可经步骤条/页脚返回继续编辑或回步骤 1 改选账户。
   - 既有能力：整套替换语义、继承项不提交、既有项保留 `expiresAt`、过期项原样保留、
     危险授予确认门、破坏性移除 AlertDialog、单项回收 DELETE、能力清单加载失败隐藏保存入口
     （不渲染选择器/保存）全部保留；错误/加载/空/成功态保持五态同形。
     保存失败后的「重试保存」与保存键走同一确认门（danger 授予确认 / 破坏性移除二次确认）；
     失败态/回执/确认勾选均绑定账户 id，切账户不串状态；单项回收成功即更新缓存并从待保存选择剔除。
   - URL 状态：`?accountId=` 保留；`?step=confirm` 可直达确认步、`?step=select` 落回步骤 1；
     步骤切换写入历史（后退回到上一步）；不带 `step` 且带 `accountId` 时落步骤 2（配置能力）。

3. **`PermissionPicker` 复用面调整**：为步骤流提供可选 `hideSave`（page 形态下隐藏内置「保存变更」
   按钮，把保存动作与破坏性能力授予确认门交给外层步骤页脚；「重置」保留在摘要里用于步骤 2 撤改；
   摘要小标题为「待确认」）；dialog 形态与 `/tokens`、`/invite-registrations` 的既有行为/文案/aria 不变，单测回归。

4. **设计文档**：`design/accounts-domains/admin-console/README.md` 能力分配条目更新为 3 步流程
   说明（原「三栏」描述过期）；`design/hive-cloud/README.md` 如涉及导航/流程描述同步检查。

5. **规格**：`console-ux`（ADDED Steps 组件与步骤式工作流要求 + MODIFIED 页面状态矩阵场景
   覆盖 `/capabilities` 步骤流）；`employee-management`（ADDED 能力分配步骤流 Scenario）。

6. **测试**：`steps.test.tsx`（新，覆盖步骤状态/aria-current/点击回跳/键盘/纵向窄屏标记/
   footer 渲染）；`capabilities-page.test.tsx` 全量改写覆盖步骤流（选账户→配置→确认→保存 handler、
   深链直达、破坏性移除确认、回收明细、加载失败隐藏保存、搜索无结果、切账户不串状态）；
   `permission-picker.test.tsx` 回归（既有 20 条不改语义，新增 `hideSave` 分支覆盖）。

## Impact

- Web：`apps/web/src/components/blocks/steps.tsx`（新）、`steps.test.tsx`（新）、
  `apps/web/src/routes/admin/capabilities-page.tsx`（重构）、`capabilities-page.test.tsx`（重写）、
  `apps/web/src/components/blocks/permission-picker.tsx`（optional `hideSave`）、
  `apps/web/src/components/blocks/permission-picker.test.tsx`（补 1 条）。
- 设计：`design/accounts-domains/admin-console/README.md`。
- 规格：`openspec/changes/feat-hive-capabilities-steps/specs/{console-ux,employee-management}/spec.md`。
- 后端/数据：无接口变更（沿用 `GET/PUT/DELETE /api/admin/accounts/:id/capabilities`、`GET /api/admin/accounts`）。

## Non-Goals

- 不做全站其他页面的 Steps 重构与 Shift-Left 方案（第二阶段，另起规模评估后交付 Owner）。
- 不改能力目录/预设/风险分级/后端契约与权限判定。
- 不改 `PermissionPicker` dialog 形态的既有行为与文案（`/tokens`、`/invite-registrations` 零回归）。
- 不引入第三方 stepper 库；Steps 只做官方底座件组合，不自造动画/玻璃材质。
