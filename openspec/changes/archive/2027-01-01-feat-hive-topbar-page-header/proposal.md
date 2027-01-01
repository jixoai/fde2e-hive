# Proposal: feat-hive-topbar-page-header

## Why

Owner 2026-12-31 指令：内容区顶部又有不可点的面包屑（分组 + 标题）与页面自己的 `PageHeader`（`h1` 标题 + 可选说明 + actions），与全站顶栏形成「三行身份」——顶栏一行、面包屑一行、标题一行；同一信息重复出现（侧栏已高亮当前位置，面包屑与标题再各说一次），首屏可用高度被身份区吃掉约 90px。要求把页面身份（分组/面包屑 + 标题）整合进 topbar，并做减法与重新设计，而不是把两行硬塞进一行。

现状（origin/main e1cbd33e）：
- `routes/app-shell.tsx` 的 `<header>` 为唯一顶栏（侧栏开关、`ScopeSwitcher`、令牌登录徽章、搜索/通知/主题/头像）；
- 内容区 `max-w-page-wide` 容器顶部渲染 `<Breadcrumb>`（`meta.group` + `meta.title`，均不可点），随后 `<Outlet/>`；
- 页面自身渲染 `PageHeader`（`h1` 24px 标题 + 可选 `actions` + 遗留 `eyebrow/description`），56 个文件引用（其中约 50 个路由页）。

## 设计结论（信息层级与减法）

1. **顶栏成为唯一页面身份（desktop ≥1024 单行）**：
   `[侧栏开关] │ [面包屑：分组（muted，不可点）› h1 页面标题（truncate）+ 动态事实 meta]   ……    [作用域切换器] [令牌登录徽章] [⌘K] [通知] [主题] [账户]`
   - 标题用真正的 `<h1 id="page-title">`，`<main aria-labelledby="page-title">` 让主内容区以页面标题命名；全站**唯一 h1**（页面内容里的 h1 一律降为 h2）。`<header data-slot="app-topbar">` 位于 `<main>`（`SidebarInset`）内——语义上是顶栏 landmark 标记，不是独立于 main 的 banner。
   - 面包屑保留 shadcn 官方 `Breadcrumb` 语义（`nav aria-label="breadcrumb"`），但分组不再是独立一行：分组成员只是上下文标签（分组不是页面，不做假链接），与标题同行；`group === title`（accounts 扁平入口、权限模板等）时抑制分组，避免重复。
   - 长标题 `truncate` + `title` 提示，DOM 保留完整文本（读屏可读全名）；ReactNode 标题也经 `flattenText` 产出 `titleText`；动态标题（组织名 / 应用名 / 交易单号 / 技能名 / 技能库子视图）经注册后替换路由默认标题。
   - 动态事实（`域名管理 · 1 个通道 · 1 个域名`、短信 `1 个频道 · ops`、RAM 计数、审计「当前作用域：…」、pay 详情 appid/角色/归属、bugsink 事故位置、技能版本/投递方式）作为 `meta` 跟随标题，窄屏也不隐藏（<sm 标题一行 + meta 另起一行；截断视觉段 `aria-hidden` + 纯文本 `title` + `sr-only` 全文）；**静态说明句全部删除**（删除测试：删掉不影响使用）。技能描述从 meta 移回内容区首段完整显示。
2. **减法清单**：
   - 删除内容区面包屑整行（不再有 `max-w-page-wide` 内的 breadcrumb）；
   - 删除页面标题整行（`PageHeader` 不再渲染 h1/标题块，只保留可选的 actions 槽）；
   - 删除静态 `eyebrow` 与 `description`（前端标准「界面文案禁说明文字」）：`PageHeader` 移除这两个 prop；约 60 条说明句全部移除；
   - 删除重复/无效徽章与说明：`仅管理员可见`（路由已守卫）、员工列表页作用域 Alert（说明文字）；
   - 删除 pay 详情骨架/错误分支里的重复 `PageHeader`（顶栏路由默认标题兜底）。
3. **页面 actions 归属**：
   - 有 `Toolbar` 的列表页（员工/客户/邀请注册/邮箱管理/组织/权限模板/API 令牌/隧道/交易应用订单商品通知/错误监控项目与问题/挂靠）：**actions 合并进 Toolbar 同一行**（搜索筛选在左、动作在右），列表页从「标题行 + 工具栏行」减为「工具栏一行」；
   - 无 Toolbar 的页面（详情/设置/应用子页）：`PageHeader` 只渲染右对齐 action 条（`data-slot="page-header"`），无标题、无说明；移动端动作满宽可达（≥44px）。
4. **窄屏（<1024 两行同一 header）**：
   - 同一 `<header>` 内网格两行：第一行 `[侧栏开关] [作用域切换器] …… [⌘K][通知][主题][头像]`，第二行 `[h1 标题][meta][令牌登录徽章]`；仍是同一个 sticky 顶栏（不是内容区第二行身份），`--header-height` 由 glass.css 在 `<1024` 档设为 108px（`calc(var(--spacing) * 27)`，含 title/meta 两行），webmail/contact 等全高工作区自动适配；
   - 只有一个 h1 DOM 节点（CSS 网格摆放，不复制两份）；390/375 无横向溢出、触控 ≥44px。
5. **两入口**：accounts 入口顶栏无作用域切换器，面包屑只有标题（`group===title` 抑制），首页 fallback 标题「首页」+ hero 用户名降为 h2；账户菜单「Hive 管理端」入口不变。hive 入口保持作用域切换器与分组面包屑。
6. **例外布局**：webmail `/mail` 仍为无 padding 三栏全高工作区，不挂 `PageHeader`，顶栏 fallback 标题「应用 › 邮件」；邮件正文主题 h1 降为 h2。`/contact` 三栏工作区同理（顶栏「应用 › 联系线索」，线索箱/线索标题降 h2），`WORKSPACE_FRAME` 高度仅扣顶栏与上边距（不再扣面包屑行）。
7. **五态与可访问性**：加载/空/错/权限/成功五态保持；加载/错误分支可由顶栏路由默认标题兜底（再无内容区重复标题）；焦点顺序仍由「跳到主要内容」起首，顶栏标题不可聚焦（非交互，无假链接），图标按钮 `aria-label` 不变，焦点环沿用官方 Button `focus-visible`。

## What Changes

1. **新增 `page-chrome.tsx`**：`createPageChromeStore` / `PageChromeProvider` / `usePageChrome` / `usePageIdentity` / `flattenText`。Provider 持外置 store（注册表：id → 标题/meta + 纯文本 titleText/metaText + 注册序号），`PageHeader` 通过两个 layout effect 注册（随渲染依赖更新）并在卸载时只清理自己的 id；壳层只经 `useSyncExternalStore` 订阅身份快照（actions 不经过 store，留在内容区由 `PageHeader` 自渲染）。
2. **重构 `PageHeader`**：props 收敛为 `title`（ReactNode，必需）、`meta?`（动态事实）、`actions?`、`className?`；删除 `eyebrow` / `description`。无 provider（独立挂载/单测）时只渲染 actions；有 provider 时标题与 meta 进顶栏、actions 留在内容区 action 条。
3. **重构 `AppShell` 顶栏**：单 `<header>` 网格（<lg 两行 / ≥lg 单行）；左/上为 `Breadcrumb` + `h1#page-title` + meta；右/首行为作用域切换器、令牌登录徽章、⌘K、通知、主题、账户；`<SidebarInset aria-labelledby="page-title">`；删除内容区 `Breadcrumb` 与其行；webmail 例外保持。
4. **`glass.css`**：声明 `--header-height`（默认 56px，`max-width: 1023px` 时 108px），`AppShell` 不再内联覆写；同步更新 `design/accounts-domains/admin-console/README.md` 的壳层尺寸说明。
5. **页面适配（约 50 个路由文件 + 3 个组件）**：
   - 所有 `PageHeader` 调用去掉 `eyebrow/description`，静态描述删除、动态事实改 `meta`；标题保持各状态分支可用；
   - 带 Toolbar 的列表页把 actions 并入 Toolbar；
   - 删除重复 h1：`webmail/message-reader`、`contact-page`（线索箱/线索详情）、`accounts-home-page`（hero 用户名）、`pay/app-detail-page`（骨架 h1）；
   - 删除冗余徽章/Alert：`aliyun-ram-page`（仅管理员）、`chat-app`/`magpie-manage-page`/`points-manage-page`（仅管理员可见）、`admin/accounts-page`（作用域说明 Alert）；
   - `contact-page` 工作区高度改为只扣 `--header-height` 与上边距。
6. **规格**：`console-ux` MODIFIED「统一全局壳层」（顶栏含页面身份与唯一 h1、两行窄屏、内容区无面包屑）与 ADDED「顶栏页面身份与操作归属」（各场景）。
7. **测试**：
   - 新增 `page-chrome.test.tsx`（注册/更新/卸载清理/无 provider 行为/actions 不进顶栏）；
   - 重写 `page-header.test.tsx`；
   - `app-shell.test.tsx` 扩充：顶栏唯一 h1、注册标题替换 fallback、动态标题/ meta 更新、面包屑分组抑制规则（accounts）、actions 留在 main、webmail 例外、两行 header 结构（单 h1）、main aria-labelledby、长标题可读全名、键盘/aria/390 类不变、两入口菜单回归；
   - 新增 `test/single-h1-contract.test.tsx`：源码扫描禁止路由页再渲染 `<h1>`（唯一允许 `app-shell.tsx`），运行时 PageHeader 不渲染真实 h1；
   - 既有页面单测 via 测试 harness 补 `PageChromeProvider + 标题探针`（保持 `getByRole("heading", ...)` 语义与生产一致，探针不自渲染 `<h1>`），并更新受影响的标题/文案断言。

## Impact

- 新增：`apps/web/src/components/blocks/page-chrome.tsx`、`page-chrome.test.tsx`、`tools/screenshot-topbar-page-header.mjs`。
- 修改：`app-shell.tsx`、`page-header.tsx`、`glass.css`、约 50 个路由页、`webmail/message-reader.tsx`、`routes/contact-page.tsx`、`routes/accounts/accounts-home-page.tsx`、`design/accounts-domains/admin-console/README.md`、相关测试与测试装配（`src/test/list-harness.tsx` 等）。
- 规格：`openspec/changes/feat-hive-topbar-page-header/specs/console-ux/spec.md`。
- 后端/数据/接口：无变更。
- 证据：`.agents/reports/hive/hive-topbar-page-header/`（before=e1cbd33e / after=本分支，1440/1024/390/375 × dark/light，26 个状态 60 张矩阵（组织列表/组织详情/能力分配/隧道/交易/订单详情/应用与渠道详情/工作邮箱/accounts 首页/域名/短信/阿里云 RAM/审计/联系线索/技能详情/技能库/错误监控详情与列表/邮箱设置/注册策略/API 令牌/邀请注册/对账中心））。

## Non-Goals

- 不改路由表、导航分组、作用域切换语义、账户菜单项与登录/授权流程。
- 不改接口契约、筛选/分页 URL 约定与既有五态结构（仅标题/说明/操作条位置变化）。
- 不做分组面包屑的可点跳转（分组无 canonical 页面，不造死链/假交互）。
- 不把页面 actions 塞进顶栏（顶栏右侧留给全局控制；actions 并入 Toolbar 或内容区 action 条）。
- 不引入第三方组件/依赖；不手写仿制官方件；不改 vendor。
