# Proposal: feat-hive-tunnels-steps

## Why

`/capabilities` 已用 `Steps` 组件完成 3 步工作流试点（PR #65，change `feat-hive-capabilities-steps`）。
`/tunnels` 创建隧道 Sheet 里仍有一套**手写 3 步向导**：自定义 `Progress` 条 + 手写「第 N 步 / 共 3 步 · 标题」
+ 上一步/下一步切换 `step 0/1/2`。同一产品存在两套步骤工作流形态：视觉与读屏语义（无 `ol`/`aria-current`
步骤语义、无步骤回跳）不一致，新增向导还得继续手写。本 change 把隧道创建向导迁到共享 `Steps` 组件，
消除手写步骤条，同时保持全部既有校验、提交、额度、模式、目标与命名逻辑不变。

## What Changes

1. **隧道创建 Sheet 迁到 `Steps`（`apps/web/src/routes/tunnels/tunnel-create-sheet.tsx`）**：
   - 3 步改为 `Steps` 的 `steps`（`mode`=选择模式 / `target`=填写目标 / `name`=命名与额度）+ 受控 `current`；
     `nav`/`ol`/`aria-current="step"`/`data-status` 由组件提供，页脚统一走 `Steps.footer`。
   - 去掉手写 `Progress` 条与「第 N 步 / 共 3 步 · 标题」文案；模式 Badge 留在 Sheet 头部。
   - 保留全部既有逻辑与可访问性：`wizardStepIssues` 逐步校验与就地问题列表（`还有 N 项需要处理`）、
     `buildCreateInput` 提交 payload、额度耗尽时创建按钮禁用与 `#tunnel-quota-blocked` 关联说明、
     两种模式（代理 / 客户端隧道）目标字段、命名与带宽/过期字段、加载/错误状态、Sheet 焦点归还。
   - 已完成步骤可经 `Steps` 回跳修改（不丢草稿；提交在途时禁用回跳与页脚按钮）。
   - Sheet 内步骤条压紧纵向节奏（`Steps` 间距与内容滚动区适配），窄屏内容不横向溢出、页脚与步骤触发器 ≥44px。
2. **`Steps` 组件可选形态（不破坏既有 API）**：新增可选 `variant?: "default" | "sheet"`（默认 `"default"`）；
   `sheet` 形态仅供 Sheet 内嵌：步骤条纵向紧凑、根布局 `min-h-0 flex-1 flex-col`、内容区自带
   `min-h-0 flex-1 overflow-y-auto` 滚动、页脚仅 `shrink-0`（边框/内距由调用方 `SheetFooter` 承接），
   默认形态输出与 `/capabilities` 零变化。
3. **测试**：`tunnels-page.test.tsx` 覆盖步骤条语义（`aria-current="step"`/`data-status`）、前进/回退/已完成步回跳、
   校验拦截（缺上游地址 / label 为空 → 不提交且就地问题列表）、提交 payload（proxy fixed / tunnel / elastic）、
   额度不足禁用、窄屏触控与无手写「第 N 步 / 共 3 步」文案；`steps.test.tsx` 补默认形态回归与 `variant="sheet"` 形态用例。
4. **规格**：`openspec/specs/tunnel-ui`（创建向导改为 Steps 步骤工作流与场景）、`console-ux`（Steps 组件支持 Sheet 内嵌形态）。

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `tunnel-ui`：创建向导改为 `Steps` 步骤工作流；保留模式→目标→命名与额度的校验与一次性配置语义。
- `console-ux`：`Steps` 组件新增可选 `variant="sheet"` Sheet 内嵌形态（不改变默认页面形态）。

## Impact

- Web：`apps/web/src/routes/tunnels/tunnel-create-sheet.tsx`、`apps/web/src/components/blocks/steps.tsx`、
  `apps/web/src/components/blocks/steps.test.tsx`、`apps/web/src/routes/tunnels-page.test.tsx`。
- 工具/证据：`tools/screenshot-tunnels-steps.mjs`（新，before/after 截图矩阵 + manifest）。
- 规格：`openspec/changes/feat-hive-tunnels-steps/specs/{tunnel-ui,console-ux}/spec.md`。
- 后端/接口：无变更（沿用 `GET /api/tunnels/options`、`POST /api/tunnels`、`GET /api/tunnels/bandwidth`）。

## Non-Goals

- 不改隧道列表/详情/配额带，不改 `/capabilities` 既有行为与外观。
- 规格同步说明：`tunnel-ui` 规格中「令牌仅本次显示」按当前实现（详情「连接配置」受控回显并记录审计）校正为「令牌回显路径」，属对既有行为的规格对齐，不是本次迁移引入的行为变更。
- 不改任何校验规则、提交字段、额度计算、模式与命名逻辑。
- 不引入第三方 stepper 依赖，不改 `Steps` 对外的既有 prop 语义。
- 不部署生产、不上传 alpha（主代理负责复核/合并/部署）。
