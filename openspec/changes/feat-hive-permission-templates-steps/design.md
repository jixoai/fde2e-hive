# Design: feat-hive-permission-templates-steps

## Context

`Steps` 组件已在 `feat-hive-capabilities-steps`（`default`）、`feat-hive-tunnels-steps`（`sheet`）、
`feat-hive-oidc-clients-steps`（`dialog`）成型。权限模板套用流程有三处入口、三份手写实现：

1. `apps/web/src/routes/admin/permission-templates-page.tsx` 的 `TemplateApplyDialog`（模板固定，选目标与方式 →
   预览差异 → 确认写入）+ `TemplateBatchApplyDialog`（模板/方式/账号/组织多选 → 预览全部差异 → 确认写入）；
2. `apps/web/src/components/blocks/template-apply-dialog.tsx` 的 `TemplateApplyDialog`（客户详情/组织详情共用：
   选模板与方式 → 预览变更 → 确认套用）。

三处均为「选项表单 + 预览按钮 + 确认按钮同屏堆叠」的手写形态：没有 `nav`/`ol`/`li`/`aria-current="step"`、
没有已完成步回跳、没有独立滚动内容区，确认与预览没有步骤边界。`previewHash` 仅在模板页套用单目标路径与
客户/组织套用路径发送（预览/确认各发一次，确认时带 `previewHash`）；批量套用接口类型不含 `previewHash`。

## Goals / Non-Goals

**Goals:**
- 三处入口统一为 `Steps variant="dialog"` 三步工作流：`select`（选择范围）→ `preview`（预览差异/dryRun）→
  `confirm`（确认写入/套用）；保留各自 props/API 与调用点。
- 共用底座：`TemplateApplyStepsDialog`（壳）、`TemplateApplyDiffList`/`TemplateApplyResultList`（差异）、
  `TemplateApplyPreviewHeading`（重新预览）、`TemplateApplyErrorAlert`/`TemplateApplyStaleAlert`、导航按钮、
  步骤常量与回跳纯函数。
- 保留全部校验/预览差异/previewHash 校验/409「预览已变化需重新预览」回退/确认写入/replace·append/目标选择/
  错误态/空态/加载态/窄屏 44px/焦点与可访问性。
- 去掉手写步骤态按钮切换与「第 N 步 / N/M」式说明句；`DialogDescription` 改 `sr-only`。

**Non-Goals:**
- 不改模板 CRUD、不改 `steps.tsx` 组件本体与既有 default/sheet/dialog 输出。
- 不改后端 API/字段（批量套用保持不传 previewHash）。
- 不改客户/组织详情其余流程。

## Decisions

1. **共用对话框壳 `TemplateApplyStepsDialog`**：
   - `DialogContent` 覆写 `flex max-h-[calc(100dvh-2rem)] flex-col gap-0 overflow-hidden p-0` + 各入口宽度
     （模板页与批量 `sm:max-w-2xl`，客户/组织 `sm:max-w-lg`），`DialogHeader` `shrink-0 gap-1 px-4 pt-4 pr-12
     max-md:pr-16`，`DialogTitle` 固定（各入口标题），`DialogDescription` `sr-only` 保留 `aria-describedby`；
     `Steps variant="dialog"` 承接纵向紧凑步骤条、独立滚动内容区、`DialogFooter` 承接页脚（`flex-row
     items-center justify-between rounded-b-none p-0 px-4 py-3`）。
   - 理由：与 `feat-hive-oidc-clients-steps` 的 Dialog 内嵌形态逐类一致，三处共用一套布局，不复制第二套壳。
   - 在途禁关闭：`onOpenChange` 在 `pending` 时忽略 `false`；步骤条 `onStepChange={pending ? undefined : jump}`。

2. **步骤 id 与标题**：共用 `TEMPLATE_APPLY_STEP = { select, preview, confirm }`；标题按入口语义传入：
   - 模板页套用：`选择目标与方式` / `预览差异` / `确认写入`；
   - 批量套用：`选择模板与目标` / `预览差异` / `确认写入`；
   - 客户/组织共用：`选择模板与方式` / `预览变更` / `确认套用`。
   步骤状态机（`step`、`preview`、`stale`、`error`、mutation isPending）由各对话框持有（参考
   `oidc-clients-page`）；`completedTemplateApplyStep` 只允许回跳 `index < current`（已完成步），回跳清空
   `error`/`stale` 但保留草稿与预览。

3. **previewHash 与 409 语义保持**：
   - 模板页套用：确认时若有效（无 error）结果恰为 1 个且带 `previewHash` 则带上（与既有实现逐字一致）；
     确认 409 → `stale=true` + 错误文案「预览已变化，请重新预览后再确认。」+ **退回预览步**；此时旧预览仍展示、
     `下一步：确认写入` 与确认按钮均被 `stale` 禁用，直到「重新预览」成功（清 `stale` 后恢复）。
   - 批量套用：dryRun/confirmed payload 与既有逐字一致（`accountIds`/`orgIds`/`mode`/`confirmed`，不新增
     previewHash）；确认 409 同样 `stale=true` 回退预览步并禁用确认。
   - 客户/组织套用：dryRun 预览成功进入预览步；确认带 `previewHash`（首个带 hash 的结果）；确认失败（含 409
     previewHash 不一致）清掉旧预览并退回预览步，显示错误，需重新预览后才能再确认（与既有「setPreview(null)」语义
     一致且更明确地反馈步骤位置）。

4. **校验/禁用规则**：
   - 模板页套用：`hasTarget`（账号多选 >0 或组织已选）为 false 时「预览差异」禁用；预览步 `confirmable === 0`
     或 `stale` 或 `!preview` 时「下一步：确认写入」禁用；确认步按钮 `disabled={confirmBlocked}`；pending 时所有
     操作（单选/复选/搜索/下拉/按钮/回跳/关闭）禁用。
   - 批量套用：`!templateId || !hasTarget` 时「预览差异」禁用；预览步/确认步同口径；pending 时禁用控件与回跳。
   - 客户/组织套用：未选模板「预览变更」禁用；预览结果含 `result.error`（阻断）时「下一步：确认套用」与确认按钮
     禁用（保留既有 `hasBlockingError` 语义）；模板加载/错误/空态时所有前进按钮禁用。
   - 通用：`pending` 时 `onStepChange=undefined`（Steps 已完成步降级为非按钮标签），上一步/取消/关闭按钮禁用。

5. **五态与窄屏**：模板页三处保留加载骨架（账号/组织/模板加载）、空态文案、错误 Alert（套用失败/批量套用失败/
   模板暂时无法加载）、阻断错误行内 FieldError；页脚按钮与步骤触发器走 `max-md:h-11 pointer-coarse:h-11` /
   Steps 既有 `max-md:min-h-11 pointer-coarse:min-h-11`；内容区独立滚动。

6. **测试**：新增 `template-apply-dialog.test.tsx`（10+ 用例：纯函数回跳、Steps 语义、前进/后退/回跳焦点、
   预览→确认 payload、409 previewHash 回退、阻断错误、在途禁用/降级/禁关闭、取消重开重置、加载/错误/空态、
   窄屏 44px）；模板页测试更新为 Steps 流程并补回跳/在途/重开/390；组织详情补套用模板 Steps 用例；客户页既有
   套用模板用例适配三步流程。

## Risks / Trade-offs

- [三处入口标题/按钮文案变化导致既有测试失败] → 测试断言更新到新步骤语义（步骤标题与按钮名），并保留原 payload
  断言不变；全量 vitest 回归。
- [stale 回退预览步：用户在确认步点确认失败后被带回预览步] → 这是既有「授权已变化，需要重新预览」的明确表达，
  且确认按钮在 stale 下禁用；测试覆盖回退步骤 + 禁用 + 重新预览恢复。
- [批量套用 409 后旧预览仍在屏] → 与既有行为一致（stale Alert 展示在预览步上方，下一步禁用）；如需清空预览可另行
  登记，不在本 change 改动语义。
- [客户/组织套用 `useEffect([open])` 重置步骤] → 关闭重开回到选择步并清空模板/方式/预览；新增测试覆盖。
- [DialogContent 覆写官方 geometry 命中 lint] → `vp lint --deny-warnings` 验证 0 新增诊断（与既有 dialog 同口径）。

## Migration Plan

- 单批交付：共用底座 → 模板页两对话框迁移 → 客户/组织共用对话框迁移 → 测试 → before/after 截图 + 报告。
- 回滚：回退本次提交即可恢复手写套用流程；无数据/接口迁移。

## Open Questions

无。
