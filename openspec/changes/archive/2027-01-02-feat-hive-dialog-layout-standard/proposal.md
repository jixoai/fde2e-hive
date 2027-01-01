# Proposal: feat-hive-dialog-layout-standard

## Why

Owner 2027-01-01 反馈：「Dialog header 不合理，很多时候 Dialog header 和 content 几乎是连在一起，没有合理的 gap？」「是不是也没有 Dialog footer 这个标准概念？shadcnui 有 Dialog header、footer 和 content 三者，content 可滚动、header 和 Footer 固定」。

事实核实（本 change 逐条测得）：

- 官方 base-nova `dialog.tsx`（已逐字收编至 `apps/web/src/components/ui/dialog.tsx`）：`DialogContent` 默认 `grid gap-4 p-4 sm:max-w-sm`；`DialogHeader` = `flex flex-col gap-2`；`DialogFooter` = `-mx-4 -mb-4 ... rounded-b-xl border-t bg-muted/50 p-4 sm:flex-row sm:justify-end`。官方**有** Header/Footer 概念，但**没有** `DialogBody`；官方 demo 需要「内容可滚动 + header 固定」时给 `DialogContent` 加 `max-h + overflow-y-auto` 或自行在 `DialogContent` 内做 flex 布局。
- 现状全站 72 处 `<DialogContent>`（非测试；45 文件）+ 62 处 `<DialogFooter>`：
  - 约 30 处给 `DialogContent` 覆盖 `overflow-y-auto` / `max-h-[90vh]` / `max-h-[calc(100dvh-2rem)]` / `grid-cols-1` / `gap-0 p-0` → 整框滚动（header/footer 跟着滚）或 `gap-0 p-0` 后 header 与内容无 gap；
  - Steps 内嵌对话框（oidc-clients 两步、permission-templates 套用/批量、TemplateApplyStepsDialog）手工拼 `flex flex-col gap-0 p-0` + `shrink-0 gap-1 px-4 pt-4 pr-12` header + `DialogFooter className="mx-0 mb-0 shrink-0 ... p-0 px-4 py-3"`——`mx-0 mb-0 p-0` 是手工抵消官方负 margin 的样式覆盖；
  - 十余处 token-api/dive/models 对话框给 `DialogFooter` 加 `mt-1` 补 gap；webmail 快捷键 `gap-0 p-0` + `border-b px-5 py-4` 手工 header 与 `p-3` 列表之间无统一节奏；
  - 组件层缺口：官方 base-nova 收编件里没有 DialogBody，也没有「固定 header / 可滚动 body / 固定 footer」的标准三段布局变体。

## What Changes

1. **收编层补三段标准（最小增补，默认路径不回归）** — `apps/web/src/components/ui/dialog.tsx`：
   - `DialogContent` 新增 `layout?: "default" | "split"`（默认 `default` 逐字保持官方 `grid gap-4 p-4 sm:max-w-sm` 路径）；`split` = `flex flex-col max-h-[calc(100dvh-2rem)] gap-0 overflow-hidden p-0`（调用方 `className` 可覆写高度/宽度如 `sm:max-w-2xl`）；
   - 新增 `DialogBody`：`min-h-0 flex-1 overflow-y-auto overscroll-contain` 唯一滚动区，split 下由组件内部承接 `px-4 py-2 gap-4`（对齐官方 `gap-4` 节奏）；`scrollable={false}`（Steps 内嵌由步骤内容区滚动）与 `padded={false}`（内距交由内部承接）；
   - `DialogHeader` / `DialogFooter` 通过 `DialogLayoutContext`（split 下）自动切换三段内距：header `shrink-0 px-4 pt-4 pb-2` + 关闭钮避让 `pr-12 max-md:pr-16`；footer 保留官方 `border-t bg-muted/50 p-4 rounded-b-xl sm:flex-row sm:justify-end` 但去掉官方 `-mx-4 -mb-4` 负 margin 并 `shrink-0`；
   - 头注释记录官方出处与增补点（可 diff 上游升级）。
2. **本轮清单内滚动 / 带 footer 的对话框迁到三段**（保留各自宽度/高度上限与校验/提交/五态语义；小确认/短表单继续走默认 `layout="default"`，`tokens-page.tsx`（tokens lane）与 `compose-dialog.tsx` 等其它 lane/后续项不在本轮范围）：
   - Steps 内嵌：`oidc-clients` 注册/详情、`permission-templates` 套用/批量（共用 `TemplateApplyStepsDialog`）→ `DialogContent layout="split"` + header + `DialogBody scrollable={false} padded={false}` 包裹 `Steps variant="dialog"`，步骤条固定、`steps-content` 滚动、页脚走官方三段 `DialogFooter`（不再 `mx-0 mb-0 p-0`）；
   - 表单类：`permission-templates` 编辑、`domains` 通道/记录、`aliyun-ram`、`sms` 7 个（分组/模板/签名/通道新建/通道编辑/发送/签名审核；`<form>` 作为 `DialogContent` 直接 flex 子级 `min-h-0 min-w-0 flex-1 flex-col` 包裹 body+footer）、`pay` channels/products、`dive-profile`、`models-profile`、`token-api` template/apply、`apps-catalog`、`center`（创建/编辑）、`agent-attachments`、`invite-registrations`（双栏：外层 body 滚动、md+ `PermissionPicker` 自身滚动）；
   - 只读/长文本类：`token-api` devices、`one-time-secret-dialog`、`avatar-upload-dialog`、`stat-card-chart`、`pay-help-dialog`、`message-reader` 邮件标签、`webmail/shortcuts-dialog`。
   - 不滚动的小确认/短表单对话框**保持默认 `layout="default"` 路径不变**（不迁移、不回归）。
3. **规格**：`openspec/specs/console-ux` delta：ADDED「Dialog 三段标准布局（DialogBody 与 split）」「全站可滚动对话框迁到三段标准」；MODIFIED「Steps 组件 Sheet 内嵌形态」（dialog 形态改为 split 三段 + `DialogBody scrollable={false}`）与「Steps 对话框套用流程复用」（同上 + 保留全部既有 scenarios）。
4. **尺寸兼顾**：迁移保留各自宽度上限（`sm:max-w-md/lg/xl/2xl/3xl`、invite `w-[min(860px,...)]` 与 `md:h-[min(760px,88vh)]`）；原 `max-h-[90vh]` 对话框显式保留 `max-h-[90vh]`，原 `max-h-[calc(100dvh-2rem)]` 与 split 默认一致；无原上限的短表单用 split 默认 `max-h-[calc(100dvh-2rem)]`，不额外收紧；`domains` 新建域名通道恢复官方默认 `sm:max-w-sm`（不放宽到 `sm:max-w-xl`）。
5. **测试**：新增 `apps/web/src/components/ui/dialog.test.tsx`（默认路径不回归 / split 三段结构 / 唯一滚动区 / `scrollable={false}` / 390 触控 / 关闭钮避让）与 `apps/web/src/test/dialog-layout.ts` 断言辅助；受影响页面/块断言（oidc-clients、permission-templates、template-apply-dialog、invite-registrations、permission-picker、apps-catalog、center、agent-attachments、token-api、sms（含统计卡明细）、domains、aliyun-ram、pay-channels、pay-products、pay-help、dive、models、one-time-secret、avatar-upload、shortcuts、message-reader），全量 131 文件 / 1512 测试。
6. **证据**：`tools/screenshot-dialog-layout.mjs`（before=origin/main `05f83680` / after=`96539f3f`，同一 fixture/视口/主题）→ 主仓 `.agents/reports/hive/hive-dialog-layout-standard/`：1440 dark/light + 390 dark/light，8 个代表对话框（含长内容滚动时 header/footer 固定、gap 前后对比）共 64 张；manifest 真实采样 `headerGap` / `bodyScrollable` / `primaryScroller` / `footerVisible` / `footerNoNegativeMargin` / `overflowOk` / `touchOk` / `pageErrors` / `afterScroll` 等，`gen-dialog-layout.mjs` 生成 `steps.json` 并由 `apps-catalog/scripts/e2e-report-gen.mjs` 生成 `report.html`（脚本生成、禁手写、UNCOVERED=0、绑定最终 head、实跑全量 vitest）。

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `console-ux`：Dialog 收编层新增 `DialogBody` 与 `layout="split"` 三段标准布局（默认路径不回归）；全站可滚动/带页脚对话框统一迁到三段；Steps 内嵌向导复用同一三段结构。

## Impact

- Web 组件：`apps/web/src/components/ui/dialog.tsx`、`components/blocks/{one-time-secret-dialog,avatar-upload-dialog,stat-card-chart,template-apply-dialog}.tsx`、`components/webmail/{message-reader,shortcuts-dialog}.tsx`。
- Web 路由：`routes/admin/{oidc-clients-page,permission-templates-page,invite-registrations-page,apps-catalog-page,center-page,agent-attachments-page}.tsx`、`routes/{domains-page,aliyun-ram-page,sms-page}.tsx`、`routes/pay/{channels-page,products-page,pay-help-dialog}.tsx`、`routes/apps/{dive/dive-profile-dialog,models/models-profile-dialog}.tsx`、`routes/apps/token-api/{token-api-template-dialog,token-api-apply-dialog,token-api-devices-dialog}.tsx`。
- 未触碰（其它 lane 拥有）：`routes/tokens-page.tsx`、`components/blocks/page-footer.tsx`/`page-chrome.tsx`/`app-shell.tsx`、`glass.css`、`components/webmail/compose-dialog.tsx`（自带独立写信浮层布局，未迁，见 Non-Goals）。
- 测试/工具/规格：`components/ui/dialog.test.tsx`（新）、`test/dialog-layout.ts`（新）、受影响测试 22 文件（含新增 `message-reader.test.tsx`）、`tools/screenshot-dialog-layout.mjs`（新）、`openspec/changes/feat-hive-dialog-layout-standard/**`。
- 后端/接口：无变更。

## Non-Goals

- 不改 `routes/tokens-page.tsx`（tokens lane 拥有创建令牌对话框，最近合并的 Steps 迁移另案）；不改 mobile-header-autohide lane 文件；不迁所有无语义滚动的小确认/短表单对话框（继续默认 layout）。
- 不改 `AlertDialog`/`ConfirmDestructive`（确认框非滚动 Dialog，不在三段范围）。
- 不改 `components/webmail/compose-dialog.tsx` 的桌面右下浮动写信窗（其 `flex flex-col` 全屏/浮窗形态自带 header/body/footer 边界，本轮未迁，登记为后续项）。
- 不改 `components/blocks/steps.tsx` 组件本体（`variant`/布局类不变；调用方迁到三段后 `steps-content` 仍是唯一滚动区）。
- 不部署生产、不上传 alpha、不合并 main。
