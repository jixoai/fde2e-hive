# Tasks: feat-hive-pagination-footer

> 本 change 由 Hive 前端实现子代理自主闭环（worktree `hive-pagination-footer`）；独立复核 / 合并 / 部署由主代理承接。

## S. 规格

- [x] S1 proposal + console-ux delta（ADDED「标准分页页脚 PaginationFooter」「列表分页统一迁移至标准页脚」）；
  `openspec validate feat-hive-pagination-footer --type change --strict` 通过
- [x] S2 盘点现状：9 个 `DataPagination` 页面 + 8 处手写分页（含 `pay/system`、`invite-registrations`）与
  `agent-quick-access` 非分页例外；对齐 `PageFooter`/`PageChrome` 现有注册机制（后注册者为准）

## I. 实现

- [x] I1 `components/blocks/data-pagination.tsx`：新增 `PaginationFooter`（复用 `PageFooter`；`total<=0` 不渲染；
  桌面范围+Select+页码窗口+上下页；窄屏紧凑单行隐藏 Select/数字页码、44px；真实 `hrefFor` 链接；`pageCount`/`hasNext`/
  `rangeLabel`/可选选择器支持；共享内部控件避免第二套样式）
- [x] I2 `components/blocks/page-footer.tsx`：注释写明 SaveBar 与分页不共存（同页同时出现按后注册者为准；本轮不新增机制）
- [x] I3 9 个 `DataPagination` 页面迁移：`tunnels-page.tsx`、`domains-page.tsx`（同页双列表活动切换单层页脚）、
  `sms-page.tsx`、`admin/mailboxes-page.tsx`、`admin/org-creation-requests-page.tsx`、`admin/oidc-clients-page.tsx`、
  `apps/points-manage-page.tsx`、`apps/skills/skills-catalog.tsx`、`apps/skills/skills-activity.tsx`
- [x] I4 8 处手写分页迁移：`admin/accounts-page.tsx`、`admin/agent-attachments-page.tsx`、`agent-attachments-page.tsx`、
  `audit-page.tsx`、`contact-page.tsx`（全高工作区扣 `--footer-height`）、`pay/orders-page.tsx`（limit/offset 语义映射）、
  `pay/system-page.tsx`（交易审计）、`admin/invite-registrations-page.tsx`
- [x] I5 删除手写分页组件/按钮与未用导入；不改 `apps-catalog-page.tsx`、`ui/dialog.tsx`、`blocks/steps.tsx`、`routes/tokens-page.tsx`、`server/**`

## T. 测试与门禁

- [x] T1 新增 `components/blocks/pagination-footer.test.tsx`：`total=0` 不渲染/不注册；桌面完整；窄屏隐藏类与 44px；
  真实链接 href + 左键拦截；无总数契约覆盖；provider 下 portal 进 app-footer；`--footer-height` 安全区 CSS 单源
  （每条断言写明失败条件）
- [x] T2 `app-shell.test.tsx`：`PaginationFooter` 经壳层 footer 渲染（sticky bottom-0 + glass-panel + `data-has-footer`）
- [x] T3 受影响页面测试更新（9+8 页）：footer 进入 `[data-slot="app-footer"]`、范围计数/翻页/URL 同步/筛选重置保持；新增/改写断言均写明失败条件（如「若仍内联手写分页则 pagination-footer 不存在」「若 total>20 才出现则 11 条无范围计数」），另修 mobile-lists 卡片列表定位（分页 `<ul role=list>` 二义）与 contact 高度含 `--footer-height`
- [x] T4 `pnpm --filter @fde2e-hive/web test` 全量绿（记录文件/测试数）
- [x] T5 `pnpm --filter @fde2e-hive/web typecheck` 0 错；改动文件 `vp lint --deny-warnings` 0 诊断；`pnpm audit:contrast` 40/40 PASS；`git diff --check` 干净
- [x] T6 `openspec validate feat-hive-pagination-footer --type change --strict` valid

## E. 证据与交付

- [x] E1 `tools/screenshot-pagination-footer.mjs`：before=`origin/main` 快照（base `1874e4ae`）/ after=本分支；mock API
  确定性 fixture；1440×900 / 390×844 × dark/light；页面 `tunnels`、`domains`、`audit`（`/audit`）、`admin/accounts`
  （`/users`）、`agent-attachments`（`/agent-attachments`）、`pay/orders`；采样 footer sticky/位置/高度、页脚内按钮 44px、
  无横向溢出、pageErrors、页码链接；manifest 含 head/base/setBinding/cleanWorktree 与 PNG mtime 对表
- [x] E2 主仓 `.agents/reports/hive/hive-pagination-footer/`：before/after、manifest.json、`gen-pagination-footer.mjs`
  实跑全量 vitest + 门禁 + `git diff --name-only <base>..HEAD` 逐文件覆盖表（UNCOVERED=0）→ `steps.json` →
  `apps-catalog/scripts/e2e-report-gen.mjs` 生成 `report.html`/`index.html`；PASS 0 FAIL；证据绑定最终 head
- [x] E3 显式路径 `git add` 提交并推送 `origin feat/hive-pagination-footer`（commit trailer
  `🤖jixoai/fde2e-hive@tide73⌨️`）；不 amend 已推提交；回收 before/after dev server 与临时 before worktree


## R. 审查门禁（由主代理另派独立子代理执行，实现方不兼任、不勾选）

- [ ] **R-A 安全红队**：无新增接口/输入注入面（纯前端页脚迁移）；`PaginationFooter` 仅渲染既有 `hrefFor` 链接，无新请求路径；未改 `apps-catalog-page.tsx`、`ui/dialog.tsx`、`blocks/steps.tsx`、`routes/tokens-page.tsx`、`server/**`。
- [ ] **R-B 功能链路**：翻页请求参数/URL 同步/筛选重置在 9+8 页面保持；`/pay/orders` 无总数契约按 `pageCount`/`hasNext`/`rangeLabel` 映射；`/domains` 同页双列表单层页脚活动切换；`/agent-attachments` 1 页显示范围计数、0 行不显示。
- [ ] **R-C 视觉与设备**：1440/390 × dark/light 6 代表页面截图矩阵（48 张）；footer sticky/贴底/高度、页脚按钮 44px、无横向溢出、单层 footer、页码真实链接。

## D. 提交

- [x] D1 显式路径 `git add` 提交并推送 `origin feat/hive-pagination-footer`（trailer `🤖jixoai/fde2e-hive@tide73⌨️`）：`015b60c8`（实现+测试+OpenSpec+截图工具）→ `eb37708f`（截图工具 before/after 绑定修正）
- [x] D2 rebase 到最新 origin/main `5aa6d068`（工作区 stash → rebase → pop，无冲突）；证据重采绑定最终 HEAD `eb37708f`；dev server 按 pid 回收（13660/13662 无监听）；临时 before worktree 已 `git worktree remove`
