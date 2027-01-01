# Proposal: feat-hive-permission-templates-steps

## Why

`/capabilities`、`/tunnels`、`/oidc-clients` 已用共享 `Steps` 组件完成步骤工作流改造（PR #65 / #66 / #68，
`feat-hive-capabilities-steps`、`feat-hive-tunnels-steps`、`feat-hive-oidc-clients-steps`）。Owner 已同意首批改造
批次第 3 项：权限模板套用流程仍以**手写按钮切换**呈现，三处入口各自手写「选 → 预览 → 确认」：

1. `/permission-templates` 的「套用模板」对话框（`TemplateApplyDialog` 内联版）：目标类型/账号/组织/方式、
   「预览差异」按钮、`预览差异` 结果区与「确认写入（N）」按钮同屏堆叠，没有步骤语义、没有已完成步回跳；
2. 同页「批量套用权限模板」对话框（`TemplateBatchApplyDialog`）：模板/方式/账号/组织多选与预览结果同屏，
   确认写入按钮与预览按钮并列，无步骤状态机；
3. `components/blocks/template-apply-dialog.tsx`（客户详情 / 组织详情调用）：模板与方式下拉 + 「预览变更」+
   「确认套用」手写按钮，无步骤条、无 `ol`/`li` 步骤语义、无「预览 → 确认」的独立步骤与回跳。

三者均缺少 `Steps` 的步骤语义（`nav`/`ol`/`li`/`aria-current="step"`/内容区 `aria-labelledby`）、已完成步回跳、
独立内容区滚动与统一的对话框内嵌骨架；且存在「确认写入」与「预览差異」同屏导致的误操作面（未经预览即可见确认按钮的
旧形态是三处手写流程中的通用问题：预览/确认无独立步骤边界）。

本 change 把三处套用流程统一迁到共享 `Steps`（`variant="dialog"` Dialog 内嵌形态），共用同一套三步工作流
（选择范围 → 预览差异（dryRun）→ 确认写入），保留各自 API 与调用点、全部校验 / 预览差异 / `previewHash` 校验 /
「预览已变化需重新预览」回退 / replace·append / 目标选择 / 错误态 / 空态 / 加载态 / 窄屏 44px / 焦点与可访问性。

## What Changes

1. **共用套用流程底座**（`apps/web/src/components/blocks/template-apply-dialog.tsx`）：
   - 抽出 `TemplateApplyStepsDialog`（`Steps variant="dialog"`：固定标题 + `sr-only` 描述、纵向紧凑步骤条、
     独立滚动内容区、`DialogFooter` 承接页脚、在途禁关闭）、`TemplateApplyDiffList`（新增/回收/跳过/不变徽章 +
     逐项 slug + previewHash + 行内错误）、`TemplateApplyResultList`、`TemplateApplyPreviewHeading`（重新预览）、
     `TemplateApplyErrorAlert`、`TemplateApplyStaleAlert`、`TemplateApplyBackButton`、`TemplateApplyNextButton`
     与步骤常量/构建器 `TEMPLATE_APPLY_STEP`、`buildTemplateApplySteps`、`completedTemplateApplyStep`。
   - `TemplateApplyDialog`（客户详情/组织详情共用）保持既有 props（`open`/`onOpenChange`/`targetLabel`/`templates`/
     `templatesLoading`/`templatesError`/`apply`/`onApplied`），改为三步 `Steps`：`select`（选模板与方式）→
     `preview`（预览变更）→ `confirm`（确认套用，带 previewHash）；打开时重置向导；确认失败（含 previewHash 409）
     清掉旧预览并退回预览步；在途禁回跳/禁关闭/按钮禁用。
2. **`/permission-templates` 两个对话框迁到 `Steps`**（`apps/web/src/routes/admin/permission-templates-page.tsx`）：
   - 页内 `TemplateApplyDialog`：「选择目标与方式」→「预览差异」→「确认写入」三步；目标类型/账号/组织/方式留在
     选择步，预览差异在预览步（含「重新预览」），确认写入在确认步（摘要 + 差异 + `确认写入（N）`）；保留
     `previewHash` 校验（有效结果唯一时带上）、409 `stale` 回退预览步并禁用确认、在途禁回跳/禁关闭/控件禁用；
     取消/关闭重开回到选择步并清空勾选与预览。
   - `TemplateBatchApplyDialog`：「选择模板与目标」→「预览差异」→「确认写入」三步；模板/方式/账号/组织多选
     在选择步，逐项目标结果在预览步，确认写入在确认步；保留 dryRun/confirmed payload（不新增 previewHash 字段，
     与既有 API 类型一致）、409 回退预览步、在途禁用、取消/关闭重开重置。
   - 两对话框标题固定、`DialogDescription` 改 `sr-only`，不再有手写步骤按钮切换与可见说明句。
3. **测试**：新增 `template-apply-dialog.test.tsx`（纯函数回跳 + Steps 语义 + 前进/后退/回跳 + 预览→确认 payload +
   previewHash 409 回退 + 阻断错误 + 在途禁用/降级 + 取消重开重置 + 三态 + 窄屏 44px）；`permission-templates-page.test.tsx`
   更新/新增 Steps 三步、回跳草稿、未选目标禁用、409 回退、在途禁回跳/禁关闭/重开重置、批量套用、390 触控用例；
   `account-domains-pages.test.tsx` 与 `org-detail-page.test.tsx` 适配新三步流程并补组织套用模板用例。
4. **规格**：`openspec/specs/permission-templates`（ADDED「权限模板套用流程的 Steps 步骤语义」Requirement：
   三处入口共用三步工作流、步骤语义、回跳与在途、previewHash 失效回退、5 态与窄屏触控）、
   `openspec/specs/console-ux`（ADDED「Steps 对话框套用流程复用」Requirement：套用对话框组件（`template-apply-dialog`）
   以 `Steps variant="dialog"` 呈现、共用同一套三步语义与布局）。
5. **证据**：`tools/screenshot-permission-templates-steps.mjs`（before/after 同 fixture 截图矩阵）+
   主仓 `.agents/reports/hive/hive-permission-templates-steps/`（before/after + manifest + gen-steps + report.html，
   UNCOVERED=0）。

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `permission-templates`：权限模板套用（模板页套用/批量套用、客户/组织套用）从手写按钮切换改为共享 `Steps`
  三步工作流（选择 → 预览差异 → 确认写入），保留既有 dryRun/confirmed/previewHash/409 语义与可访问性。
- `console-ux`：套用流程共用 `Steps variant="dialog"` 对话框底座（`template-apply-dialog.tsx`）。

## Impact

- Web：`apps/web/src/components/blocks/template-apply-dialog.tsx`（改）、
  `apps/web/src/components/blocks/template-apply-dialog.test.tsx`（新）、
  `apps/web/src/routes/admin/permission-templates-page.tsx`（改）、
  `apps/web/src/routes/admin/permission-templates-page.test.tsx`（改）、
  `apps/web/src/routes/admin/org-detail-page.test.tsx`（改）、
  `apps/web/src/routes/admin/account-domains-pages.test.tsx`（改）。
- 工具/证据：`tools/screenshot-permission-templates-steps.mjs`（新）、主仓 `.agents/reports/hive/hive-permission-templates-steps/**`。
- 规格：`openspec/changes/feat-hive-permission-templates-steps/specs/{permission-templates,console-ux}/spec.md`。
- 后端/接口：无变更（沿用 `POST /api/admin/permission-templates/{id}/apply`、`/{id}/batch-apply`、
  `/api/admin/customers/{id}/template`、`/api/admin/orgs/{id}/grants/apply-template`）。
- `customers-page.tsx` / `org-detail-page.tsx` 调用点与 `steps.tsx` 组件本体不变（只在 `template-apply-dialog` 内迁移）。

## Non-Goals

- 不改模板 CRUD（创建/编辑/删除）对话框与模板列表行为/文案。
- 不改 `steps.tsx` 组件本体、`variant` API 与 `default`/`sheet`/`dialog` 既有输出（`/capabilities`、`/tunnels`、
  `/oidc-clients` 不回归）。
- 不改 dryRun/confirmed 请求字段与后端语义（批量套用保持不传 `previewHash`，与既有 API 类型一致）。
- 不改客户/组织详情其余流程、不部署生产、不上传 alpha、不合并 main（主代理负责复核/合并/部署）。
