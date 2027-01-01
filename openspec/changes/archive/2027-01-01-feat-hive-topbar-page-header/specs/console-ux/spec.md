# console-ux Specification (delta: feat-hive-topbar-page-header)

## MODIFIED Requirements

### Requirement: 统一全局壳层

控制台 SHALL 按 Host 提供两个入口：`account.fde2e.com` 是统一登录中心与用户端（人类账号登录、我的账号、已授权应用等消费级自助面）；`hive.fde2e.com` 是内部管理端（所有 internal 账号（human 与 agent）可建立会话并按能力使用应用自助页；员工管理/客户管理/企业管理/应用目录/权限模板/系统等管理组仅 internal admin 可用）。两入口各有壳层与导航但共享基础组件、材质与路由 canonical 表；同一入口内 MUST NOT 存在「用户页一套壳、管理页另一套壳」。管理端侧栏 MUST 为可折叠分组导航：员工管理、客户管理、企业管理、应用、权限模板、系统；非 admin 的 internal 员工在 hive 侧栏只看到「应用」组中能力门通过的条目，管理组整组隐藏；hive 顶栏 MUST 含页面身份（分组面包屑 + 页面标题 h1 + 可选动态事实）与作用域切换器、搜索、通知、主题切换与账户菜单；accounts 顶栏 MUST 仅含页面身份与搜索、通知、主题切换与账户菜单，无作用域切换器。顶栏（`<header data-slot="app-topbar">`，位于 `<main>`/`SidebarInset` 内，role=header 的顶栏 landmark；不是独立于 main 的 banner）MUST 是全站**唯一页面身份载体**：内容区 MUST NOT 再渲染面包屑行或页面标题行；窄屏（<1024px）身份行 MUST 仍在同一 sticky `<header>` 内（两行布局，动态 meta 在 <sm 另起一行且 MUST NOT 隐藏），不变成内容区第二条标题；`<main>` MUST 以页面标题命名（`aria-labelledby`）且全站唯一 `<h1>` 位于顶栏。

#### Scenario: 同一壳服务所有登录页

- **WHEN** 已登录用户依次访问同一入口下的 `/`、`/tunnels`、`/webrtc`、`/mail`、`/users`
- **THEN** 该入口内页面共用同一侧栏与顶栏（品牌标识、导航分组、页面身份、账户菜单一致；作用域切换器仅在 hive 管理端顶栏，accounts 无），仅内容区不同

#### Scenario: 移动端侧栏为抽屉

- **WHEN** 视口宽度 < 768px
- **THEN** 侧栏以抽屉（Sheet）呈现，顶栏保留抽屉触发钮（hive 顶栏另保留作用域切换器；accounts 无）与第二行页面身份，内容区不横向溢出

#### Scenario: 管理端导航分组

- **WHEN** 管理员展开 `hive.fde2e.com` 侧栏
- **THEN** 可见员工管理（含员工列表、能力分配、邮箱管理、邀请注册）、客户管理、企业管理、应用、权限模板、系统分组；应用分组内含应用目录、短信服务、阿里云 RAM、域名管理、隧道、WebRTC、工作邮箱、Chat 应用、Magpie 服务、积分管理、交易等；系统分组内含 OIDC 应用、API 令牌、审计日志、注册策略；不存在「子账号」「账户管理」旧导航名

#### Scenario: 用户端账户菜单的 Hive 管理端入口

- **WHEN** internal 账号打开 `account.fde2e.com` 顶栏账户菜单
- **THEN** 菜单出现「Hive 管理端」入口并可跳转到 hive 管理端；external 账号不出现该入口

#### Scenario: 用户端顶栏无作用域切换器

- **WHEN** 任意账号打开 `account.fde2e.com`
- **THEN** 顶栏仅有页面身份、搜索、通知、主题切换与账户菜单，不出现作用域切换器（作用域切换器仅在 hive 管理端顶栏）

#### Scenario: 内容区不再出现面包屑与页面标题

- **WHEN** 已登录用户打开任一入口下的任一壳内页面（含列表页、详情页、设置页与 `/mail`）
- **THEN** 内容区（`<main>` 除顶栏外）不出现 `nav[aria-label="breadcrumb"]` 与第二个 `<h1>`；顶栏 `<header data-slot="app-topbar">` 内有唯一 `<h1>` 显示当前页面标题（顶栏 landmark 内），`<main>` 带 `aria-labelledby` 指向该标题

#### Scenario: 窄屏顶栏保持单一身份行

- **WHEN** 视口宽度 < 1024px
- **THEN** 顶栏在同一 `<header>` 内呈两行（工具行 + 页面身份行），仍只有唯一 `<h1>`；390/375 宽度下 `document.documentElement.scrollWidth <= window.innerWidth`，顶栏控件触控热区 ≥44px

### Requirement: 键盘可达与焦点管理

控制台 MUST 支持：首 Tab 可达的「跳到主要内容」、对话框/浮层 `Esc` 关闭并**归还焦点**至
触发元素、全站可见 `focus-visible` 焦点环、图标按钮具 `aria-label`、成功/错误回执经
`aria-live` 播报；MUST 尊重 `prefers-reduced-motion`。顶栏页面标题 MUST 是不可聚焦的静态文本（无假链接/假按钮）；分组面包屑不可点，MUST NOT 呈现为可聚焦按钮或链接。

#### Scenario: 关闭弹层焦点归还

- **WHEN** 用户从某行按钮打开操作菜单后按 `Esc`
- **THEN** 菜单关闭且键盘焦点回到该行触发按钮

#### Scenario: 降低动效偏好

- **WHEN** 系统启用 `prefers-reduced-motion: reduce`
- **THEN** 入场/退场与过渡动效降级为即时，不改变可用性

#### Scenario: 顶栏身份不引入额外可聚焦项

- **WHEN** 键盘用户从「跳到主要内容」开始依次 Tab
- **THEN** 页面标题与分组面包屑不被 Tab 命中（不是 button/link），顶栏可聚焦项仍只为侧栏开关、作用域切换器、命令面板、通知、主题与账户菜单（以及有令牌会话时的标识非交互文本）

## ADDED Requirements

### Requirement: 顶栏页面身份注册与标题回退

页面身份（分组面包屑 + `<h1 id="page-title">` 页面标题 + 可选动态事实 `data-slot="page-meta"`）SHALL 由 `PageHeader` 向壳层注册并统一渲染在顶栏；壳内 `PageHeader` MUST 不再渲染标题/说明/眉标，只承担内容区操作条（actions）。标题 MUST 以 `ROUTE_META` 为兜底，页面注册后 MUST 替换为注册标题（组织名、应用名、交易单号、技能名、技能库视图名等），卸载时 MUST 回落默认标题。长标题 MUST 截断并保留完整文本与 `title` 提示（读屏可读全名）。窄屏（<1024px）身份行 MUST 仍在同一 sticky `<header>` 内（两行布局），不变成内容区第二条标题。

#### Scenario: 注册标题替换路由默认标题

- **WHEN** 管理员打开 `/orgs/org-ys`（组织名「远山设计」）或 `/pay/orders/<id>`（商户单号 `XM-2026-0001`）
- **THEN** 顶栏 `<h1>` 显示「远山设计」/「XM-2026-0001」，左侧分组面包屑为「企业管理」/「应用」；路由默认标题（「组织详情」/「订单详情」）不残留；离开页面后回落

#### Scenario: 超长标题不撑破顶栏

- **WHEN** 注册标题为超长字符串（如 60 字组织名）或 ReactNode 标题在 390px 视口渲染
- **THEN** 标题视觉截断（单行省略），DOM 文本为完整标题且带 `title` 属性（ReactNode 标题也产出纯文本 titleText）；页面无横向溢出（`scrollWidth <= innerWidth`）

#### Scenario: 窄屏动态 meta 不隐藏

- **WHEN** 390px 视口打开带动态 meta 的页面（订单详情「小满的空间 · 小满会员月卡」、审计「当前作用域：…」、错误监控 issue 事故位置）
- **THEN** `[data-slot="page-meta"]` 在顶栏可见（不出现 `hidden` 类；<sm 位于标题下一行），视觉截断段 `aria-hidden` + `title` 纯文本 + `sr-only` 完整文本；页面无横向溢出

#### Scenario: 窄屏两行顶栏只有一个身份节点

- **WHEN** 视口宽度 < 1024px 打开任一壳内页面
- **THEN** `<header>` 含两行（工具行 + 身份行），DOM 中只有一个 `<h1 id="page-title">` 且位于 `<header>` 内

### Requirement: 顶栏身份减法与操作归属

顶栏页面身份 MUST 做减法：分组与标题相同或分组为空时 MUST 抑制分组（避免「订单 › 订单」重复）；静态功能说明句与 `eyebrow` MUST 删除（界面文案禁说明文字），动态事实（数量统计、作用域、appid/角色、事故位置）SHALL 以 `meta` 展示在标题旁。列表页操作动作 SHALL 并入 `Toolbar` 同行；无 Toolbar 页面的操作条 MUST 留在 `<main>` 内（`data-slot="page-header"`），移动端满宽且触控 ≥44px；页面业务按钮与操作条 MUST NOT 进入 `<header>`。`仅管理员`/`仅管理员可见` 徽章与作用域说明类冗余 Alert MUST 删除。

#### Scenario: 分组抑制规则

- **WHEN** 打开 accounts 入口 `/orders`（分组与标题同名「订单」）或 hive 的 `/permission-templates`（分组与标题同为「权限模板」）
- **THEN** 顶栏只显示一次标题文本，不出现「订单 › 订单」「权限模板 › 权限模板」的重复面包屑

#### Scenario: 动态 meta 与静态说明

- **WHEN** 打开 `/domains`（1 个通道 · 1 个域名）、`/sms`（1 个频道 · ops）、`/audit`（当前作用域：全站事件）或 `/pay/apps/:id`（appid … · 角色 …）
- **THEN** 这些动态事实显示在顶栏标题旁（`data-slot="page-meta"`）；`/domains` 的「刷新」在内容区操作条；页面不再出现「把公网地址接到你的服务…」「用于脚本与 CI 免登录调用…」等静态说明句或 `业务 · 交易` 眉标

#### Scenario: 列表页操作并入 Toolbar 不再单独占标题行

- **WHEN** 管理员打开 `/users`、`/orgs`、`/tunnels`、`/tokens` 或 `/pay/orders`
- **THEN** 「创建员工」「创建组织」「创建隧道」「创建令牌」「导出 CSV」等操作与搜索/筛选位于同一 `Toolbar` 行（无独立标题行/操作行）；页面内容仅由顶栏标题标识

#### Scenario: 页面操作条不进入顶栏

- **WHEN** 打开无 Toolbar 的页面（如 `/settings`、`/pay/apps/:id`、`/account/security`）
- **THEN** 操作动作（保存/刷新/返回等）仍留在 `<main>` 内容区（`data-slot="page-header"` 操作条），顶栏 `<header>` 右侧只含全局控件（作用域、命令面板、通知、主题、账户）；`<header>` 内不出现页面业务按钮

### Requirement: 顶栏身份语义与可访问性

全站 MUST 只有唯一 `<h1>`，位于顶栏 `<header>` 内；`<main>` MUST 带 `aria-labelledby="page-title"`。页面内容中的原有 `<h1>`（webmail 邮件主题、联系线索标题、accounts 首页用户名、组织/应用详情标题等）MUST 降为 `<h2>`；`data-slot="page-header"` 内 MUST NOT 含标题元素或说明段落。顶栏标题与分组面包屑 MUST 是不可聚焦的静态文本（不是 button/link）：键盘 Tab 顺序 MUST 不命中它们。`<header>` 的图标按钮 MUST 保持 `aria-label`；令牌登录徽章 MUST 位于顶栏身份行且不遮挡标题。

#### Scenario: 唯一 h1 语义与读屏命名

- **WHEN** 使用读屏或 DOM 查询任一页面
- **THEN** `document.querySelectorAll("h1").length === 1` 且位于 `<header>` 内；`<main aria-labelledby="page-title">`；webmail 正文主题、线索详情标题、accounts 首页用户名、组织/应用详情标题等均为 `<h2>`；`data-slot="page-header"` 内无标题元素与说明段落

#### Scenario: 顶栏身份不引入额外可聚焦项

- **WHEN** 键盘用户从「跳到主要内容」开始依次 Tab
- **THEN** 页面标题与分组面包屑不被 Tab 命中（不是 button/link），顶栏可聚焦项仍只为侧栏开关、作用域切换器、命令面板、通知、主题与账户菜单

#### Scenario: 令牌登录徽章与窄屏位置

- **WHEN** 令牌快速登录会话在 390px 视口打开任一壳内页面
- **THEN** `令牌登录` 徽章（`data-testid="token-login-badge"`）位于顶栏身份行（与标题同行/换行均可），不遮挡标题，不产生横向溢出

#### Scenario: webmail 例外布局

- **WHEN** 打开 `/mail`
- **THEN** 顶栏 identity 仍显示「应用 › 邮件」（或注册标题），内容区保持三栏全高工作区（不出现 `p-4 lg:p-6` 常规 padding 包裹）；窄屏两行顶栏高度由 `--header-height` 统一扣除，工作区无横向溢出
