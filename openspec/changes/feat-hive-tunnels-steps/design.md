# Design: feat-hive-tunnels-steps

## Context

`Steps` 组件在 `feat-hive-capabilities-steps` 中已收编为官方底座件组合（`Badge` 标记 / `Button` 回跳 /
`Separator` 连接线 + lucide 单色），提供页面级横排步骤条 + 内容区 + 页脚。`/tunnels` 的创建隧道 Sheet
仍是手写 3 步向导：`Progress` 条、`第 {step+1} 步 / 共 3 步 · {标题}` 文案与 `step 0/1/2` 切换。
Sheet 宽度 `sm:max-w-xl`（约 576px）、纵向空间有限，需要与页面级 Steps 不同的紧凑布局，但语义与交互
（`ol`/`li`、`aria-current="step"`、已完成步回跳、焦点归还、内容区 `aria-labelledby`）应当一致。

## Goals / Non-Goals

**Goals:**
- 隧道创建向导复用共享 `Steps`，移除手写 `Progress` + 手写步骤文案。
- `Steps` 以**可选的 `variant="sheet"`** 支持 Sheet 内嵌形态；默认形态与 API 零变化（`/capabilities` 不回归）。
- 保留全部既有校验、提交、额度、模式、目标、命名逻辑与可访问性。

**Non-Goals:**
- 不引入第三方 stepper 依赖；不改 `Steps` 现有 prop 语义。
- 不改 `wizardStepIssues`/`buildCreateInput`/`initialWizardDraft` 与后端接口。
- 不改隧道列表/详情/配额带，不改 `/capabilities` 外观。

## Decisions

1. **Steps 增加 `variant?: "default" | "sheet"`（默认 `"default"`）**。
   - 理由：Sheet 内需要纵向紧凑步骤条（不横排、无桌面连接线）、内容区独立滚动（`min-h-0 flex-1 overflow-y-auto`）、
     页脚容器不叠加页面级边框（由调用方 `SheetFooter` 自管边框/内距），且要保证 `SheetContent` 的 `flex flex-col`
     布局下内容区可收缩。只加布局类与 `data-variant`，语义/交互/焦点逻辑完全共用。
   - 备选：新增独立 `SheetSteps` 组件——会复制状态/焦点/语义逻辑，违背「官方缺失才组合」与单一实现；
     备选：调用方用 `className` 覆盖——`Steps` 内部类与外部覆盖易冲突（tailwind-merge 顺序不可控）。
   - `variant="default"` 输出与旧实现逐类一致，`steps.test.tsx` 加默认形态回归断言（根/内容/页脚/连接线）。

2. **步骤条仍由 `Steps` 渲染 `nav > ol > li`**，`data-step` 为稳定 id（`mode`/`target`/`name`），
   展示标题来自既有 `WIZARD_STEP_TITLES`（不新增文案源）；模式徽章移到 `SheetHeader`（不随步骤条滚动），
   Sheet 描述改 `sr-only` 以满足 dialog 的 `aria-describedby` 且不增加说明文字（界面文案删除测试）。
   - 理由：`WIZARD_STEP_TITLES` 是现有单一标题源；手写「第 N 步 / 共 M 步」与 `Progress` 删除。
   - 备选：保留 `Progress`——与 Steps 视觉/读屏语义重复，Owner 首批改造目标即去手写步骤条。

3. **步骤状态机仍由 `TunnelCreateSheet` 持有**：`step: 0|1|2`、`wizardStepIssues`、`next/back` 不变；新增
   `jumpToStep(id)` 仅允许回跳已完成步（`index < step`），并清空 `showIssues`/`serverError`；提交在途时
   `onStepChange={undefined}`（已完成步触发器降级为标签，与 `/capabilities` 同口径）。
   - 理由：不改校验/提交语义，最小风险；回跳是 Steps 既有能力，草稿为受控 state 天然保留。

4. **Sheet 头部**：`SheetHeader` 改 `flex-row items-start justify-between gap-2 pr-12 max-md:pr-16`（右侧留出
   官方关闭按钮位置），左侧标题 + `sr-only` `SheetDescription`，右侧模式 `Badge`。
   - 理由：原徽章在步骤条上方手写行内；移入头部后步骤条只承担步骤导航，且 `SheetDescription` 仍保留读屏关联。

5. **窄屏触控**：页脚按钮加 `max-md:h-11 pointer-coarse:h-11`；步骤触发器/标签由 `Steps` 既有
   `max-md:min-h-11 pointer-coarse:min-h-11` 覆盖（390/375 实测 ≥44px，manifest 采样）。

## Risks / Trade-offs

- [Sheet 内 `Steps` 内容区 `overflow-y-auto` 与底部 `SheetFooter` 的布局配合] → 根容器 `min-h-0 flex-1 flex-col`，
  页脚 `shrink-0`；manifest 断言 `overflowOk/dialogOverflowOk` 与 390/375 截图验证。
- [默认形态 `/capabilities` 回归] → `variant` 默认值分支逐类等价 + `steps.test.tsx` 新增默认形态断言 + 全量
  vitest（`capabilities-page.test.tsx` 不修改、全绿）。
- [`sr-only` SheetDescription 是否影响读屏] → Base UI dialog 的 `aria-describedby` 仍指向该描述，播报内容为步骤名；
  既有 `SheetDescription` 的说明句属删除测试应删项。
- [回跳与 `showIssues` 状态] → 回跳清空 `showIssues`/`serverError`，避免在已完成步显示残留问题；提交在途禁用回跳。

## Migration Plan

- 单批交付：`Steps` 变体 → `TunnelCreateSheet` 迁移 → 测试 → 截图 before/after + 报告。
- 回滚：回退本次提交即可恢复手写向导；无数据/接口迁移。

## Open Questions

无。
