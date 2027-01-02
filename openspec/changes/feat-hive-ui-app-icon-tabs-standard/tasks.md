# Tasks: feat-hive-ui-app-icon-tabs-standard

## 1. AppIcon 标准件

- [x] 1.1 `components/blocks/app-icon.tsx`：字形兜底去 `rounded-xl`/`glass-control`/背景，裸 lucide 字形（`size-1/2`）；图片保持 `object-contain` 无裁剪
- [x] 1.2 新增 `inline?: boolean`（`size-4` 可覆盖、无底无内距、图片 32 档、字形 `size-full`）与可选 `src`
- [x] 1.3 应用中心两处裸 `<img>` 图标并入 `AppIcon src`（同无裁剪路径，失败回退字形）
- [x] 1.4 `app-icon.test.tsx`：图片/字形/inline/失败回退/显式 src 断言（可失败）

## 2. PageTabs 标准件与页面迁移

- [x] 2.1 新增 `components/blocks/page-tabs.tsx`：`PageTabs` + `PageTabsList`（桌面 h-8/移动 h-12、p-0 + 1px 透明底边、overflow-x-auto、触发 h-full flex-none shrink-0 whitespace-nowrap、NavLink 深链支持）
- [x] 2.2 迁移 `/apps` 分类筛选到 `PageTabs`（删 `h-auto max-w-full flex-wrap` 与 `max-md:min-h-11`），保留分类切换行为与测试语义
- [x] 2.3 迁移其余页面级筛选 Tabs（center / orgs / org-requests / org-detail / bugsink setup / webmail / pay-nav / pay-help / sms 频道与详情）到 `PageTabs(List)`
- [x] 2.4 `page-tabs.test.tsx` + `apps-catalog-page.test.tsx`（PageTabs 结构 / 切换 / 分类过滤）

## 3. 侧栏标准应用图标

- [x] 3.1 `nav-items.ts`：`NavItem.appKey?`；应用组 `center/contact/pay/bugsink/skills/dive/models/tokenapi/domains/tunnels/webrtc/chat/magpie/mail` + 系统组 `tokens` 设 appKey 并移除 lucide `icon`
- [x] 3.2 `app-sidebar.tsx` + `command-palette.tsx`：有 `appKey` 渲染 `<AppIcon appKey inline className="size-4" />`，否则 `item.icon`
- [x] 3.3 `app-sidebar.test.tsx`：应用组 `[data-slot=app-icon]`（母图/字形）、非应用组仍 lucide、应用目录走 lucide 网格

## 4. Lint 门禁

- [x] 4.1 `tools/lint/agent-ui-plugin.mjs`：新增 `no-app-icon-crop` / `no-tabs-geometry-override` / `require-app-nav-icon` 三条 error 规则
- [x] 4.2 `vite.config.ts` 注册三条规则；存量 `apps/web` 3 处既有 error 与根仓 30 条 warn 清零，`pnpm lint` 全仓 0 warnings / 0 errors
- [x] 4.3 `scripts/lint-agent-ui-rules.test.mjs`：3 条规则坏样例报 error、好样例不报（`node --test`）

## 5. 门禁 / 证据 / 规格

- [x] 5.1 `tools/screenshot-app-icon-tabs-standard.mjs` + `.agents/reports/hive/hive-app-icon-tabs-standard/`（before/after × 1440/390 × dark/light，/apps 分类 tabs + 侧栏应用图标，manifest head/base/setBinding/cleanWorktree）
- [x] 5.2 生成 steps.json → report.html（脚本生成，0 FAIL，UNCOVERED=0）
- [x] 5.3 门禁：web 全量 vitest、typecheck、`pnpm lint`、改动文件 `vp lint --deny-warnings`、contrast 40/40、openspec strict、`git diff --check`
- [x] 5.4 提交推 `origin feat/hive-app-icon-tabs-standard`（不合并/不部署/不上传），按 pid 回收本地 dev server 并 lsof 留证
