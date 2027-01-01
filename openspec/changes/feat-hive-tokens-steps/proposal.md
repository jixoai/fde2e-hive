# Proposal: feat-hive-tokens-steps

## Why

`/capabilities`、`/tunnels`、`/oidc-clients`、`/permission-templates` 已用共享 `Steps` 组件完成步骤工作流改造
（PR #65 / #66 / #68 / #71）。Owner 首批改造批次第 4 项：`/tokens` 的「创建访问令牌」对话框仍是**手写 stage 切换**：

- `CreateTokenDialog` 自己维护 `stage: "form" | "confirm"`：表单步 `DialogTitle` 写「创建 API 令牌」，含写权限时切换成
  「创建含写权限的令牌？」+ 说明句「令牌「{name}」将获得 N 项管理类权限」，并替换整块 `DialogContent` 宽度/布局；
- 手写「返回修改 / 仍要创建」按钮，没有 `nav`/`ol`/`li`/`aria-current="step"` 步骤语义、没有已完成步回跳、没有内容区
  `aria-labelledby`，也不满足「对话框内步骤工作流」的统一视觉语言；
- 表单步依赖 `PermissionPicker` 自带底部「取消 / 创建令牌」动作条，主操作不在对话框页脚，与其它 Steps 对话框不一致。

本 change 把创建令牌对话框迁到共享 `Steps`（`variant="dialog"` Dialog 内嵌形态），标题固定「创建访问令牌」，去掉手写
stage 标题/说明句与手写按钮切换；**以动态步数保留「只读令牌不打断流程」语义**：仅只读作用域时只有 1 步并直接创建，
含任一写作用域时呈现 2 步（填写 → 确认写权限范围）。保留全部字段校验、提交 payload、一次性明文展示与校验、错误/提交中/取消
重开重置、焦点与可访问性、窄屏 44px 与桌面两栏（列表视口 ≥260px）。

## What Changes

1. **`CreateTokenDialog` 迁到 `Steps variant="dialog"`**（`apps/web/src/routes/tokens-page.tsx`）：
   - 固定 `DialogTitle`「创建访问令牌」，`DialogDescription` 改 `sr-only`（不增可见说明句）；删除「创建 API 令牌」
     「创建含写权限的令牌？」与 stage 说明句。
   - **动态步数设计（只读不打断）**：`steps` 由当前选择是否含写作用域动态推导——只读时只有 1 步 `fill`「填写令牌信息」，
     页脚主按钮为「创建令牌」，校验通过后直接 `POST /api/tokens`；选择任一写作用域后步骤条变为 2 步 `fill` → `confirm`
     「确认写权限范围」，页脚主按钮变为「下一步：确认写权限」，校验通过进入确认步；确认步保留危险 `Alert` 与摘要，页脚为
     「上一步 / 仍要创建」。
   - 已完成步 `fill` 可经 `Steps` 官方触发器或「上一步」回跳并保留草稿（名称/有效期/作用域）；回跳清空「创建失败」错误提示。
   - 提交在途：`onStepChange=undefined`（已完成步降级为不可点击标签）、页脚全部按钮禁用（创建/确认按钮带 `Spinner`）；
     只读直接创建在途同样禁用「取消 / 创建令牌」。
   - 创建失败（含确认步失败）就地显示「创建失败」`Alert` 并退回 `fill` 步；成功保持既有 Toast + `onCreated(result)` →
     `CreatedTokenDialog` 一次性明文（复制、仅显示一次、校验令牌 `verifyToken` 不带 cookie）不变。
   - 取消/右上角关闭后 `reset()`：名称空、作用域恢复默认 12 项只读、过期 30 天、错误清空、回到 `fill` 单步。
   - 桌面（md+）保留表单左栏 + 选择器右栏两栏与选择器内部滚动；390 窄屏为单一滚动区（`Steps` 内容区）且页脚按钮/步骤触发器
     触控 ≥44px（`max-md:h-11 pointer-coarse:h-11`）。DialogContent 覆写为固定标题头 + Steps + `DialogFooter` 壳
     （`flex max-h-[calc(100dvh-2rem)] flex-col gap-0 overflow-hidden p-0`，md+ 定高保障列表视口 ≥260px）。
2. **`PermissionPicker`（dialog 形态）支持 `hideSave`**（`apps/web/src/components/blocks/permission-picker.tsx`）：
   - `hideSave` 在 dialog 形态生效：隐藏底部动作行（取消/保存）与危险授予门（由外层 Steps 页脚/确认步承接），保留统计、
     chips 与未保存提示；`dialog + hideSave` 下已应用预设的差异提示（`PermissionPresetNotice`）默认折叠（摘要与 chips 已表达
     差异，展开清单会在有限高度内挤占列表视口：1440×900 选「部署」时曾压到 170px < 260px）；page 形态与其它 dialog 形态
     （未传 `hideSave`，如 `/invite-registrations`）不回归。
3. **测试**：
   - `apps/web/src/routes/tokens-page.test.tsx`：既有用例适配固定标题/Steps 流程，新增 Steps 语义（只读单步、固定标题、
     无手写 stage/步数文案、`data-variant="dialog"`）、选择写作用域动态变 2 步、前进/后退/已完成步回跳与草稿保留及焦点、
     只读短路直接提交（payload 精确）、写权限确认步内容与 payload 精确、校验拦截（空名称/非法天数驻留 `fill` 且不 POST）、
     提交在途禁回跳/页脚禁用（只读与写权限两条路径）、创建失败退回 `fill`、取消/关闭重开重置、390 窄屏 44px 与内容区独立滚动、
     桌面两栏类名；一次性明文/校验/吊销/空态/403 回归。
   - `apps/web/src/components/blocks/permission-picker.test.tsx`：新增 dialog `hideSave` 用例（隐藏取消/保存，保留摘要与 chips）。
4. **规格**：`openspec/specs/api-tokens`（ADDED 创建令牌对话框 Steps 步骤语义 / 校验提交与一次性明文 / 取消错误态与窄屏桌面布局；
   保留既有「API 令牌页面」「令牌作用域选择器可操作」）、`openspec/specs/console-ux`（ADDED `Steps` 对话框可变步数流程复用 +
   `PermissionPicker` dialog `hideSave`）。
5. **证据**：`tools/screenshot-tokens-steps.mjs`（before/after 同 fixture 截图矩阵）+ 主仓
   `.agents/reports/hive/hive-tokens-steps/`（before/after + manifest + gen-steps + report.html，UNCOVERED=0）。

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `api-tokens`：创建令牌对话框从手写 `stage` 切换改为共享 `Steps variant="dialog"` 动态 1/2 步工作流（只读单步直创、写权限两步确认），
  保留字段校验、payload、一次性明文、错误态、重置、窄屏 44px 与桌面两栏/列表视口 ≥260px。
- `console-ux`：`Steps variant="dialog"` 承接可变步数（只读 1 步 / 写权限 2 步）创建流程；`PermissionPicker` dialog 形态支持 `hideSave`。

## Impact

- Web：`apps/web/src/routes/tokens-page.tsx`（改）、`apps/web/src/routes/tokens-page.test.tsx`（改）、
  `apps/web/src/components/blocks/permission-picker.tsx`（改）、`apps/web/src/components/blocks/permission-picker.test.tsx`（改）。
- 工具/证据：`tools/screenshot-tokens-steps.mjs`（新）、主仓 `.agents/reports/hive/hive-tokens-steps/**`。
- 规格：`openspec/changes/feat-hive-tokens-steps/specs/{api-tokens,console-ux}/spec.md`。
- 后端/接口：无变更（沿用 `GET/POST /api/tokens`、`DELETE /api/tokens/:id`、`GET /api/auth/me`）。
- 不改 `components/blocks/steps.tsx`、`components/ui/dialog.tsx`、`components/blocks/one-time-secret-dialog.tsx`、页面列表/吊销/403/空态，
  不改 `PageHeader` 身份注册。

## Non-Goals

- 不改 `Steps` 组件本体与 `default`/`sheet`/`dialog` 既有输出（`/capabilities`、`/tunnels`、`/oidc-clients`、`/permission-templates` 不回归）。
- 不改 `PermissionPicker` page 形态行为与 `/invite-registrations` dialog 形态既有默认输出（仅新增 `hideSave` 生效分支）。
- 不改令牌创建 API 字段/语义、一次性明文/校验/吊销、后端与 CLI。
- 不部署生产、不上传 alpha、不合并 main（主代理负责复核/合并/部署）。
