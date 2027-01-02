# Proposal: feat-hive-ui-app-icon-tabs-standard —— 应用图标超椭圆无裁剪 + PageTabs 标准件 + 侧栏标准应用图标 + lint 门禁

## Why

Owner 2027-01-02 三条反馈（另有一条 directory lane 之后处理）：

1. 「图标不可以用圆角裁剪！这是我们 fde2e 的全局规范因为我们全部使用超椭圆圆角的 macOS 风格的图标」——
   `AppIcon` 图片路径已无圆角，但无母图/加载失败时的 lucide 字形兜底仍是 `glass-control rounded-xl`
   圆角方块（生产 40px tile 圆角 19.6px），违反超椭圆全局规范；且缺少供侧栏 16px 使用的 `inline` 形态。
2. 「tabs 高度被异常压缩了」——`/apps` 分类筛选 `TabsList` 用 `h-auto flex-wrap` 被官方
   `group-data-horizontal/tabs:h-8` 压回 32px，而 390 触发器 `max-md:min-h-11`=44px → 触发器溢出
   32px 底槽（生产实测 list 32 / trigger 44），视觉上被压扁。
3. 「左侧导航栏，也应该用标准的应用图标」—— hive 侧栏「应用」组仍用 lucide `icon`，未用 `AppIcon`。
4. 「我说的那些问题，要 lint 化、标准组件化」—— 每条都要有可执行 lint 门禁 + 标准组件，不只是改一处。

## What Changes

1. **AppIcon 标准件（`components/blocks/app-icon.tsx`）**
   - 去掉字形兜底的 `glass-control`/`rounded-xl`/背景底片：无母图/失败只渲染裸 lucide 字形
     （`size-1/2`）；任何路径都不出现 CSS 圆角裁剪。图片保持 `object-contain`、无 rounded/overflow-hidden。
   - 新增 `inline?: boolean`（侧栏/菜单 16px）：容器 `size-4`（可被 className 覆盖）、无底、无内距；
     图片走 32 档、字形 `size-full`。新增可选 `src` 显式来源（应用中心预览/中心母图，走同一无裁剪路径）。
   - 保留 `data-image`。应用中心两处裸 `<img>` 图标并入 `AppIcon` 的 `src` 路径。
2. **PageTabs 标准件（新增 `components/blocks/page-tabs.tsx`）**
   - 页面级筛选/视图 Tabs 的唯一入口（`PageTabs` + `PageTabsList`），内部只用官方
     `Tabs/TabsList/TabsTrigger`。
   - 几何标准：桌面 `TabsList` h-8（32px，触发 h-full + 1px 透明底边 = 31px）；`<md` 列表 h-12
     （48px）、触发 h-full（47px ≥ 44 触控）；`p-0` + `overflow-x-auto` 单行横向滚动（禁
     `flex-wrap`/`h-auto`）；触发 `shrink-0 whitespace-nowrap flex-none`。
   - 迁移页面级筛选 Tabs：`/apps` 分类（`apps-catalog-page.tsx`）、`/apps/center` 视图、`/orgs`
     组织子页、`/org-requests` 申请状态、`/orgs/:id` 组织详情、`/apps/bugsink` SDK 语言、工作邮箱
     过滤、`/pay` 子导航、`/pay` 帮助对话框、`/sms` 频道与详情视图。卡片/对话框内无几何覆盖的
     Tabs 不迁。
3. **侧栏标准应用图标（`nav-items.ts` + `app-sidebar.tsx` + `command-palette.tsx`）**
   - `NavItem` 新增 `appKey?: string`（与 `icon` 互斥）：为「应用」组对应真实应用的条目设置
     `center/contact/pay/bugsink/skills/dive/models/tokenapi/domains/tunnels/webrtc/chat/magpie/mail`
     与系统组 `tokens`；无图标库母图的 key 走 AppIcon 字形兜底。
   - 侧栏与命令面板渲染：有 `appKey` 用 `<AppIcon appKey inline className="size-4" />`，否则继续
     `item.icon`（lucide）。选中/折叠/子项/focus 行为不变；其他导航组不强制换。
4. **Lint 化（`tools/lint/agent-ui-plugin.mjs` + 根 `vite.config.ts`）**
   - `agent-ui/no-app-icon-crop`：禁止 `<AppIcon>` className 出现 `rounded-*`/`overflow-hidden`/
     `object-cover`；禁止 `app-icon.tsx` 之外的裸 `<img>` 使用 `/icons/` 或 `appIconUrl`；禁止手写
     `data-slot="app-icon"` 的图标 tile。
   - `agent-ui/no-tabs-geometry-override`：`page-tabs.tsx` 之外 `TabsList`/`TabsTrigger` 的
     className 出现 `h-auto`/`flex-wrap`/`max-md:h-`/`max-md:min-h-`/`min-h-` 即 error。
   - `agent-ui/require-app-nav-icon`：仅 `nav-items.ts` —— `appKey` 与 `icon` 不得并存；「应用」组
     已知应用路径缺 `appKey` 即 error（`/apps` 目录本身除外）。
   - 规则已在 `vite.config.ts` 以 error 注册（含 `-- 原因` 才能 disable 的既有约束）；修掉存量入库
     `apps/web` 的 3 处既有 lint 错误与根仓 30 条 warn 使 `pnpm lint` 全仓 0 warnings/0 errors。
5. **测试**
   - `app-icon.test.tsx`（图片无裁剪/inline/字形裸化/失败回退/显式 src）、`page-tabs.test.tsx`
     （桌面 h-8、移动 h-12、overflow-x-auto、触发 h-full、aria-label、切换回调、深链 key）、
     `apps-catalog-page.test.tsx`（PageTabs 结构 + 分类切换）、`app-sidebar.test.tsx`（应用组
     `[data-slot=app-icon]`、非应用组仍 lucide），以及 `scripts/lint-agent-ui-rules.test.mjs`
     （3 条规则坏样例报错、好样例不报）。相关旧断言（oauth 字形 tile / 触控样式）同步改到新标准。
6. **规格 delta**：新增 `feat-hive-ui-app-icon-tabs-standard` change，`console-ux` + `app-catalog`
   两个 spec 增量（三轴交付门与 lint 门禁写入规格）。

## Impact

- 改 `apps/web/src/components/blocks/{app-icon,page-tabs,app-sidebar,command-palette,nav-items}.tsx`
  与对应测试；迁移 `apps/web/src/routes/{admin/apps-catalog-page,admin/center-page,admin/org-creation-requests-page,admin/org-detail-page,orgs/orgs-pages,pay/pay-nav,pay/pay-help-dialog,sms-page,apps/bugsink/setup-page}.tsx`、
  `apps/web/src/components/webmail/message-list.tsx`；改 `tools/lint/agent-ui-plugin.mjs`、
  `vite.config.ts`、`scripts/lint-agent-ui-rules.test.mjs`、`tools/screenshot-app-icon-tabs-standard.mjs`；
  少量既有 lint 清理（`chat-app.tsx`/`magpie-manage-page.tsx`/`dive-config.ts`/`models-config.ts` 及根仓 tools/qa/design 既有 warn）。
- 不改 `/apps` 目录内容/管理逻辑（另一 lane）、不改卡片管理对话框、不改 server、不改 `components/ui/*` 官方原语。
