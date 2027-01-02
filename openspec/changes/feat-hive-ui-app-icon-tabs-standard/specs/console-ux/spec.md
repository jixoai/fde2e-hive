# console-ux Specification (delta: feat-hive-ui-app-icon-tabs-standard)

## ADDED Requirements

### Requirement: 页面级筛选 Tabs 标准件（PageTabs）

页面级筛选/视图切换的 Tabs MUST 使用标准件 `PageTabs` / `PageTabsList`（`components/blocks/page-tabs.tsx`），内部只用 shadcn 官方 `Tabs`/`TabsList`/`TabsTrigger`。`page-tabs.tsx` 之外 MUST NOT 对 `TabsList`/`TabsTrigger` 覆盖 `h-auto`、`flex-wrap`、`max-md:h-*`、`max-md:min-h-*`、`min-h-*`（lint `agent-ui/no-tabs-geometry-override`）。`/apps` 分类、应用中心、组织子页/详情、申请审核、接入向导、工作邮箱、交易子导航/帮助、短信频道与详情视图 MUST 使用该标准件。

#### Scenario: 移动端页签不折行、不压缩、不溢出底槽

- **WHEN** 在 390 视口渲染 `/apps` 分类筛选（或任一使用 `PageTabs` 的页面级 Tabs）
- **THEN** `TabsList` 计算高度为 48px、class 含 `max-md:h-12` 与 `overflow-x-auto`、不含 `h-auto`/`flex-wrap`；每个触发器计算高度为 47px（≥44 触控）且不溢出列表底边；点击页签触发 `onValueChange`（纯深链页签触发路由跳转）

#### Scenario: 桌面端保持官方高度

- **WHEN** 在 1440 视口渲染 `/apps` 分类筛选
- **THEN** `TabsList` 计算高度为 32px、触发器为 31px；横向无页面溢出；分类切换后卡片按分类过滤、切回「全部」恢复

#### Scenario: 标准件之外禁止几何覆盖

- **WHEN** 业务文件在 `page-tabs.tsx` 之外对 `TabsList`/`TabsTrigger` 写 `h-auto`/`flex-wrap`/`max-md:h-*`/`max-md:min-h-*`/`min-h-*`
- **THEN** `agent-ui/no-tabs-geometry-override` 报 error（`pnpm lint --deny-warnings` 失败），引导改用 `PageTabs`；确需例外时必须写 `oxlint-disable-next-line agent-ui/no-tabs-geometry-override -- 原因`

### Requirement: 侧栏标准应用图标（AppIcon inline）

hive 侧栏「应用」组对应真实应用的条目与系统组 `/tokens` MUST 在 `nav-items.ts` 用 `appKey` 声明（与 lucide `icon` 互斥），侧栏与命令面板 MUST 用 `<AppIcon appKey inline className="size-4" />` 渲染标准应用图标；非应用组条目与 `/apps` 目录入口沿用 lucide `icon`。lint `agent-ui/require-app-nav-icon` 门禁：`appKey` 与 `icon` 不得并存，「应用」组已知应用路径缺 `appKey` 即 error。

#### Scenario: 应用组条目渲染标准应用图标

- **WHEN** 以 admin 打开 hive 侧栏
- **THEN** 「应用中心」「错误监控」「技能库」「Chat 应用」「Magpie 服务」「API 令牌」「交易」等条目内为 `[data-slot="app-icon"]`（16×16、`size-4`、无 `rounded-*`/`glass-control`），有母图 key 渲染 `{centerOrigin}/icons/{key}/32.png`，无母图 key 渲染 `size-full` lucide 字形；「员工列表」等非应用组条目仍为 lucide 图标（无 `app-icon`）；「应用目录」入口仍为 lucide 网格

#### Scenario: nav-items 约束

- **WHEN** `nav-items.ts` 的条目同时写 `appKey` 与 `icon`，或「应用」组已知应用路径（如 `/pay`）缺 `appKey`
- **THEN** `agent-ui/require-app-nav-icon` 报 error

### Requirement: 应用图标 lint 门禁（no-app-icon-crop）

应用图标 MUST NOT 叠 CSS 圆角裁剪：`agent-ui/no-app-icon-crop` MUST 对以下三种情况报 error —— `<AppIcon>` 的 className 出现 `rounded-*`/`overflow-hidden`/`object-cover`；`components/blocks/app-icon.tsx` 之外的裸 `<img>` 使用 `/icons/` 或 `appIconUrl`；`AppIcon` 之外手写 `data-slot="app-icon"` 的图标 tile。规则与其余 `agent-ui/*` 同门槛（error，`--deny-warnings` 全仓 0 诊断；disable 必须带 `-- 原因`）。

#### Scenario: 坏样例被拦截、好样例放行

- **WHEN** 用 `scripts/lint-agent-ui-rules.test.mjs` 对坏样例（`<AppIcon className="size-8 rounded-xl" />`、`<img src="/icons/x.png">`、手写 `data-slot="app-icon"`）与好样例（`AppIcon` 标准用法、`app-icon.tsx` 自身、`page-tabs.tsx`、`nav-items.ts` 合规条目）运行 oxlint
- **THEN** 坏样例逐条报 `agent-ui/no-app-icon-crop` / `no-tabs-geometry-override` / `require-app-nav-icon` error 且退出码非 0；好样例 0 error、退出码 0；仓库根 `pnpm lint --deny-warnings` 0 warnings / 0 errors
