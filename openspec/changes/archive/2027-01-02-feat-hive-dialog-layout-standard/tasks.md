# Tasks: feat-hive-dialog-layout-standard

## S. 规格

- [x] S1 事实盘点：官方 base-nova `dialog.tsx` 对照（`grid gap-4 p-4` / Header gap-2 / Footer `-mx-4 -mb-4 border-t bg-muted/50 p-4`，无 DialogBody）；全站 72 处 `<DialogContent>`（非测试 45 文件）+ 62 处 `<DialogFooter>`，识别整框滚动 / `gap-0 p-0` / 手工抵消 footer 负 margin 的对话框清单
- [x] S2 proposal + tasks + `openspec/changes/feat-hive-dialog-layout-standard/specs/console-ux/spec.md`（ADDED×2：Dialog 三段标准布局、全站可滚动对话框迁到三段；MODIFIED×2：Steps Sheet 内嵌形态、Steps 对话框套用流程复用，保留既有 scenarios）；`openspec validate feat-hive-dialog-layout-standard --type change --strict --json` valid 0 issues

## C. 组件：Dialog 收编层三分段

- [x] C1 `apps/web/src/components/ui/dialog.tsx`：`DialogContent layout?: "default" | "split"`（默认保持官方 `grid gap-4 p-4 sm:max-w-sm` 逐字不变；split = `flex flex-col max-h-[calc(100dvh-2rem)] gap-0 overflow-hidden p-0`）；新增 `DialogBody`（`min-h-0 flex-1 overflow-y-auto overscroll-contain`，split 下 `px-4 py-2 gap-4`，`scrollable={false}`/`padded={false}`）；`DialogHeader`/`DialogFooter` 经 `DialogLayoutContext` 在 split 下切三段内距（header `shrink-0 px-4 pt-4 pb-2` + 关闭钮避让；footer 官方 `border-t bg-muted/50 p-4 rounded-b-xl` 去负 margin + `shrink-0`）；头注记录官方出处与增补点
- [x] C2 `apps/web/src/components/ui/dialog.test.tsx`（新）：默认路径不回归 / split 三段 / 唯一滚动区 / `scrollable={false}` / `showCloseButton=false` / 390 触控 / 官方类命名；`apps/web/src/test/dialog-layout.ts`（新）断言辅助

## M. 迁移：共享块 + 页面对话框到 split 三段

- [x] M1 共享块：`one-time-secret-dialog`、`avatar-upload-dialog`、`stat-card-chart`、`template-apply-dialog`（`TemplateApplyStepsDialog`：split + `DialogBody scrollable={false} padded={false}` + `Steps variant="dialog"` + 官方三段 `DialogFooter`）、`webmail/message-reader`（邮件标签）、`webmail/shortcuts-dialog`
- [x] M2 Steps 内嵌：`admin/oidc-clients-page`（注册向导 split + body(scrollable=false/padded=false)；详情 split + body + 关闭 footer）、`admin/permission-templates-page`（套用/批量经 `TemplateApplyStepsDialog` 自动三段；编辑模板 split）；header 与步骤条间保留 `pb-2` 三段内距
- [x] M3 表单类页面：`admin/{apps-catalog-page,center-page,agent-attachments-page,invite-registrations-page}`、`domains-page`、`aliyun-ram-page`、`sms-page`（7 个：分组/模板/签名/通道新建/通道编辑/发送/签名审核；`<form>` 作 `DialogContent` 直接 flex 子级包裹 body+footer）、`pay/{channels-page,products-page,pay-help-dialog}`、`apps/dive/dive-profile-dialog`、`apps/models/models-profile-dialog`、`apps/token-api/{token-api-template-dialog,token-api-apply-dialog,token-api-devices-dialog}`
- [x] M4 触控：迁移后 split 对话框页脚按钮/关闭钮带 `max-md:h-11 pointer-coarse:h-11`（关闭钮 `max-md:size-11 pointer-coarse:size-11`）；保留各自宽度/高度上限（`sm:max-w-*`、invite `md:h-[min(760px,88vh)]`）
- [x] M5 既有不滚动小确认对话框保持默认 `layout="default"` 路径（未改动，回归由全量 131 文件测试覆盖）

## T. 测试与门禁

- [x] T1 页面/块断言：`oidc-clients-page.test` / `permission-templates-page.test` / `template-apply-dialog.test`（Steps 三段：header 内距 + body 不滚 + footer 固定无负 margin + steps-content 唯一滚动）；`invite-registrations-page.test` / `permission-picker.test` / `apps-catalog-page.test` / `center-page.test` / `agent-attachments-page.test` / `token-api-app.test`（模板/设备详情/批量应用）/ `sms-page.test`（含统计卡明细）/ `domains-page.test` / `aliyun-ram-page.test` / `pay-channels.test` / `pay-products.test` / `pay-help.test` / `dive-app.test` / `models-app.test` / `one-time-secret-dialog.test` / `avatar-upload-dialog.test` / `shortcuts-dialog.test` / `message-reader.test`
- [x] T2 门禁：`pnpm --filter @fde2e-hive/web test`（131 文件 / 1512 测试全绿）、`typecheck` 0 错、改动 48 个 Web 文件 `vp lint --deny-warnings` 0 warnings / 0 errors（含清理 `token-api-apply-dialog` 既有 4 错 + 1 警）、`pnpm audit:contrast` 40/40 PASS、`openspec validate --strict` valid

## E. 证据与交付

- [x] E1 `tools/screenshot-dialog-layout.mjs`（before=origin/main `05f83680` / after=`96539f3f`；两套 worktree 重采 64 张；manifest 记录 head/base/setBinding/cleanWorktree；mock API 确定性 fixture；8 代表对话框 × 1440/390 × dark/light；采样 headerGap/bodyScrollable/primaryScroller/footerVisible/footerNoNegativeMargin/overflowOk/touchOk/pageErrors/afterScroll）→ 主仓 `.agents/reports/hive/hive-dialog-layout-standard/{before,after}/` 64 张
- [x] E2 `.agents/reports/hive/hive-dialog-layout-standard/gen-dialog-layout.mjs` 读 manifest 真实采样（含 head/base/setBinding 提交绑定核验）+ 实跑全量 vitest → `steps.json` → `apps-catalog/scripts/e2e-report-gen.mjs` → `report.html`（绑定最终 head `96539f3f`、base `05f83680`、UNCOVERED=0、断言由采样生成）
- [x] E3 显式路径 `git add` 提交并推送 `origin feat/dialog-layout-standard`（trailer `🤖jixoai/fde2e-hive@tide73⌨️`）；dev server 按 pid 回收
- [ ] 主代理独立三轴复核 → P0/P1 清零 → PR → CI 绿 → squash merge main → `openspec archive feat-hive-dialog-layout-standard`
