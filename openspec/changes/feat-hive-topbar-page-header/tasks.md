# Tasks: feat-hive-topbar-page-header

## S. 规格

- [x] S1 proposal + console-ux delta（MODIFIED 统一全局壳层 + ADDED 顶栏页面身份与操作归属）；`openspec validate feat-hive-topbar-page-header --strict` 通过

## I. 壳层与组件

- [x] I1 `components/blocks/page-chrome.tsx`：`createPageChromeStore` / `PageChromeProvider`（外置 store：title/titleText/meta/metaText 注册状态）、`usePageChrome`、`usePageIdentity`、`flattenText`；无 provider 安全降级
- [x] I2 `components/blocks/page-header.tsx`：props 收敛为 `title/meta/actions/className`（删 `eyebrow/description`）；layout effect 注册标题/meta、卸载按 id 清理；内容区只渲染 actions 条；无标题块、无 h1
- [x] I3 `routes/app-shell.tsx`：单 `<header data-slot="app-topbar">` 网格（<lg 两行：工具行 + 身份行，meta <sm 另起小行；≥lg 单行：侧栏开关│分组›h1+meta … 作用域/徽章/⌘K/通知/主题/账户）；`Breadcrumb` 官方件承载分组与 h1；`group===title`/空分组抑制；`<SidebarInset aria-labelledby="page-title">`；删除内容区 `Breadcrumb`；webmail 例外保持
- [x] I4 `glass.css`：`--header-height` 56px（`max-width:1023px` → 108px，两行顶栏含 meta 折行）；AppShell 移除内联变量；更新 admin-console README 尺寸与组件表

## P. 页面适配

- [x] P1 全部 `PageHeader` 调用删 `eyebrow/description`；静态说明删除；动态事实（domains/sms/aliyun-ram/audit/pay 详情/skills 详情/bugsink 位置）改 `meta`
- [x] P2 列表页 actions 并入 Toolbar：admin accounts/customers/invite-registrations/mailboxes/permission-templates/orgs/agent-attachments；tokens/tunnels；pay orders/products/notifications；bugsink projects/issues
- [x] P3 无 Toolbar 页面保留 `PageHeader` actions 条（右对齐、窄屏满宽 ≥44px）；pay 详情骨架/错误分支删重复 PageHeader
- [x] P4 重复 h1 降 h2：webmail message-reader、contact 线索箱/线索详情、accounts-home hero、pay app-detail skeleton；`contact-page` 工作区高度只扣顶栏 + 1rem（lg 1.5rem）
- [x] P5 冗余清理：aliyun-ram/chat/magpie/points 页头「仅管理员」徽章删除；admin accounts 作用域说明 Alert 删除；pay 静态 eyebrow 删除；skills VIEW_META.eyebrow 删除；skills-detail 描述回内容区、meta 改「版本 · 投递方式」；bugsink issues 的「项目列表」并入 Toolbar；reconciliation 刷新并入 Tabs 同行 Toolbar；tokens/invite/tunnels Toolbar 右群组统一 `div.ml-auto`

## T. 测试

- [x] T1 `page-chrome.test.tsx`（新）+ `page-header.test.tsx`（重写：注册/更新/卸载、actions 条、无 provider、无 h1）
- [x] T2 `app-shell.test.tsx` 扩充：唯一 h1 / fallback 与注册替换 / 分组抑制（accounts 与同名） / actions 留 main 不进顶栏 / webmail 例外 / 两行 header 单 h1 / main aria-labelledby / 长标题完整文本 / ReactNode 标题与 meta 的 titleText·metaText / 窄屏 meta 不隐藏且有 title+sr-only / 两入口与 390 类回归；`ChromeTitleProbe` 以 `role=heading aria-level=1` 镜像并且不渲染真实 h1（另补单 h1 契约断言）
- [x] T3 页面单测装配补 `PageChromeProvider` + 标题探针（list-harness 与自定义 harness），更新受影响标题/文案断言；全量 `pnpm --filter @fde2e-hive/web test` 通过
- [x] T4 `test/single-h1-contract.test.tsx`（新）：源码扫描禁止页面再渲染 `<h1>`（仅 app-shell 允许）+ 运行时 PageHeader 不渲染真实 h1

## E. 证据与门禁

- [x] E1 `tools/screenshot-topbar-page-header.mjs`（before/after，mock API，overflow/pageerror + DOM 断言：h1/位置/meta/title/sr-only/窄屏 108）；before=e1cbd33e worktree、after=本分支；1440/1024/390/375 × dark/light × 26 状态 60 张矩阵（组织/能力/隧道/交易与详情/邮箱/accounts/域名/短信/RAM/审计/线索/技能/错误监控/设置/令牌/邀请/对账）
- [x] E2 `.agents/reports/hive/hive-topbar-page-header/`：manifest.json → gen 脚本生成 steps.json → `apps-catalog/scripts/e2e-report-gen.mjs` 生成 report.html/index.html
- [x] E3 门禁：web test、typecheck、`pnpm lint`（vp lint --deny-warnings）、`pnpm audit:contrast`、`openspec validate --strict`、`git diff --check`

## D. 提交

- [x] D1 显式路径 `git add` 提交并推送 `origin feat/topbar-page-header`（trailer `🤖jixoai/fde2e-hive@tide73⌨️`）；回收 before/after dev server 进程
