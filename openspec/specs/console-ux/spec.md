# console-ux Specification

## Purpose

定义 Hive 控制台（`hive.fde2e.com` 管理端与 `account.fde2e.com` 用户端）的壳层、导航分组、用户端边界与内部术语排他、应用卡片与首页版式等界面体验契约。

## Requirements

### Requirement: 统一全局壳层

控制台 SHALL 按 Host 提供两个入口：`account.fde2e.com` 是统一登录中心与用户端（人类账号登录、我的账号、已授权应用等消费级自助面）；`hive.fde2e.com` 是内部管理端（所有 internal 账号（human 与 agent）可建立会话并按能力使用应用自助页；员工管理/客户管理/企业管理/应用目录/权限模板/系统等管理组仅 internal admin 可用）。两入口各有壳层与导航但共享基础组件、材质与路由 canonical 表；同一入口内 MUST NOT 存在「用户页一套壳、管理页另一套壳」。管理端侧栏 MUST 为可折叠分组导航：员工管理、客户管理、企业管理、应用、权限模板、系统；非 admin 的 internal 员工在 hive 侧栏只看到「应用」组中能力门通过的条目，管理组整组隐藏；hive 顶栏 MUST 含页面身份（分组面包屑 + 页面标题 h1 + 可选动态事实）与作用域切换器、搜索、通知、主题切换与账户菜单；accounts 顶栏 MUST 仅含页面身份与搜索、通知、主题切换与账户菜单，无作用域切换器。顶栏（`<header data-slot="app-topbar">`，位于 `<main>`/`SidebarInset` 内，role=header 的顶栏 landmark；不是独立于 main 的 banner）MUST 是全站**唯一页面身份载体**：内容区 MUST NOT 再渲染面包屑行或页面标题行；窄屏（<1024px）身份行 MUST 仍在同一 sticky `<header>` 内（两行布局，动态 meta 在 <sm 另起一行且 MUST NOT 隐藏），不变成内容区第二条标题；`<main>` MUST 以页面标题命名（`aria-labelledby`）且全站唯一 `<h1>` 位于顶栏。壳层 MUST 为沉浸式：顶栏与按需页脚覆盖在滚动内容之上（内容可滚到它们下方），正文内容区 MUST 以 padding 预留顶部 `--header-height` 与底部 `--footer-height` 安全区；`<footer data-slot="app-footer">` MUST 仅在页面注册了 `PageFooter` 时渲染，未启用时 MUST NOT 渲染或占位。窄屏（<1024px）两行顶栏在下滚时 MUST 可收起为单行工具行（见「移动端顶栏滚动收起」）。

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

#### Scenario: 沉浸式壳层覆盖与安全区

- **WHEN** 已登录用户打开任一壳内常规内容页（如 `/users`、`/capabilities`、`/settings`）并纵向滚动
- **THEN** 顶栏框 `sticky top-0` 以负外边距覆盖在内容之上（内容可滚到顶栏下方穿过），内容区 `padding-top` = `--header-height` + `--content-inset`；页面注册 `PageFooter` 时 `<footer data-slot="app-footer">` 渲染且 `sticky bottom-0` 覆盖在内容之上、内容区 `padding-bottom` = `--footer-height` + `--content-inset`；未注册 `PageFooter` 的页面不渲染 `<footer>`、`<main>` 无 `data-has-footer` 且内容区底部不留额外安全区

### Requirement: 用户端扁平一级导航

用户端 MUST 提供与消费级账号门户同构的**扁平一级导航**（单层）：`首页`（账号概览：头像/名字/用户名、可用应用快捷、常用入口）、`订单`（当前用户的订单：只列本人订单，状态/金额/时间，支付中订单可「取消订单」「打开收银台/继续支付」；见 account-orders）、`我的应用`（可打开的应用，只显示可用/尝鲜/停止服务状态与「打开」）、`账号信息`（不展示 realm/actor_kind/role 等内部枚举；无工作邮箱时不显示）、`登录与安全`（改密码、通行密钥、登录设备、个人访问令牌（仅具 tokens:read）；工作邮箱仅账号确有工作邮箱（internal 且有 mail.basic）时出现，否则整块隐藏）、`关联的应用`（可搜索/移除关联；无分类 tabs）、`我的组织`（仅组织成员或有待审核创建申请时可见；创建组织走「申请创建组织」→ 管理员审核；组织内为 成员/邀请/应用/设置 四页）；另有登录/注册/改密/找回入口。

#### Scenario: 双入口壳层分流

- **WHEN** internal admin 访问 `hive.fde2e.com`，或任意人类账号访问 `account.fde2e.com`
- **THEN** hive 呈现管理端壳层与员工管理/客户管理/企业管理/应用/权限模板/系统导航；accounts 呈现用户端壳层与扁平一级导航（首页/订单/我的应用/账号信息/登录与安全/关联的应用/我的组织），不出现管理导航与作用域切换器

#### Scenario: 用户端导航不含控制台条目

- **WHEN** 任意账号（含 admin）打开 `account.fde2e.com`
- **THEN** 侧栏/命令面板的一级导航仅含 首页 / 订单 / 我的应用 / 账号信息 / 登录与安全 / 关联的应用 / 我的组织（我的组织按成员/申请显隐），不出现 交易 / 隧道 / WebRTC / 域名管理 / 工作邮箱 / 访问令牌 等控制台 top-level 条目；相关页面仍可经 我的应用 卡片或登录与安全 卡片到达（accounts 域不再保留控制台路由）

### Requirement: 用户端边界与内部术语排他

用户端 MUST NOT 出现管理导航、作用域切换器或内部术语（授权范围、能力 slug、组织授权、模板、席位、主体类型、账号类型）。普通 internal 账号（非 admin）可进入 hive 管理端使用其能力门通过的应用自助页（管理组仍仅 admin）；accounts 用户端保持消费级扁平导航。

#### Scenario: 普通内部员工使用用户端自助

- **WHEN** 普通 internal 账号（非 admin）登录 `account.fde2e.com`
- **THEN** 用户端不出现管理导航；可按能力经「Hive」应用进入 hive 管理端使用隧道/WebRTC/域名/工作邮箱/交易等应用自助页；访问 management 组页面与 `/api/admin/*` 被拒并呈现权限不足态

#### Scenario: 普通内部员工使用 hive 应用自助

- **WHEN** 普通 internal 账号（非 admin）登录 `account.fde2e.com`
- **THEN** 用户端不出现管理导航；可按能力经「Hive」应用进入 hive 管理端使用隧道/WebRTC/域名/工作邮箱/交易等应用自助页；访问 management 组页面与 `/api/admin/*` 被拒并呈现权限不足态

### Requirement: 作用域切换器与真源唯一

控制台（hive 管理端）SHALL 在顶栏提供**作用域切换器**（`我的资产` / `全站`）；`全站` MUST 仅对 internal admin 可见（仅出现在有全站视图的页面上）；accounts 用户端 MUST NOT 显示作用域切换器。每个对象概念（域名/通道/组织成员/API 令牌/审计日志/员工/客户/组织/应用/权限模板）MUST 只有一个 canonical 页面，其数据随作用域切换；MUST NOT 为同一概念维护「用户页 + 管理页」两套页面。旧「子账号」概念已删除，统一由「组织成员」承载。

#### Scenario: 非 admin 不可见全站作用域

- **WHEN** 非 admin 账号打开 hive 管理端控制台（账号页）或 accounts 用户端
- **THEN** hive 管理端不提供 `全站` 选项（或呈现为不可选的静态「我的资产」）；accounts 顶栏完全不出现作用域切换器

#### Scenario: 切换作用域不换页

- **WHEN** admin 在 hive 管理端 `/tunnels` 把作用域从「我的资产」切到「全站」
- **THEN** 仍在 `/tunnels`（不跳转新路径），列表数据从本人隧道变为全库隧道

#### Scenario: 组织成员取代子账号路径

- **WHEN** 访问旧 `/subaccounts` 或查阅管理端导航
- **THEN** `/subaccounts` 经 308 收敛到 `/orgs`；界面上不存在「子账号」页面或导航，组织成员统一在企业管理 `/orgs` 下管理

### Requirement: 旧管理台路径收敛与 canonical 路径

旧管理台路径与旧账户管理路径 SHALL 以 308 收敛到 canonical 路径：`/admin`、`/admin/accounts` → `/users`；`/admin/capabilities` → `/capabilities`；`/admin/subaccounts`、`/subaccounts` → `/orgs`；`/admin/settings` → `/settings`；`/admin/mailboxes` → `/mailboxes`；`/admin/domains` → `/domains`；`/admin/oauth-clients` → `/oauth-clients`。canonical 路径包括员工 `/users`、客户 `/customers`、企业管理 `/orgs`（含组织/成员/角色/席位/组织授权/组织邀请）；应用目录 canonical 为 `/apps`（不冲突于既有 `/apps/<应用>` 入口页）、权限模板 canonical 为 `/permission-templates`。

#### Scenario: 旧管理台路径收敛

- **WHEN** 请求历史路径 `/admin`、`/admin/accounts`、`/admin/domains`、`/admin/capabilities`、`/admin/settings`、`/admin/subaccounts`
- **THEN** 返回 308 重定向到对应 canonical 路径（如 `/admin/accounts` → `/users` 员工、`/admin/capabilities` → `/capabilities` 能力分配、`/admin/subaccounts` → `/orgs` 企业管理）

### Requirement: 家族材质收编（solid-glass）

控制台 SHALL 采用产品家族统一材质 solid-glass 作为**唯一**视觉基座：
`apps/web/vendor/solid-glass.css` MUST 为上游字节级快照（含 LICENSE 与 PROVENANCE），
MUST NOT 手工修改；一切适配（CJK 字体栈、品牌 teal 阶、语义族、层叠阶、性能收窄）
MUST 写在独立适配层 `apps/web/src/glass.css`。**暗色 MUST 为设计原态**（默认主题）。
品牌锚 MUST 为 teal（值＝vendor `--brand`）；主按钮 MUST 沿用 vendor 墨面 `--primary`，
MUST NOT 以品牌色覆写 `--primary`。

#### Scenario: 供应商件零手改

- **WHEN** 计算 `apps/web/vendor/solid-glass.css` 的 sha256
- **THEN** 等于快照源（`fde2e-bu-v1/.../vendor/solid-glass.css`）的 sha256

#### Scenario: 无自造玻璃

- **WHEN** 检索 `apps/web/src/**`（排除 `vendor/`）中的 `backdrop-filter` / 玻璃阴影手写规则
- **THEN** 仅出现在 `glass.css` 的性能收窄声明中，业务组件与页面 MUST NOT 自造 blur/rim/glow

#### Scenario: 暗色为默认

- **WHEN** 首次访问控制台（无用户主题偏好）
- **THEN** 呈现暗色（solid-glass 原生材质），用户仍可切换到亮色变体

### Requirement: 组件来源与令牌纪律

所有 UI MUST 由 shadcn 官方 registry 组件与 lucide 单色图标构成；MUST NOT 手写仿制官方件。
颜色/圆角/间距/字号/层级 MUST 全部走令牌，MUST NOT 使用硬编码色、原始调色板类、
非令牌 arbitrary 值、`!important` 或内联样式。实现 MUST 通过根 `pnpm lint --deny-warnings`
（10 条 `agent-ui/*` 规则）且 MUST NOT 以 disable 注释绕行。

#### Scenario: lint 零违规

- **WHEN** 在仓库根执行 `pnpm lint --deny-warnings`
- **THEN** 退出码为 0，无 `agent-ui/*` 违规，且新增/改动文件中无 `oxlint-disable`/`eslint-disable`

### Requirement: 页面状态矩阵

每个数据页面 MUST 覆盖五态：**加载**（与内容同形骨架）、**空**（引导式空态）、**错误**（可重试 + 人话原因）、**权限不足**（说明 + 归位动作）、**成功**（行内或 Toast 回执）。MUST NOT 出现无限骨架或静默失败。管理面页面（员工管理/客户管理/企业管理/应用/权限模板/系统）仅 internal admin 可访问；普通 internal 员工与 external 账号访问时 MUST 呈现权限不足态并归位到 accounts 用户端或总览。组织 role=member 访问组织成员、邀请、应用管理页时 MUST 呈现权限不足态（不渲染成员/邀请/应用列表），并归位到组织详情（返回成员或返回我的组织）或账户中心；界面统一使用「组织成员」措辞，不使用「子账号」。多阶段工作流页面（如 `/capabilities`）的加载/错误态 MUST 落在当前步骤内容区且不渲染可提交的保存入口（能力清单加载失败时隐藏保存，防误清空）。

#### Scenario: 加载态不跳动

- **WHEN** 页面数据加载中
- **THEN** 显示与最终内容同形的骨架（表格为行骨架、卡片为块骨架），布局高度稳定

#### Scenario: 空态需含引导动作

- **WHEN** 列表为空且非筛选所致
- **THEN** 呈现空态标题 + 价值说明 + 一个直达主操作的按钮（如「申请域名」「创建员工」「创建组织」）

#### Scenario: 权限不足需归位

- **WHEN** 非 admin（含普通 internal 员工或 external 账号）访问管理面页面，或组织 role=member 访问组织成员/邀请/应用管理页
- **THEN** 呈现权限不足态（标题 + 说明 + 归位动作：返回账户中心 `account.fde2e.com`、组织详情或我的组织；成员页不渲染成员列表/邀请列表/应用列表），而非裸错误

#### Scenario: 管理面新页面五态覆盖

- **WHEN** 打开企业管理/客户管理/应用/权限模板页面（分别处于加载中、空列表、接口失败、非 admin 访问、操作成功）
- **THEN** 依次呈现同形骨架、引导式空态、可重试错误、权限不足归位态与成功回执，无无限骨架或静默失败

#### Scenario: 步骤流页面的加载与错误

- WHEN 打开 `/capabilities` 且能力清单加载中或加载失败
- THEN 加载中显示与当前步骤同形骨架；失败时在当前步骤内容区显示可重试错误并隐藏保存入口（不渲染可提交的保存按钮），切换账户后旧账户的错误与选择不串入新账户。

### Requirement: 危险操作分级确认

不可逆操作（吊销通道、释放域名、吊销 API 令牌、重置密码）MUST 使用 **type-to-confirm**：
对话框内需键入目标资源标识（域名标签/子域标签/令牌名/用户名）方可启用确认键；
确认键文案 MUST 为「动词 + 对象」。可逆操作（禁用账号、回收能力）MUST 用含影响面说明的
确认对话框，无需键入。危险操作 MUST 明示影响面与不可撤销性。

#### Scenario: 不可逆操作需键入资源名

- **WHEN** 用户对某通道点击「吊销通道」
- **THEN** 弹出的确认对话框含输入框；仅当输入值等于该通道的子域标签时确认键才可用，
  且对话框文案说明「网关路由立即失效并拒绝后续登录」

#### Scenario: 可逆操作不施加键入摩擦

- **WHEN** 用户点击「禁用账户」
- **THEN** 弹出含原因字段与影响面说明的确认对话框，无需键入资源名即可确认

### Requirement: 表格统一契约

列表页 SHALL 统一：服务端排序（无服务端支持则不出排序控件）、状态筛选、搜索（防抖并回写
URL）、服务端分页（或事件流的游标「加载更多」）、以及**每行单一**操作菜单（`⋯`）。
MUST NOT 渲染后端不支持的批量操作控件。

#### Scenario: 不造假批量

- **WHEN** 列表页渲染
- **THEN** 不存在行选择框或批量操作条（后端无批量端点，禁止呈现不可用的批量 UI）

#### Scenario: 行操作收敛为单菜单

- **WHEN** 任意列表行渲染
- **THEN** 该行所有操作收纳在一个「更多操作」菜单中，危险项在菜单内以 destructive 样式呈现

### Requirement: 键盘可达与焦点管理

控制台 MUST 支持：首 Tab 可达的「跳到主要内容」、对话框/浮层 `Esc` 关闭并**归还焦点**至
触发元素、全站可见 `focus-visible` 焦点环、图标按钮具 `aria-label`、成功/错误回执经
`aria-live` 播报；MUST 尊重 `prefers-reduced-motion`。顶栏页面标题 MUST 是不可聚焦的静态文本（无假链接/假按钮）；分组面包屑不可点，MUST NOT 呈现为可聚焦按钮或链接。移动端顶栏收起为单行时 MUST 只视觉折叠身份行（`h1#page-title` 仍在 DOM 内且 `<main aria-labelledby="page-title">` 语义不变），身份行内 MUST NOT 引入可聚焦项；`prefers-reduced-motion: reduce` 时收起/展开与高度过渡 MUST 禁用（即时切换）。

#### Scenario: 关闭弹层焦点归还

- **WHEN** 用户从某行按钮打开操作菜单后按 `Esc`
- **THEN** 菜单关闭且键盘焦点回到该行触发按钮

#### Scenario: 降低动效偏好

- **WHEN** 系统启用 `prefers-reduced-motion: reduce`
- **THEN** 入场/退场与过渡动效降级为即时，不改变可用性

#### Scenario: 顶栏身份不引入额外可聚焦项

- **WHEN** 键盘用户从「跳到主要内容」开始依次 Tab
- **THEN** 页面标题与分组面包屑不被 Tab 命中（不是 button/link），顶栏可聚焦项仍只为侧栏开关、作用域切换器、命令面板、通知、主题与账户菜单（以及有令牌会话时的标识非交互文本）

#### Scenario: 移动端收起后焦点与语义不回归

- **WHEN** <1024px 视口下用户向下滚动使顶栏收起为单行，随后用键盘从「跳到主要内容」Tab
- **THEN** `h1#page-title` 仍在 DOM 且 `<main aria-labelledby="page-title">`；顶栏可聚焦项仍仅为工具行控件，身份行（标题/分组/meta/令牌徽章）不被 Tab 命中；无过渡动画在 `prefers-reduced-motion: reduce` 下生效

### Requirement: 移动断点布局

控制台 MUST 在 390px 宽度可用且**无页面级横向溢出**：宽表以受控横向滚动 + 常驻「操作」列
（或卡片列表）呈现，主操作在窄屏下移入可达区域，触控目标 ≥44px。

#### Scenario: 无横向溢出

- **WHEN** 在 390px 视口打开任一列表页
- **THEN** `document.documentElement.scrollWidth <= window.innerWidth`（页面不横溢），
  表格容器内可横滚且「操作」列常驻可见

### Requirement: 产品级文案语汇

界面文案 MUST 使用产品级中文措辞，遵循统一术语表（员工/员工管理/客户/客户管理/组织/成员/角色/席位/组织授权/组织邀请/集成服务/权限模板/应用/能力/域名/通道/API 令牌/审计日志/禁用·解禁/释放·吊销/停止服务）。MUST NOT 出现开发者口吻或实现痕迹：英文枚举直出、裸标识符、占位符（「占位」「TODO」「将在后续版本开放」）、通用动词（「确定」「提交」）。一次性明文（初始密码/令牌/邀请码/frpc 配置）MUST 统一标注「仅显示一次」与安全送达提示。

#### Scenario: 一次性明文规范

- **WHEN** 展示初始密码、API 令牌明文、邀请码或 frpc 配置
- **THEN** 呈现「仅显示一次」警示、提供复制动作，且明确「关闭后无法再次查看」

### Requirement: 主体枚举映射与用户端文案边界

主体枚举 SHALL 经中文映射呈现：human → 人类（人类员工/个人客户）、agent → AI 员工、internal → 内部、
external → 外部；旧「子账号」措辞 MUST NOT 出现，改称「组织成员」或「席位」。
应用发布状态枚举在管理端应用页与管理端目录 MUST 映射为 内部可用/尝鲜名单/公开/停止服务。用户端文案
MUST 使用消费级白话（`首页`、`我的应用`、`账号信息`、`登录与安全`、`关联的应用`、`我的组织`、
`移除关联`），MUST NOT 出现「OIDC 授权 / 授权范围 / 能力 slug / 主体类型 / 账号类型 / 席位 / 角色」
等内部术语。

#### Scenario: 无开发者口吻泄漏

- **WHEN** 检索界面文案
- **THEN** 不存在「占位」「后续版本」「TODO」「子账号」等字样，且枚举值（如 `internal`、`external`、`human`、`agent`、`internal_only`）一律经中文映射呈现

### Requirement: 用户端应用卡片与首页版式

accounts 用户端 `我的应用` 卡片 MUST 使用消费级短标签：public_on「可用」、beta「尝鲜」、public_off「停止服务」、internal_only 不显示徽标（样式见场景）；首页快捷卡仅 beta「尝鲜」、public_off「停止服务」，public_on/internal_only 不显示徽标。卡片 MUST 呈现应用图标（`AppIcon`）、名称、状态行与打开/查看状态按钮，MUST NOT 展示描述长句或能力 slug。internal 账号的「我的应用」与首页快捷卡 MUST 把 hive 托管控制台页面聚合为单一「Hive」应用卡（打开跳 `https://hive.fde2e.com/`），外站产品应用（Chat）保留各自卡片；external 账号不渲染「Hive」卡或任何 hive 控制台页面卡片；「登录与安全」访问令牌卡仅 internal 且 `tokens:read` 时渲染。首页 MUST 为 hero + 图标化应用快捷卡 + 常用入口；无工作邮箱时 MUST NOT 渲染工作邮箱卡片；组织正常状态不加徽章。

#### Scenario: 用户端状态标签与卡片内容

- **WHEN** external 客户打开 accounts「我的应用」
- **THEN** public_on 卡片显示「可用」文本、beta 显示「尝鲜」info 徽标、public_off 显示「停止服务」warning 徽标且按钮为「查看状态」，卡片含图标 tile、名称与打开按钮，不显示描述长句与能力 slug

#### Scenario: 首页快捷卡徽标

- **WHEN** 同一客户打开 accounts 首页
- **THEN** 快捷卡仅 beta 显示「尝鲜」徽标、public_off 显示「停止服务」徽标，public_on 不显示状态徽标；页面为 hero（头像/名字/用户名）+ 图标化快捷卡 + 常用入口（修改密码/通行密钥）

#### Scenario: internal 用户的「我的应用」聚合为单一 Hive 应用

- **WHEN** internal 账号（admin 或普通员工）打开 accounts「我的应用」或首页
- **THEN** 显示一张「Hive」应用卡（图标 tile 用 lucide 字形兜底，打开跳 `https://hive.fde2e.com/`）与 Chat 等外站产品应用卡；不再出现 交易/隧道/WebRTC/域名/工作邮箱/令牌/应用目录 等独立卡片与 `/pay` 等 accounts 域控制台链接

#### Scenario: external 的 hive 控制台应用与访问令牌卡

- **WHEN** external 账号打开 accounts「我的应用」、首页或「登录与安全」
- **THEN** 不出现「Hive」卡，也不出现任何无法打开的 hive 控制台应用卡（如服务端残留的 `pay`/`domains`/`tunnels`）；「登录与安全」不出现访问令牌卡（即使有遗留 `tokens:read`），因为入口指向的 hive `/tokens` 对 external 不可达

### Requirement: 品牌元信息

控制台 MUST 提供品牌 favicon 与主题色：`favicon.svg`（与 BrandMark 同构、单色可辨识）、亮/暗两套 `theme-color`（与页面底色同源）；页面加载 MUST NOT 产生 favicon 404。标签图标 MUST 按入口切换：accounts 入口的 `link[rel=icon]` MUST 指向 `/account-icon/icon-32.png` 并挂 `apple-touch-icon` → `/account-icon/apple-touch-icon.png`；hive 入口 MUST 指向 `/favicon.svg` 且 MUST NOT 保留 `apple-touch-icon`。accounts 图标 MUST 为企业 LOGO 的 squircle 瓦片（透明角），`apple-touch-icon.png` 为满幅不透明方形（详见「账号站点图标」）。

#### Scenario: 无 favicon 404

- **WHEN** 加载任一控制台页面并记录网络请求
- **THEN** 不存在 `/favicon.ico` 404，且存在 `theme-color` 元信息

#### Scenario: accounts 入口切换账号站点 favicon

- **WHEN** 打开 account.fde2e.com 任一页面
- **THEN** `link[rel=icon]` 的 href 为 `/account-icon/icon-32.png`（type=image/png），并存在 `link[rel=apple-touch-icon]` href 为 `/account-icon/apple-touch-icon.png`

#### Scenario: hive 入口保持 favicon.svg 且无 apple-touch-icon

- **WHEN** 打开 hive.fde2e.com 任一页面
- **THEN** `link[rel=icon]` 的 href 为 `/favicon.svg`（type=image/svg+xml），head 中不存在 `link[rel=apple-touch-icon]`

#### Scenario: index.html 首帧按入口写图标

- **WHEN** 查看 `apps/web/index.html` 源文件
- **THEN** 无静态 `<link rel="icon">`（避免 accounts 入口先闪 favicon.svg / hive 入口预取 `/account-icon/*`），由内联脚本按 hostname（与 `resolveEntry` 同构，`VITE_ENTRY` 覆盖优先）写入对应 `link[rel=icon]` 与 accounts 的 `apple-touch-icon`

#### Scenario: 图标资产为企业 LOGO 超椭圆

- **WHEN** 检查 `apps/web/public/account-icon/icon-32.png`、`icon-64.png`、`icon-256.png` 与 `apple-touch-icon.png`
- **THEN** 前三者四角 alpha=0 且轮廓为连续曲率 squircle、内容为墨底白标青角的 FDE2E 企业 LOGO；`apple-touch-icon.png` 180×180 四角不透明且无烘焙圆角

### Requirement: 邀请注册导航与命令面板

控制台管理组 SHALL 以「邀请注册」作为邀请功能的唯一导航名，canonical 路径 SHALL 为
`/invite-registrations`；面包屑、命令面板条目与搜索关键词 MUST 同源使用该名称，
并 SHALL 可通过中文「邀请注册」与英文「Invite registration」检索。单张凭证在页面内
MAY 继续称「邀请码」。

#### Scenario: 导航与面包屑

- **WHEN** 管理员查看侧栏或进入 `/invite-registrations`
- **THEN** 侧栏条目、页面标题与面包屑均为「邀请注册」

#### Scenario: 中英文搜索

- **WHEN** 管理员在命令面板输入「邀请注册」或「Invite registration」
- **THEN** 均能命中并跳转到 `/invite-registrations`

### Requirement: 旧邀请路由不保留

`/invites` 与 `/admin/invites` MUST NOT 作为邀请注册页的 canonical 路径或兼容重定向；
访问旧路径 MUST 落入 404/NotFound。历史管理台路径收敛列表中的邀请条目 SHALL 删除。

#### Scenario: 旧路径不再收敛

- **WHEN** 请求 `/admin/invites` 或 `/invites`
- **THEN** 不被重定向到 `/invite-registrations`

### Requirement: 启用中应用与停止服务状态页

控制台 SHALL 在用户端「我的应用」与管理端应用页展示发布状态：管理端应用页按枚举标签展示 internal_only（内部可用）、beta（尝鲜名单）、public_on（公开）、public_off（停止服务）；accounts 用户端「我的应用」卡片按消费级短标签展示：public_on → 「可用」（普通文本）、beta → 「尝鲜」（info 徽标）、public_off → 「停止服务」（warning 徽标）、internal_only 不显示徽标；首页快捷卡：beta → 「尝鲜」（info 徽标）、public_off → 「停止服务」（warning 徽标），public_on/internal_only 不显示状态徽标。用户端「我的应用」MUST 只展示当前账号可用的应用；未授权或 internal_only 的应用 MUST NOT 渲染卡片或「联系管理员开通」死路（隐藏不适用部分）。停止服务应用 MUST 呈现可读的「停止服务」状态页与返回入口，不得留下死链或 500；管理员在应用页可见发布状态、名单（主体/组织）与切换动作。

#### Scenario: 停止服务的应用

- **WHEN** 外部客户访问已置为 public_off 的应用入口
- **THEN** 页面展示停止服务说明与返回入口，不继续调用业务接口

#### Scenario: 尝鲜名单外客户

- **WHEN** 外部客户不在 beta 名单内（其所属组织也不在名单内）打开尝鲜应用
- **THEN** 显示未开放说明，后端接口同样拒绝

#### Scenario: 内部应用对外隐藏

- **WHEN** external 客户查看「我的应用」
- **THEN** 不展示 internal_only 应用与未授权应用（不出现卡片或开通引导）；直接访问入口显示未开放状态，后端接口返回 403

### Requirement: 阿里云 RAM 与短信服务分层作业台

控制台 `/aliyun-ram` 与 `/sms` SHALL 按 `design/hive-cloud` 设计物重组：RAM 为统一凭据池
（主表含使用情况聚合 `短信通道 N` / `域名通道 N` 并可跳转对应页面；侧栏展示「服务绑定」与
「最近凭据测试」聚合），短信为频道运营台（频道切换器 + 快照事实行 + 可溯源统计卡 + Tabs；通道卡片展示绑定 RAM 块并
可跳转 `/aliyun-ram`）。两页 MUST 使用 shadcn 官方件与 solid-glass 令牌，MUST 删除功能说明长文案，
MUST 覆盖加载/空/错误/权限不足/成功五态与移动端卡片化，MUST 通过 `can(x)` 能力门。

#### Scenario: RAM 使用情况回链
- GIVEN RAM 账户被 1 个短信通道与 1 个域名通道绑定
- WHEN 打开 `/aliyun-ram`
- THEN 该行的使用情况显示「短信通道 1 · 域名通道 1」，点击可导航到 `/sms` 或 `/domains`。

#### Scenario: 短信通道查看 RAM 账户
- GIVEN 短信通道绑定某 RAM 账户且当前为 admin
- WHEN 查看通道卡片并点击「查看 RAM 账户」
- THEN 导航到 `/aliyun-ram`；非 admin 不显示该链接。

#### Scenario: 统计卡可溯源（SMS 样板）
- GIVEN `/sms` 频道数据来自 `GET /api/sms/usage?bucket=day` 的 `series`
- WHEN 渲染短信频道台
- THEN 只展示 1 张可溯源统计卡「近 7 天发送」（汇总 + 7 天迷你堆叠柱状图；点击展开只读详情对话框：完整 7 天图表 + 按天明细表）；启用通道/待审核作为快照事实行呈现而非统计卡片；后端无 `series` 时不渲染统计卡（详见 `feat-hive-sms-usage-series` 与 `stats-cards.md`）。

#### Scenario: RAM 删除保护
- GIVEN RAM 账户仍被通道绑定
- WHEN 打开删除确认对话框
- THEN 显示绑定原因并禁用删除按钮；未被绑定的账户可确认删除。

### Requirement: 云服务导航归组

管理端（hive）侧栏导航 SHALL 将「短信服务」「阿里云 RAM」「域名管理」统一放在「应用」组，顺序为短信服务 → 阿里云 RAM → 域名管理，并保持各自能力门（`sms:read` / admin / `domains:read`）；其后排列隧道、WebRTC、工作邮箱等控制台条目，不得破坏三连相邻。用户端（accounts）扁平导航 MUST NOT 显示「域名管理」等控制台条目。

#### Scenario: 三页同组

- GIVEN admin 账号
- WHEN 渲染管理端侧栏导航
- THEN 「应用」组依次相邻出现短信服务、阿里云 RAM、域名管理（域名管理不再位于应用目录之后），其后为隧道、WebRTC、工作邮箱等条目；
  用户端（accounts）扁平导航不出现域名管理条目。

### Requirement: 域名管理 DNS 控制台

控制台 `/domains` SHALL 按 `design/hive-cloud` 设计物重组为 DNS 控制台：顶部通道上下文条选择域名通道
（绑定 RAM 掩码/状态/测试/编辑/新建），主区为双栏工作台（左域名列表带搜索/分页/选中；右解析记录
带搜索、类型筛选、新建/编辑/删除与无记录空态）。页面 MUST 使用 shadcn 官方件与 solid-glass 令牌，
MUST 删除功能说明长文案，MUST 覆盖五态与移动端卡片化，MUST 通过 `can("domains:read")` 能力门。

#### Scenario: 域名记录长值不溢出
- GIVEN 某域名存在超过 60 字符的 TXT/记录值
- WHEN 在 1440 宽度查看解析记录表
- THEN 记录值列在限定宽度内换行/截断，不覆盖线路/TTL/优先级/状态/操作列，页面无横向溢出。

#### Scenario: TTL 输入约束
- GIVEN 打开新建/编辑解析记录对话框
- WHEN 输入 TTL 小于 600 或大于 86400
- THEN 字段级校验阻止提交并提示 600–86400，不发起请求。

#### Scenario: 域名页通道回链
- GIVEN 域名通道绑定某 RAM 账户且当前为 admin
- WHEN 在 hive 入口点击上下文条的「管理 RAM 账户」
- THEN 导航到 `/aliyun-ram`；非 admin 不显示该链接。
- WHEN 在 accounts 入口（路由表无 `/aliyun-ram`）查看同一链接
- THEN 链接指向 hive 域的 `/aliyun-ram`，不出现内部死链。

#### Scenario: 编辑历史低 TTL 记录
- GIVEN 某解析记录历史 TTL 低于 600（如 300）
- WHEN 在编辑对话框未改动 TTL 保存
- THEN 提交体不包含 `ttl`（服务端保持原值），不因 600–86400 校验锁死；
- WHEN 显式把 TTL 改为 599 或 86401
- THEN 字段级校验阻止提交，不发起请求。

#### Scenario: 停用通道刷新与页头元信息
- GIVEN 当前仅选中一个已停用通道
- WHEN 点击页头「刷新」
- THEN 仅刷新通道，不请求 `/api/domains`；页头只显示「N 个通道」而非「N 个通道 · 0 个域名」。

#### Scenario: 切换通道不串用旧域名
- GIVEN 工作台已加载通道 A 的域名与记录
- WHEN 切换到通道 B
- THEN 不会以旧域名 + 通道 B 的 channelId 发起解析记录请求。

### Requirement: 内容容器宽度与登录与安全两栏

控制台壳层非 webmail 内容区 MUST 置于居中受限容器（最大宽度＝`--container-page-wide` 71.5rem／1144px，
两侧自适应留白），MUST NOT 随视口拉满至无界宽度。accounts `登录与安全`（`/account/security`）MUST 为
两栏结构：`≥1024px` 并排两列（左列＝通行密钥卡＋访问令牌卡（仅 `tokens:read`）；右列＝密码状态卡＋工作
邮箱卡（仅确有工作邮箱且 `mail.basic`））；`<1024px` 单列且通行密钥列在前。

#### Scenario: 1440 视口下内容不被拉满

- **WHEN** 打开 `https://account.fde2e.com/account/security`（1440×900）
- **THEN** 内容区（含卡片与输入框）宽度不超过 1144px 且水平居中；页面无横向溢出

#### Scenario: 两栏与窄屏折叠

- **WHEN** 视口宽度 ≥1024px 或 390×844 打开 `登录与安全`
- **THEN** 宽屏下「通行密钥/访问令牌」列与「密码/工作邮箱」列并排等宽；窄屏下单列且通行密钥卡排在密码卡之前

### Requirement: 密码状态卡与通行密钥添加

密码卡 MUST 是状态卡：显示「上次更新于 <日期>」＋「修改密码」按钮，点击就地展开当前密码/新密码/确认新密码
表单，成功后就地显示「密码已更新」；通行密钥卡 MUST NOT 常驻名称输入框，点击「添加通行密钥」后才展开名称
输入与开始/取消。

#### Scenario: 密码状态卡的就地展开与提交

- **WHEN** 用户点击「修改密码」并提交合法的当前密码/新密码/确认新密码
- **THEN** 卡片展开表单 → 调用 `POST /api/auth/password` → 成功后就地显示「密码已更新」且「上次更新于」随新
  `passwordUpdatedAt` 更新；取消收起表单不发请求；校验失败给出可读错误

### Requirement: 统计卡片必须可溯源（全站推广）

按 `stats-cards.md`：Hive 全站统计卡片/KPI 卡 MUST 对应后端历史时序（UTC 日分桶），卡内嵌只读迷你图，
点击整卡展开只读详细图表与按天明细；无历史时序不做统计卡；当前快照计数 MUST NOT 做成大字统计卡，
改为普通事实行/标签/链接行。可溯源统计卡：`/sms` 近 7 天发送、`/pay` 近 7 天订单、`/apps/points`
近 7 天积分流水。

#### Scenario: 快照计数不当统计卡
- GIVEN 各页当前快照计数（隧道/成员/令牌、交易应用/渠道/待支付/终止通知、系统汇总、积分账户/已绑定/总量/交易数、带宽池四项、技能库收件箱三块、Token API 有效数与在线设备）
- WHEN 渲染 `/`、`/pay`、`/pay/system`、`/apps/points`、`/tunnels`、`/apps/skills?view=inbox`、`/apps/token-api`
- THEN 以普通事实行/标签/链接行呈现，不再使用大字 KPI 卡片；`/pay` 四行仍可点击跳转对应列表页，既有操作入口不变。

#### Scenario: 三处可溯源统计卡同规范
- WHEN 打开 `/sms`、`/pay`、`/apps/points`
- THEN 分别显示「近 7 天发送」「近 7 天订单」「近 7 天积分流水」：汇总数字 + 7 天迷你堆叠柱状图（语义令牌色），点击整卡打开只读详情对话框（完整 7 天图表 + 按天明细表）；后端无 `series` 时不渲染该卡（与 SMS 样板一致，不显示占位图）；接口失败时也不渲染该卡、仅给行内非卡片提示，页面其余功能可用。

#### Scenario: 迷你图不可聚焦
- WHEN 渲染任一统计卡
- THEN 迷你图不产生可聚焦/可交互子节点（关闭 accessibilityLayer），卡片按钮承担唯一交互语义；详情含完整坐标轴/图例/提示与按天明细。

#### Scenario: 7 日窗口边界一致
- WHEN 渲染 `/pay` 或 `/apps/points` 统计卡
- THEN `from`/`to` 与 7 日窗口终点取自同一挂载时刻（UTC 日）；汇总合计恒等于 7 根柱子之和；无数据日以 0 高度补齐坐标轴，不伪造数据点。

### Requirement: 密码输入可见切换

accounts 登录、注册、改密、找回密码与「登录与安全」密码状态卡的密码字段 MUST 使用官方
`InputGroup` 组合的 `PasswordInput` 提供可见/隐藏切换：默认 `type=password`，点击切换为
`text` 再切回；切换按钮 MUST 为 lucide `EyeIcon`/`EyeOffIcon`，`aria-label` 随状态为
「显示密码」/「隐藏密码」、带 `aria-pressed` 与 `aria-controls`；切换 MUST 保留已输入值，
移动端触控热区 ≥44px。

#### Scenario: 切换密码可见性

- **WHEN** 用户在登录表单输入密码后点击「显示密码」按钮
- **THEN** 输入框 `type` 由 `password` 变为 `text`、已输入值不变；按钮 `aria-label` 变为「隐藏密码」且 `aria-pressed="true"`；再次点击恢复 `password`

#### Scenario: 切换按钮可访问性

- **WHEN** 渲染任一密码字段
- **THEN** 切换按钮为 `type=button`（不触发表单提交）、具可读 `aria-label`、`aria-controls` 指向输入框 id，且在 390 视口下热区 ≥44px

### Requirement: 账号站点图标（AccountBrandMark）

accounts 入口（account.fde2e.com）的登录/首页/守卫壳/账户壳品牌头 MUST 通过 `AccountBrandMark` 展示账号站点图标：`<img src="/account-icon/icon-256.png">`，`srcset` 引用 `icon-64.png` 与 `icon-256.png`；资产 MUST 为企业 LOGO 的预成型超椭圆瓦片，`img` MUST NOT 叠加 `rounded-*` 或 `overflow-hidden` 二次裁剪；失败 MUST 回退 `BrandMark`（tile 可带圆角）。hive 入口 MUST 继续用 `BrandMark`，MUST NOT 渲染 `AccountBrandMark` 或请求 `/account-icon/*`；标题保持 accounts「FDE2E 账号」、hive「Hive 管理端」。品牌链接仅在桌面收起态 MUST 保有可访问名；移动抽屉打开时 MUST NOT 携带仅桌面收起态使用的 `aria-label`（见场景）。

#### Scenario: AccountBrandMark 渲染与回退

- **WHEN** 渲染 `AccountBrandMark`（或图片请求失败触发 `error`）
- **THEN** 成功时渲染无 `rounded-*` 的 `img`（`object-contain`，显式 width/height，`data-slot=account-brand-mark`）；失败时卸载 `img` 并渲染 `BrandMark`（含 `svg`，tile 可带圆角），`alt` 可由调用方传（默认装饰性空串）

#### Scenario: accounts 登录与首页品牌

- **WHEN** 打开 accounts `/login` 或登录后首页
- **THEN** 登录页头部与首页品牌行显示账号站点图标（尺寸约 32–36px，含 64/256 两档 srcset），为企业 LOGO 超椭圆资产，不再显示 lucide ShapesIcon 通用品牌

#### Scenario: hive 入口不加载账号站点图标

- **WHEN** 打开 hive 入口任一外部壳层页面（Hive 登录页、守卫页或管理台侧栏）
- **THEN** 品牌为 `BrandMark`（`data-slot=brand-mark`），页面不出现 `img[data-slot=account-brand-mark]`，不请求 `/account-icon/*`

#### Scenario: 预成型超椭圆不二次裁剪

- **WHEN** 在 accounts 首页（含侧栏展开与收起两态）、`/login` 或授权页把 `AccountBrandMark` 放大到 36px 以上并检查计算样式
- **THEN** `img` 的 `border-radius` 为 `0px`；从 `img` 到其直接图标壳层（侧栏品牌按钮/链接）之间不存在带 `overflow-hidden` 的裁剪容器，四角透明区保持可见（Card 等页面布局容器不计）

#### Scenario: 侧栏收起态不裁剪品牌图

- **WHEN** accounts 入口侧栏处于收起态（`data-collapsible=icon`、按钮 `size-8` 与 32px 品牌图同盒）
- **THEN** 侧栏品牌按钮的 `overflow` 计算值为 `visible`（仅 accounts 调用点覆盖 `overflow-visible`，不改 `ui/sidebar.tsx` 原语全局行为），`img` 与按钮之间无 `overflow-hidden`；品牌文字在收起态隐藏不溢出；hive 入口品牌按钮保持原语 `overflow-hidden`

#### Scenario: 收起态品牌链接可访问名

- **WHEN** accounts 入口侧栏在桌面（`isMobile=false`）处于收起态（`data-collapsible=icon`，品牌文字被 `group-data-[collapsible=icon]:hidden` 隐藏）
- **THEN** 品牌链接仍具人可读 accessible name（`aria-label="FDE2E 账号"` 或 `sr-only` 文本），`getByRole("link", { name: "FDE2E 账号" })` 命中且 `toHaveAccessibleName("FDE2E 账号")`（role name 唯一）；桌面展开态不叠 `aria-label`，可访问名由可见品牌文案承担（含「FDE2E」与 `account.fde2e.com`）；hive 入口品牌链接保持「Hive 管理端」文本名

#### Scenario: 移动抽屉打开时不叠桌面收起态 aria-label

- **WHEN** accounts 入口在窄屏（`isMobile=true`）打开移动抽屉，且侧栏 `state` 仍为 `collapsed`（如 1280 先收起再缩到 390）
- **THEN** 品牌链接 MUST NOT 携带 `aria-label="FDE2E 账号"`（或任何仅桌面收起态使用的 `aria-label`），可访问名由可见品牌文案承担（含「FDE2E」与 `account.fde2e.com`）；`getByRole("link", { name: "FDE2E 账号" })` 不命中

### Requirement: 第三方授权同意页企业级版式

`/oauth/authorize/consent` MUST 以企业级同意页呈现：应用图标（`clientId` 映射图标库 `chat-web → chat`，未收录回退 lucide `AppWindowIcon` 裸字形）、应用名与回跳域名、当前账号行、带图标的权限项、吸底「拒绝（outline）/允许（主按钮）」（移动端满宽 44px）与安全脚注；文案 MUST 为消费级白话，MUST NOT 出现 `clientId`、OIDC、scope、授权范围等内部术语。预成型超椭圆/圆形图标 MUST NOT 叠加 `rounded-*` 或 `overflow-hidden` 裁剪（有图外层与 `img` 均无圆角；无母图兜底只渲染裸 lucide 字形，无 `rounded-*`、无 `--glass-control` 底色、无内距），任何路径 MUST NOT 出现 CSS 圆角裁剪。
#### Scenario: 应用图标与回跳域名

- **WHEN** 已登录用户以 `request=<id>` 打开 chat-web 的授权同意页
- **THEN** 卡片头部显示应用名「FDE2E Chat」、回跳域名 `chat.fde2e.com`，应用图标为 `https://center.fde2e.com/icons/chat/128.png`（`AppIcon` 母图），不出现 `chat-web` 或「客户端」字样

#### Scenario: 未知客户端回退字形

- **WHEN** 授权请求的 `clientId` 不在图标库映射（如 `echo-web`）
- **THEN** 应用图标渲染 lucide 字形 tile（`data-slot=app-icon` 内为 `svg` 无 `img`，裸字形，无 `rounded-*`/`glass-control`/底色），应用名与回跳域名仍显示

#### Scenario: 允许与拒绝动作

- **WHEN** 用户点击「允许」或「拒绝」
- **THEN** 分别 `POST /api/oauth/consent/<id>` `{decision:approve|deny}` 并整页跳转服务端返回的 `redirectUrl`（拒绝带 `error=access_denied`），同时经 `role=status` 状态区（先空后填、`aria-live=polite`）显示「已允许/已拒绝，正在返回…」与手动继续链接；动作区视觉顺序与 DOM/tab 顺序一致（拒绝在前、允许在后）；5xx 失败就地 `Alert` 可读错误、不跳转、按钮恢复可用；404/409/410 转入「授权请求无效」终态

#### Scenario: 已允许过提示

- **WHEN** `GET /api/oauth/consent/<id>` 返回 `alreadyApproved=true`
- **THEN** 页面以信息性 `role=status`（非 `role=alert`）显示「你之前已允许过该应用」提示（本次仍需确认），「允许」按钮仍可用

#### Scenario: 五态覆盖

- **WHEN** 同意页处于加载中、读取失败（5xx）、请求无效（缺 `request` 或 4xx 终态）、已允许过、已提交成功
- **THEN** 分别呈现同形骨架（`role=status` + `aria-busy`、动作区禁用）、`ErrorState` 可重试（重试后恢复内容）、「授权请求无效」错误态 + 返回我的账号、已允许过提示、成功回执

#### Scenario: 授权页应用图标与账号品牌无圆角裁剪

- **WHEN** 打开 chat-web 授权同意页并检查应用图标与账号品牌位的计算样式
- **THEN** 应用图标 `img` 的 `border-radius` 为 `0px`、从 `img` 到直接图标壳层 `[data-slot=app-icon]` 之间无 `overflow-hidden` 容器（`Card` 等页面布局容器不计），外层 tile 不带 `rounded-*`；`AccountBrandMark` 的 `img` 同样无圆角裁剪

### Requirement: 管理端导航含「应用中心」入口

Hive 管理端侧栏「应用」分组 SHALL 在「应用目录」之后提供「应用中心」入口（路径 `/apps/center`，
面包屑 `ROUTE_META["/apps/center"] = {title:"应用中心", group:"应用"}`），该入口与页面 MUST 仅
internal admin 可见/可访问（`adminOnly` + 路由 `AdminOnly`）；页面 MUST 遵循五态矩阵（加载骨架/
空态/可重试错误/权限不足/成功 Toast）与中文枚举映射（分类、类型、发布状态不直出英文值）。

#### Scenario: 管理员打开应用中心页

- **WHEN** internal admin 在 Hive 管理端点击侧栏「应用中心」
- **THEN** 进入 `/apps/center`，可见「应用目录」与「图标库」两个标签页，展示 center 应用与本地
  登记、发布状态与操作按钮；非管理员看不到该导航项，直接访问 `/apps/center` 得到权限不足态

### Requirement: Steps 步骤工作流组件

控制台 SHALL 提供可复用的 `Steps` 组件（`components/blocks/steps.tsx`），以官方底座件组合
（`Badge` 步骤标记 / `Button` 回跳触发器 / `Separator` 连接线 + lucide 单色图标）实现多阶段流程的组织方式；
MUST NOT 引入第三方 stepper 依赖，MUST NOT 手写覆盖官方件几何或自造材质。
Steps MUST 以语义化列表（`ol`/`li`）呈现步骤标题与状态（`done`/`current`/`upcoming`），
当前步 `<li>` 带 `aria-current="step"`，每步标题即步骤内容的 `aria-labelledby` 目标；已完成步骤
SHALL 可经官方 `Button`（原生键盘可达，Enter/Space 可触发）回跳（`onStepChange`），回跳后焦点交给当前步标签，
MUST NOT 锁定焦点或新增 z-index 层。
窄屏（<sm）MUST 转为纵向步骤列表且无页面级横向溢出，主操作位于步骤页脚且触控目标 ≥44px。

#### Scenario: 步骤状态与当前步

- WHEN 渲染 Steps 且 `current` 为第 2 步
- THEN 第 1 步标记为已完成（`data-status="done"`，可回跳），第 2 步 `aria-current="step"`，后续步骤为未开始（`data-status="upcoming"`）；页脚显示「上一步」与当前步主操作/「下一步」按钮。

#### Scenario: 已完成步骤回跳不丢状态

- WHEN 用户在第 3 步点击第 1 步（已完成）或按 Enter/Space 触发其按钮
- THEN `onStepChange` 被调用并切到目标步骤，已完成步骤的选择状态保留（不重新请求或重置已配置选择）。

#### Scenario: 窄屏纵向与触控

- WHEN 视口宽度 < 640px 打开步骤流页面
- THEN 步骤列表纵向排列（不横溢），步骤页脚按钮 `max-md:h-11 pointer-coarse:h-11`（≥44px）。

### Requirement: Steps 组件 Sheet 内嵌形态

`Steps` 组件 SHALL 支持可选 `variant?: "default" | "sheet" | "dialog"`（默认 `"default"`），
`variant="sheet"` 供 Sheet 内嵌向导复用、`variant="dialog"` 供 Dialog 内嵌向导复用，均不改变默认页面形态的既有行为与 API。
`dialog` 形态 MUST 保持同一套 `ol`/`li`、`aria-current="step"`、`data-status`、已完成步回跳与焦点归还语义；
步骤条 MUST 为紧凑纵向排列，根布局 MUST 为 `min-h-0 flex-1 flex-col`，内容区 MUST 自带
`min-h-0 flex-1 overflow-y-auto` 纵向滚动，页脚 MUST 仅 `shrink-0`。
窄屏（<md）内嵌形态 MUST 无横向溢出且步骤触发器与页脚按钮触控高度 ≥44px。
`default` 形态的 `footer` prop 仍 MUST 可用（未传则不渲染页脚）。

#### Scenario: 默认页面形态不回归

- **WHEN** 渲染 Steps 且未提供 `variant`（默认 `"default"`）
- **THEN** 根布局、内容区与页脚（传 `footer` 时 `flex-col-reverse + 边框 + sm:flex-row`；不传则不渲染页脚）与此前一致，`Steps` 默认形态外观不变；`/capabilities` 的步骤主操作由壳层页脚承载（`/capabilities` 断言见「页脚操作区与首批接入」）

#### Scenario: Sheet 内嵌形态复用同一语义

- **WHEN** 创建隧道 Sheet 以 `Steps variant="sheet"` 渲染 3 步向导
- **THEN** 步骤条纵向紧凑排列、当前步 `aria-current="step"`、已完成步按钮可回跳、内容区独立滚动（`pb-6`）、页脚按钮在 Sheet 底部且不撑出横向滚动

#### Scenario: Dialog 内嵌形态复用同一语义

- **WHEN** 注册 OIDC 应用对话框以 `Steps variant="dialog"` 渲染两步向导
- **THEN** `data-variant="dialog"`，步骤条纵向紧凑、当前步 `aria-current="step"`、已完成步按钮可回跳、内容区独立滚动且 `pb-4`、页脚只占 `shrink-0` 且工作按钮在对话框底部不撑出横向滚动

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

- **WHEN** URL 令牌身份在 390px 视口打开任一壳内页面
- **THEN** `令牌登录` 徽章（`data-testid="token-login-badge"`）位于顶栏身份行（与标题同行/换行均可），不遮挡标题，不产生横向溢出

#### Scenario: webmail 例外布局

- **WHEN** 打开 `/mail`
- **THEN** 顶栏 identity 仍显示「应用 › 邮件」（或注册标题），内容区保持三栏全高工作区（不出现 `p-4 lg:p-6` 常规 padding 包裹）；窄屏两行顶栏高度由 `--header-height` 统一扣除，工作区无横向溢出

### Requirement: Steps 对话框套用流程复用

权限模板套用流程的共用对话框组件（`components/blocks/template-apply-dialog.tsx`）SHALL 以 `Steps variant="dialog"`
承接三处套用入口（模板页套用/批量套用、客户/组织详情共用），复用与注册向导/创建隧道一致的 Dialog 内嵌形态：
固定 `DialogTitle` + `sr-only` `DialogDescription`、纵向紧凑步骤条、独立滚动内容区与 `shrink-0` 页脚（工作按钮走
`DialogFooter`），不使用第三方 stepper、不手写步骤按钮切换。对话框 SHALL 采用 `DialogContent layout="split"` +
`DialogBody scrollable={false} padded={false}` 三段结构（header 固定 / Steps 步骤区 / 固定页脚）。
共用底座 MUST 提供步骤常量/回跳规则、差异列表、
重新预览、错误与失效 Alert 与上一步/下一步按钮。

#### Scenario: 套用流程对话框为 Steps Dialog 内嵌形态

- **WHEN** 打开 `/permission-templates` 的「套用模板」或「批量套用」对话框，或客户/组织详情的「套用权限模板」对话框
- **THEN** 呈现 `data-variant="dialog"` 的三步步骤条（`navigation` 有 `aria-label`、`ol`/`li`、当前步 `aria-current="step"`），当前步内容区由当前步标题命名，页脚工作按钮在对话框底部（`data-layout="split"`、`steps-content` 为唯一滚动区、header 带三段内距）

#### Scenario: 共用差异列表与失败提示

- **WHEN** 预览返回 added/removed/unchanged/skipped 或 previewHash，或确认失败返回错误
- **THEN** 差异以共用列表呈现四类徽章计数与逐项 slug，previewHash 以「预览标识：」展示；失败以就地 `Alert`（套用失败/批量套用失败）或行内错误展示，不静默失败

### Requirement: Steps 对话框可变步数流程复用

`/tokens` 创建访问令牌对话框 SHALL 以共享 `Steps`（`variant="dialog"`）承接可变步数工作流（只读 1 步 / 含写权限 2 步）：
固定 `DialogTitle` + `sr-only` `DialogDescription`、纵向紧凑步骤条、独立滚动内容区与 `shrink-0` 页脚（工作按钮走
`DialogFooter`），不使用第三方 stepper、不手写步骤按钮切换。`PermissionPicker` 在 `dialog` 形态传 `hideSave` 时 MUST
隐藏内置取消/保存动作与危险授予门，由外层步骤页脚承接主操作，并保留统计、已选 chips 与未保存提示；默认（未传 `hideSave`）
的 dialog 形态与 page 形态 MUST 不回归。

#### Scenario: 创建令牌对话框为 Steps Dialog 内嵌形态

- **WHEN** 打开 `/tokens` 的创建访问令牌对话框（只读默认或选择写作用域）
- **THEN** 呈现 `data-variant="dialog"` 的步骤条（`navigation` 有 `aria-label`、`ol`/`li`、当前步 `aria-current="step"`），当前步内容区由当前步标题命名，页脚工作按钮在对话框底部且选择器自带动作行已隐藏

#### Scenario: PermissionPicker dialog hideSave 交由外层页脚

- **WHEN** 渲染 dialog 形态 `PermissionPicker` 并传入 `hideSave`
- **THEN** 底部摘要保留已选统计、chips 与未保存提示，不渲染内置取消/保存按钮与危险授予确认；未传 `hideSave` 的 dialog 形态仍渲染内置保存动作

### Requirement: 管理端 AI 员工直达入口与页面

hive 管理端「员工管理」组 SHALL 提供「AI 员工直达」（`/agent-quick-access`）条目，可见性由挂靠关系决定：当前账号有有效挂靠时出现（无论是否 admin），无挂靠、加载中或请求失败时隐藏；该条目 MUST NOT 仅凭 admin 身份显示。四个既有管理条目保持 admin-only。页面 MUST 以新标签页打开 FDE2E 账号 / Hive 管理端 / 工作邮箱三条链接并提供复制，遵守五态与移动端 44px 触控。

#### Scenario: 侧栏按挂靠关系显示直达条目

- **WHEN** hive 入口下，管理员或非管理员 internal 账号的 `GET /api/agent-quick-access` 返回非空 `items`
- **THEN** 侧栏出现「员工管理」组且仅包含「AI 员工直达」之外的 admin 条目对该账号仍为 admin-only；新条目「AI 员工直达」对该账号可见；无挂靠或查询失败时该条目隐藏且不崩溃

#### Scenario: 非 admin 有挂靠时可见员工管理组

- **WHEN** 非 admin internal 账号有有效挂靠
- **THEN** 侧栏显示「员工管理」组，其中只有「AI 员工直达」一项（员工列表/能力分配/邮箱管理/邀请注册仍隐藏）；无挂靠时该组整体不显示

#### Scenario: 直达页面五态与三条链接

- **WHEN** 用户打开 `/agent-quick-access`
- **THEN** 加载中显示骨架；失败显示可重试错误态；403/非内部显示权限不足态且不渲染列表；空挂靠显示「还没有挂靠的 AI 员工」并引导 `/agent-attachments`；成功时每行提供「FDE2E 账号」「Hive 管理端」「工作邮箱」三个 `target="_blank" rel="noopener noreferrer"` 链接（分别为 `account.fde2e.com/?token=…`、`hive.fde2e.com/?token=…`、`hive.fde2e.com/mail?token=…`）与复制按钮，并提示链接含访问令牌、请勿公开分享

#### Scenario: 直达页面移动端无溢出与触控尺寸

- **WHEN** 视口为 390px 宽
- **THEN** 列表切卡片形态，链接与复制按钮触控高度 ≥44px（`max-md:h-11 pointer-coarse:h-11`），页面无横向溢出

### Requirement: Dialog 三段标准布局（DialogBody 与 split）

`components/ui/dialog.tsx` SHALL 提供 `DialogContent layout?: "default" | "split"`（默认 `default` 保持官方 `grid gap-4 p-4` 不变）与新增 `DialogBody`。
`layout="split"` 为 `flex flex-col max-h-[calc(100dvh-2rem)] gap-0 overflow-hidden p-0` 限高框，固定 `DialogHeader`、唯一可滚动 `DialogBody`、
固定 `DialogFooter`（官方样式，split 下无 `-mx-4 -mb-4` 负 margin）。`DialogBody` 支持 `scrollable={false}` 与 `padded={false}`（Steps 内嵌）。
可滚动/带页脚对话框 MUST 用 split 三段，MUST NOT 整框覆盖 `overflow-y-auto` 或以 `mx-0 mb-0 p-0` 手工抵消 footer 样式。

#### Scenario: 默认路径不回归

- **WHEN** 渲染未传 `layout` 的 `DialogContent`（小确认/短表单对话框）
- **THEN** `data-layout="default"`，类名保持官方 `grid gap-4 p-4 sm:max-w-sm`；`DialogFooter` 保留官方 `-mx-4 -mb-4 border-t bg-muted/50 p-4`；不渲染 `DialogBody`

#### Scenario: split 三段结构

- **WHEN** 以 `layout="split"` 渲染 `DialogHeader` + `DialogBody` + `DialogFooter`
- **THEN** `DialogContent` 为 `flex flex-col max-h-[calc(100dvh-2rem)] gap-0 overflow-hidden p-0`；`DialogHeader` 固定顶部带 `px-4 pt-4 pb-2`；`DialogBody` 是对话框内唯一 `overflow-y-auto` 容器且带 `px-4 py-2 gap-4`；`DialogFooter` 固定底部带 `shrink-0 border-t bg-muted/50 p-4` 且不带负 margin

#### Scenario: 长内容仅 body 滚动，头脚固定

- **WHEN** 以 split 三段渲染超出 `max-h` 的长内容（列表/表单/JSON 文本）
- **THEN** 滚动只发生在 `DialogBody`；`DialogHeader` 与 `DialogFooter` 始终位于对话框顶部/底部可见；390 窄屏无横向溢出且关闭钮/页脚按钮触控热区 ≥44px

#### Scenario: Steps 内嵌向导的三段结构

- **WHEN** `Steps variant="dialog"` 置于 split 对话框的 `DialogBody scrollable={false} padded={false}` 内
- **THEN** 步骤条位于 body 顶部固定、步骤内容区（`steps-content`）承担唯一纵向滚动、页脚走固定 `DialogFooter`；header 与步骤条之间保留三段内距（`pb-2`）不再贴死

### Requirement: 本轮清单内可滚动对话框迁到三段标准

本轮迁移清单内带滚动内容或底部操作条的 `Dialog` MUST 迁到 split 三段（`DialogHeader` + `DialogBody` + `DialogFooter`），保留宽度上限（`sm:max-w-*`）、原 `max-h-[90vh]` 上限（其余按 split 默认限高）与既有校验/请求/五态语义。
带表单的对话框 MUST 将 `<form>` 作为 `DialogContent` 直接 flex 子级（`min-h-0 flex-1 flex-col`）包裹 body 与 footer。
小确认/短表单、`tokens-page.tsx` 与 `compose-dialog.tsx` 不在本轮清单内（继续默认 layout 或各自形态）。

#### Scenario: 迁移清单与尺寸上限保留

- **WHEN** 打开清单内对话框（权限模板/OIDC/邀请注册/应用目录与中心/AI 员工挂靠/交易渠道与商品/域名通道与记录/阿里云 RAM/短信/Token API/Dive 与 Models 配置档/一次性凭据/头像/**统计卡明细**/邮件标签/快捷键/PAY 帮助）
- **THEN** 均为 `data-layout="split"` 三段；原 `sm:max-w-*` 宽度上限保留；原 `max-h-[90vh]` 对话框保留 `max-h-[90vh]`；原默认 `sm:max-w-sm` 的域名通道对话框不额外放宽宽度

#### Scenario: 表单对话框 header/body/footer 有节奏且仅 body 滚动

- **WHEN** 打开 `permission-templates` 编辑模板、`domains` 新建解析记录、`aliyun-ram` 新增账户或 `sms` 新建通道等长表单对话框
- **THEN** `data-layout="split"`；`dialog-header` 带 `px-4 pt-4 pb-2`；`dialog-body` 为唯一滚动区并带 `px-4 py-2`；`dialog-footer` 固定底部带 `border-t bg-muted/50 p-4`；提交/取消按钮仍触发既有校验与请求且 390 触控 ≥44px

#### Scenario: 只读/长文本对话框仅内容滚动

- **WHEN** 打开 Token API 设备详情、一次性凭据（frpc 配置）、PAY 帮助或统计卡明细对话框
- **THEN** 标题与底部按钮固定可见、仅 `DialogBody` 纵向滚动；长文本（多行凭据/JSON/文档）不把页脚挤出视口

#### Scenario: 邀请注册与能力选择器双栏对话框

- **WHEN** 打开 `/invite-registrations` 创建对话框
- **THEN** 仍为双栏（左表单 / 右 `PermissionPicker variant="dialog"`）且整体处于 split 三段框内；`DialogBody` 在窄屏承担唯一整框滚动、md+ 双栏内 `PermissionPicker` 自身滚动；提交按钮位于选择器底部摘要条内、语义不变

### Requirement: 沉浸式壳层覆盖与安全区

壳层 MUST 以覆盖方式承载 header 与页脚：顶栏框 `[data-slot="topbar-frame"]` 为 `sticky top-0` 且带与展开态占位等高的负 margin-bottom，`<footer data-slot="app-footer">` 为 `sticky bottom-0` 且带与页脚高度等高的负 margin-top，使主体滚动内容可滚到二者下方穿过。内容区 MUST 经单源 `padding` 安全区让位：`padding-top` 扣 `--header-height`、`padding-bottom` 扣 `--footer-height`，另加 `--content-inset`；顶栏与页脚 MUST 具 `glass-panel` 材质（backdrop-blur 生效）。

#### Scenario: 壳层尺寸变量单源

- **WHEN** 解析 `glass.css` 的 `:root` 与 `<1024px` 媒体查询
- **THEN** `--header-height` 为 ≥1024 56px / <1024 108px，`--header-bar-height` 为 56px，`--footer-height` 默认 `0px`（`<main data-has-footer="true">` 时等于 `--footer-panel-height`），`--footer-panel-height` 为 ≥1024 56px / <1024 68px，`--content-inset` 为 <1024 16px / ≥1024 24px；既有 `--header-height` 使用点（webmail/contact 全高与 sticky 卡片）语义不变

#### Scenario: 无页脚页面底部不预留

- **WHEN** 打开未挂载 `PageFooter` 的页面（如 `/users`、`/tunnels`、`/mail`）
- **THEN** `<main>` 无 `data-has-footer` 属性，DOM 中无 `[data-slot="app-footer"]`，`--footer-height` 为 `0px`，内容区 `padding-bottom` 仅为 `--content-inset`（不预留页脚高度）

#### Scenario: 有页脚页面渲染覆盖式操作条

- **WHEN** 打开挂载 `PageFooter` 的 `/capabilities` 或 `/settings`
- **THEN** `<main data-has-footer="true">`，`<footer data-slot="app-footer">` 为 `sticky bottom-0` 且带 `glass-panel`（backdrop-blur 生效），页脚渲染在 `[data-slot="page-footer-slot"]` 宿主内；`/capabilities` 页脚含「上一步 / 下一步：确认并保存 / 保存变更」，`/settings` 页脚含 dirty 提示与「还原 / 保存修改」；内容区 `padding-bottom` = `--footer-panel-height` + `--content-inset`

#### Scenario: 内容可滚到顶栏与页脚下方

- **WHEN** 在有页脚的 `/settings` 或 `/capabilities` 向下滚动
- **THEN** 顶栏 `rect.top === 0` 且内容元素 `rect.top` 为负（内容已滚到顶栏下方）；页脚 `rect.bottom === 视口高度` 且末段内容可滚到页脚下方再回看；`getComputedStyle(header).backdropFilter` 非 `none`

#### Scenario: 全高工作区不启用页脚

- **WHEN** 打开 `/mail` 或 `/contact`
- **THEN** 内容区保持三栏全高内部滚动容器（高度扣 `--header-height` 与既有上边距），无 `[data-slot="app-footer"]`、无 `data-has-footer`，无横向溢出

### Requirement: 按需页脚注册与渲染

壳层页脚 MUST 按需启用：页面经 `PageFooter` 向 `PageChromeProvider` 注册页脚后，壳层才渲染 `<footer data-slot="app-footer">` 与 `[data-slot="page-footer-slot"]` portal 宿主，`PageFooter` 的子树经 portal 渲染进该宿主；未注册的页面 MUST NOT 渲染 footer 或占位。多个 `PageFooter` 并存时 MUST 以后注册者为准，卸载后回落前一个/无页脚。壳层 MUST 只订阅「是否存在页脚」稳定布尔与宿主元素，页脚内容随页面状态更新 MUST NOT 重渲染整壳。无 `PageChromeProvider`（独立挂载/单测）时 `PageFooter` MUST 原位降级渲染为 `[data-slot="page-footer"]` 且不报错。

#### Scenario: 页脚按需出现与卸载回退

- **WHEN** 在 `AppShell` 内挂载一个带 `PageFooter` 的子页面，随后卸载该页面
- **THEN** 挂载时 `<footer data-slot="app-footer">` 出现、`<main data-has-footer="true">`；卸载后 `[data-slot="app-footer"]` 与 `data-has-footer` 均消失，内容区不再预留底部安全区

#### Scenario: 页脚内容更新不重渲染壳层

- **WHEN** `PageFooter` 子树因页面本地状态（如 dirty 切换）更新
- **THEN** 内容更新只发生在 portal 子树内；壳层 `AppShell` 不因页脚内容变化重渲染（只订阅存在性布尔/宿主）

#### Scenario: 无 Provider 独立降级

- **WHEN** 独立渲染 `<PageFooter>`（无 `PageChromeProvider`）
- **THEN** 不抛错，内容原位渲染在 `[data-slot="page-footer"]` 内；有 Provider 时该原位节点不出现，内容进入壳层宿主

### Requirement: 移动端顶栏滚动收起

仅窄屏（<1024px，`matchMedia("(max-width: 1023px)")` 匹配）两行顶栏启用滚动收起：向下滚动达到阈值后顶栏 MUST 收起为**单行工具行**（保留侧栏开关、作用域切换器、命令面板、通知、主题、账户菜单；视觉隐藏第二行页面身份行——分组/标题/meta/令牌徽章），顶栏高度 MUST 等于 `--header-bar-height`（56px，与桌面 56px 一致）；顶栏 MUST NOT 整体隐藏。收起时 `h1#page-title` MUST 保留在 DOM 中（`<main aria-labelledby="page-title">` 语义不变），身份行 MUST NOT 新增可聚焦项。

#### Scenario: 下滚收起为单行工具行

- **WHEN** 390×844 视口打开 `/users` 或 `/settings`（初始展开两行，顶栏高度 108px），向下滚动超过 32px
- **THEN** 顶栏高度变为 56px（单行），侧栏开关/作用域切换器/搜索/通知/主题/账户六类工具控件仍可见，第二行身份行视觉折叠（`data-slot="topbar-identity"` 高度 0 或 `opacity: 0`），`h1#page-title` 仍在 DOM 中且全站唯一

#### Scenario: 身份行无新增可聚焦项且 h1 语义保持

- **WHEN** 390px 视口顶栏收起后查询 DOM 与 Tab 顺序
- **THEN** `document.querySelectorAll("h1").length === 1` 且位于 `<header>` 内；`<main aria-labelledby="page-title">`；身份行（`h1`/面包屑/`page-meta`/令牌徽章）内无可聚焦元素；顶栏可聚焦项仍仅为工具行控件

### Requirement: 移动端顶栏收起判定与恢复

收起判定 MUST 采用滚动方向 + 阈值滞回：向下累计位移 ≥32px 收起，向上累计位移 ≥16px 展开，方向反转即清零反向累计；`scrollY <= 8`（回到顶部）MUST 强制展开。滚动监听 MUST 经 `requestAnimationFrame` 节流且不改变文档流占位（收起/展开不引起内容跳动或滚动自反馈循环）。阈值内抖动 MUST NOT 切换状态。路由切换（`pathname` 变化）MUST 恢复展开态；`≥1024px` MUST NOT 启用收起（桌面单行顶栏不变）；`prefers-reduced-motion: reduce` MUST 禁用高度/透明度过渡（即时切换，结果不变）。

#### Scenario: 上滚恢复两行

- **WHEN** 顶栏处于收起态，用户向上滚动累计 ≥16px
- **THEN** 顶栏恢复两行 108px，身份行（分组/标题/meta）重新可见；页面标题与 meta 文本不变

#### Scenario: 回到顶部恢复

- **WHEN** 顶栏处于收起态，用户滚动回到页面顶部（`scrollY <= 8`）
- **THEN** 顶栏强制展开为两行 108px

#### Scenario: 阈值内抖动不切换

- **WHEN** 顶栏展开时向下滚动 10px 再向上滚动 8px（累计均低于阈值），或顶栏收起时向上滚动 8px 再向下滚动 5px
- **THEN** 顶栏状态保持不变（展开不收起、收起不展开），不产生高度抖动

#### Scenario: 路由切换恢复展开

- **WHEN** 顶栏收起态下从 `/users` 导航到 `/tunnels`（或任何壳内路由）
- **THEN** 顶栏恢复为两行展开态（`data-header-collapsed` 缺省），身份行显示新页面标题

#### Scenario: 桌面宽度不启用收起

- **WHEN** 1440×900（或任意 ≥1024px）视口打开同一页面并向下滚动 500px
- **THEN** 顶栏不变（单行 56px），无 `data-collapsed` / `data-header-collapsed`；无身份行折叠

#### Scenario: 尊重 reduced-motion

- **WHEN** 系统 `prefers-reduced-motion: reduce` 且顶栏收起/展开
- **THEN** 状态切换即时完成，不播放高度/透明度过渡（CSS 过渡被禁用），功能与高度结果不变

### Requirement: SaveBar 按需保存页脚与 slideInUp

页面级 dirty 保存栏 SHALL 统一为标准 `SaveBar`（基于 `PageFooter`，「SafeFooter」），按需出现并 slideInUp 进场。MUST 仅在 `dirty` 为真时渲染（`dirty && invalid` 仍显示），`!dirty` 时 MUST NOT 渲染 `PageFooter`：无 `app-footer`、`--footer-height` 归零、无「所有修改已保存」文案（保存反馈由 toast 承担）。`SaveBar` MUST 含 `aria-live="polite"` 状态文案、`还原` 与 `保存修改`（Spinner；`invalid`/`pending` 禁用）、触控 ≥44px。进场 MUST 用 `animate-in fade-in-0 slide-in-from-bottom-2`，`prefers-reduced-motion: reduce` MUST 禁用动画（`data-motion="reduced"`）且不改文档流高度。Card 内局部表单与 Dialog 提交按钮保留原形态。

#### Scenario: 无改动时不渲染 SaveBar

- **WHEN** 打开 `/apps/chat`、`/admin/settings` 或 `/mail/settings` 且表单无改动
- **THEN** `<main>` 无 `data-has-footer`，DOM 无 `[data-slot="app-footer"]` 与 `[data-slot="page-footer"]`，无「保存修改」/「保存签名」按钮，无「所有修改已保存」文案；内容区 `padding-bottom` 仅为 `--content-inset`

#### Scenario: 有改动时 slideInUp 进场并可用

- **WHEN** 在 `/apps/chat` 切换任一配置开关（或 `/admin/settings` 改注册模式、`/mail/settings` 改签名）
- **THEN** `[data-slot="app-footer"]` 与 `[data-slot="page-footer"]` 出现且带 `animate-in` + `slide-in-from-bottom-2` 类；状态文案经 `aria-live="polite"` 显示「有未保存的修改」；`还原`/`保存修改` 按钮可用且 `max-md:h-11 pointer-coarse:h-11`；`<main data-has-footer="true">`；`prefers-reduced-motion: reduce` 时上述动画类不存在且 `page-footer` 带 `data-motion="reduced"`

#### Scenario: 校验失败仍显示但保存禁用

- **WHEN** `/apps/chat` 模型输入非法或 `/admin/settings` TTL 越界
- **THEN** SaveBar 仍显示，状态文案为「有未保存的修改，请先修正错误」（或自定义 invalidLabel），`保存修改` 禁用，`还原` 可用

#### Scenario: 保存成功或还原后 SaveBar 消失

- **WHEN** 点击 `保存修改` 且 PUT 成功（或点击 `还原`）
- **THEN** dirty 归 false → `[data-slot="app-footer"]`、`[data-slot="page-footer"]` 与 `<main data-has-footer>` 均消失；保存成功有 toast（`Chat 应用配置已保存`/`注册策略已保存`/`签名已保存`）；无「所有修改已保存」残留文案

#### Scenario: 首批页面迁移与保留清单

- **WHEN** 打开 `/apps/chat`、`/admin/settings`、`/mail/settings`、`/oauth/consent`
- **THEN** `/apps/chat` 无自写 `sticky bottom-4` 卡片与 `pb-44`/`pb-28` 预留（`ChatRechargeCard` 保留卡内保存与状态文案）；`/admin/settings` 用 `SaveBar`；`/mail/settings` 签名改动时出现 `SaveBar`（保存按钮文案「保存签名」）；`/oauth/consent` 允许/拒绝经 `PageFooter` 渲染；Card 内局部表单（`/pay/app-detail` 三处、`/pay/channel-detail`、`/apps/magpie` Dialog、org 名称/席位等）保留原样

#### Scenario: 决策页动作栏经沉浸式 PageFooter 渲染

- **WHEN** 打开 `/oauth/authorize/consent?request=<id>`（不挂 AppShell 的独立页）
- **THEN** 允许/拒绝按钮与安全脚注渲染在 `[data-slot="app-footer"]` 内的 `[data-slot="page-footer"]`（无自写 `sticky bottom-4` 卡片）；拒绝在前/允许在后 DOM 与 Tab 顺序不变；点击后的提交/失败 Alert/`role=status` 回执/整页跳转行为不变

#### Scenario: 独立决策页 390 页脚按实际高度避让

- **WHEN** 390×844 视口打开可决策的 `/oauth/authorize/consent?request=<id>`
- **THEN** 页面壳为 `flex min-h-svh flex-col` 列（header / `main flex-1` / footer 依次为兄弟节点），`app-footer` 为列内最后一个 `shrink-0 sticky bottom-0` 子项并按实际内容撑高（允许/拒绝按钮 + 安全脚注换行后高于 `--footer-panel-height` 也不遮挡首屏内容），`main` 不再使用固定 `pb-[calc(--footer-panel-height+…)]` 占位；无多余垂直滚动、按钮 `w-full max-md:h-11 pointer-coarse:h-11` 满宽 44px；`app-footer` 不套壳层负 margin-top

#### Scenario: 签名页无权限/空态不探测 webmail 会话

- **WHEN** 打开 `/mail/settings` 且账号缺少 `mail.basic` 能力，或 `/api/mail/me` 返回「还没有工作邮箱」（或邮箱非 active）
- **THEN** 页面呈现权限不足/空态/状态提示，**不**发起 `/api/mail/webmail/session` 或其它 `/api/mail/webmail/*` 请求（会话查询仅在 `mail.basic` 通过且邮箱 `status=active` 时启用）；无 `[data-slot="app-footer"]`

### Requirement: 页脚操作区与首批接入

壳层页脚操作区 SHALL 承载「上一步 / 下一步 / 保存 / 还原」类主次操作：左侧可放状态提示（`aria-live`），右侧放操作按钮；窄屏（<md）按钮触控高度 MUST ≥44px；页脚操作 MUST 与内容区操作条（`data-slot="page-header"`）分工不重复。首批接入 MUST 覆盖 `/capabilities`（Steps 页脚进壳层页脚；`Steps` 组件既有 `footer` API 与 Sheet/Dialog 内嵌页脚不变）与 `/settings`（自写 `sticky bottom-4` 保存栏与 `pb-32 sm:pb-20` 预留移除，改壳层页脚；加载/错误分支不启用页脚）。

#### Scenario: 能力分配页脚经壳层渲染

- **WHEN** 管理员打开 `/capabilities` 进入步骤 1/2/3
- **THEN** 「下一步：配置能力」「上一步 / 下一步：确认并保存」「上一步：返回配置 / 保存变更」按钮位于 `[data-slot="app-footer"]` 区域内（Steps 页脚插槽经 `PageFooter` portal），步骤 2→3、保存 payload、危险确认门与回跳行为不变

#### Scenario: 注册策略页脚经壳层渲染

- **WHEN** 管理员打开 `/settings`
- **THEN** 内容区不再有自写 `sticky bottom-4` 保存栏与 `pb-32 sm:pb-20`；dirty 提示与「还原 / 保存修改」位于 `[data-slot="app-footer"]` 内；改动保存与离开确认行为不变

### Requirement: 错误监控接入向导的 Steps 三步语义

`/apps/bugsink/setup` 接入向导 SHALL 以页面级共享 `Steps`（`variant="default"`）组织三步：
`project`（选择项目）→ `dsn`（复制 DSN）→ `sdk`（写进 SDK 初始化配置）；`ariaLabel` MUST 为「接入向导步骤」，
步骤条 MUST 以 `ol`/`li` 呈现并带 `aria-current="step"`、`data-status`（`done`/`current`/`upcoming`）与内容区
`aria-labelledby`。页面 MUST NOT 再用手写编号圆圈（`1`/`2`/`3`）或平铺 3 张 `Card` 同屏展示三步，步骤标题 MUST
由 `Steps` 承担。步骤状态机由页面持有，`project`/`dsn`/`sdk` 为稳定步骤 id；每步只聚焦一个动作，页脚走
`Steps.footer`（`project` 步「下一步」；`dsn` 步「上一步 / 下一步」；`sdk` 步「上一步 / 去问题列表看看」）。

#### Scenario: 三步步骤语义与无手写编号

- **WHEN** 管理员打开 `/apps/bugsink/setup?project=7`
- **THEN** 呈现 `navigation` 名「接入向导步骤」的 3 个 `data-slot="step"`（`project`/`dsn`/`sdk`），当前步带
  `aria-current="step"` 且内容区以其标题命名；页面无手写编号圆圈、无平铺 `Card` 结构

#### Scenario: 前进、后退与已完成步回跳保留状态

- **WHEN** 用户选择项目后依次点「下一步」到 `dsn`、再到 `sdk`，在 `sdk` 步切换语言后点击已完成步 `project` 回跳，
  或点「上一步」返回
- **THEN** 步骤切换写 `aria-current="step"` 只落在当前步；回跳/返回后已选项目与已选语言保留，不重置、不重发已缓存请求

### Requirement: 接入向导的约束与五态

`project` 步 MUST 覆盖项目列表加载（`role="status"` 骨架）、加载失败（`ErrorBlock` + 重试）、空列表（`EmptyState` +
刷新/查看项目列表动作）与正常（`Select`，`aria-label="选择要接入的项目"` + slug 文本）；无有效项目时 MUST NOT
可进入 `dsn` 步（「下一步」禁用且步内拦截）。`dsn` 步 MUST 覆盖 `useBugsinkSetup` 加载（`role="status"
aria-label="DSN 加载中"`）、失败（`ErrorBlock` + 重试）与成功（DSN + `CopyButton` + slug 说明，保留「DSN 会出现在
客户端代码里…」）；DSN 未成功加载时 MUST NOT 可进入 `sdk` 步（「下一步」禁用且步内拦截）。两层能力门
（`bugtracker:read` / `bugtracker:manage`）与 fallback 文案 MUST 保留；无 manage 能力 MUST NOT 请求 setup 接口。

#### Scenario: 项目约束拦截与重试

- **WHEN** 项目列表为空、加载失败或 `?project=` 指向不存在的项目
- **THEN** 「下一步」禁用且点击不切换步骤；加载失败/空态可按「重试/刷新项目」恢复后前进

#### Scenario: DSN 约束拦截与重试

- **WHEN** DSN 请求加载中或失败（如上游 503 `E_APP_UNAVAILABLE`）
- **THEN** `dsn` 步显示骨架或可重试 `ErrorBlock`（不吐上游原文），「下一步」禁用；重试成功后恢复并可进入 `sdk` 步

#### Scenario: 权限门与无 manage 不请求 DSN

- **WHEN** 具备 `bugtracker:read` 但无 `bugtracker:manage`
- **THEN** 呈现「接入信息仅管理员可见」+「返回项目列表」，且不发出 `/api/apps/bugsink/setup/` 请求

### Requirement: 接入向导 SDK 步与 URL 同步

`sdk` 步 MUST 保留四语言 `Tabs`（`aria-label="SDK 语言"`、`SDK_LANGUAGES`/`snippetFor`、`PlainTextBlock`、
`CopyButton` label「复制初始化片段」）、「如何确认接入成功」`Alert` 与页脚「去问题列表看看」Link（保留 `?project=`
透传）；MUST NOT 编造安装命令或新增「发送测试事件」。`?project=` URL 同步 MUST 保留（默认选第一项写 URL、切换项目写
URL）；直接打开带 `?project=` 的链接 MUST 落在可达的 `project` 步且不崩溃。窄屏 MUST 无横向溢出，页脚按钮与步骤触发器
触控高度 ≥44px（`max-md:h-11 pointer-coarse:h-11` / `max-md:min-h-11 pointer-coarse:min-h-11`）。

#### Scenario: SDK 步语言切换与问题列表链接

- **WHEN** 用户在 `sdk` 步在「浏览器 / Node.js / Python / Go」间切换
- **THEN** 对应语言片段与「复制初始化片段」按钮保留，页脚「去问题列表看看」指向 `/apps/bugsink/issues?project=<id>`

#### Scenario: 直接打开 ?project= 与窄屏触控

- **WHEN** 直接访问 `/apps/bugsink/setup?project=9`，或在 390 宽度下操作向导
- **THEN** 落 `project` 步并显示该项目（不存在时不可前进），步骤列表纵向排列、页脚按钮与步骤触发器带 44px 触控类、
  页面无横向溢出

### Requirement: 管理端应用目录卡片应用图标

Hive 管理端「应用管理」`/apps/manage`（`routes/admin/apps-manage-page.tsx`）的每张应用卡头部 MUST 在应用名称前呈现应用图标，经统一组件 `components/blocks/app-icon.tsx` 的 `AppIcon appKey={app.key}` 渲染（装饰性 `aria-hidden`，不阻塞标题文本）；已收录官方图标库母图的 key MUST 渲染 `<img src="{centerOrigin}/icons/{appKey}/{size}.png">`，未收录 key 与加载失败 MUST 回退 lucide 单色字形 tile。卡片 MUST 保留 `CardTitle` 名称、状态徽章、分类与可见范围、描述、能力计数与管理按钮；图标与标题同行时标题 MUST 可收缩换行，390 窄屏 MUST 无横向溢出。页面 MUST NOT 手写仿制图标（自绘 svg/渐变块）。（原「管理端应用目录 `/apps` 卡片应用图标」场景迁至 `/apps/manage`；`/apps` 现为外部应用目录。）

#### Scenario: 12 张卡全部带图标且计数一致

- **WHEN** internal admin 打开 `/apps/manage` 且 API 返回 12 条应用（chat / tokenapi / dive / bugsink / skills / magpie / models / contact / tunnels / domains / webrtc / pay）
- **THEN** 每张 `[data-slot="card"]` 的 `card-header` 内各有一个 `[data-slot="app-icon"]`（总数与卡片数一致 = 12），位于 `card-title` 之前，`aria-hidden="true"`；标题、状态徽章、分类/可见范围、描述、能力计数、管理应用按钮仍显示

#### Scenario: 已收录 key 渲染官方母图，未收录 key 回退字形

- **WHEN** 渲染上述 12 张卡
- **THEN** key 属于 `ICON_LIBRARY_KEYS` 的卡（chat / tokenapi / dive / skills）渲染 `<img>`（`https://center.fde2e.com/icons/{key}/64.png`，不含字形 svg）；未收录 key 的卡（bugsink / magpie / models / contact / tunnels / domains / webrtc / pay）渲染 lucide `<svg>` 且无 `<img>`

#### Scenario: 窄屏不溢出与退化可检出

- **WHEN** 视口 390×844 打开 `/apps/manage`，或以删去 `AppIcon` 的变异源码运行断言
- **THEN** 390 下卡片图标/标题/徽章无横向溢出且 pageErrors 为空；删去 `AppIcon` 后「每张卡都有图标」与「已收录 key 渲染 img」两条断言失败

### Requirement: 标准分页页脚 PaginationFooter

列表分页 SHALL 统一为沉浸式壳层页脚 `PaginationFooter`（导出 `components/blocks/data-pagination.tsx`，底层复用
`PageFooter`，MUST NOT 新建第二套底部条样式）。`PaginationFooter` MUST 仅在 `total > 0` 时渲染并注册页脚；
0 行空态 MUST NOT 渲染页脚、占位或预留底部安全区。桌面（≥md）MUST 单行：左＝范围计数（`aria-live="polite"`）、
右＝可选每页大小官方 `Select` + 官方 `Pagination` 页码窗口（真实 `hrefFor` 链接）+ 上一页/下一页官方 `Button`。

#### Scenario: 0 行不渲染且不注册页脚

- **WHEN** 渲染 `<PaginationFooter total={0} ... />` 于 `PageChromeProvider` 内
- **THEN** DOM 无 `[data-slot="page-footer"]`/`[data-slot="app-footer"]`、无范围计数与上一页/下一页，页面不预留底部安全区

#### Scenario: 桌面单行完整控件与真实链接

- **WHEN** 1440 宽度挂载 `total=100, page=1, pageSize=20` 的 `PaginationFooter`（带 `onPageSizeChange`）
- **THEN** 页脚经 portal 渲染在 `[data-slot="app-footer"]` 内的 `[data-slot="pagination-footer"]`；左侧显示 `第 1–20 条，共 100 条`（`aria-live="polite"`）；右侧含 `aria-label="每页条数"` 的官方 `Select`、`nav[aria-label="分页"]` 内的页码链接（`第 2 页` 为 `<a>`，`href` 为 `hrefFor` 返回值，左键点击调用 `onPageChange` 而非整页跳转）与真实 `disabled` 的上一页/下一页

#### Scenario: 进场沿用 PageFooter 与 reduced-motion

- **WHEN** 挂载 `PaginationFooter` 且系统启用 `prefers-reduced-motion: reduce`
- **THEN** 页脚元素 `[data-slot="page-footer"]` 带 `data-motion="reduced"` 且无 `animate-in`/`slide-in-from-bottom-2` 类；未启用时带 `slide-in-from-bottom-2` 进场类

### Requirement: 窄屏分页页脚紧凑单行

窄屏（<md）`PaginationFooter` MUST 为紧凑单行：保留范围计数（或页数/总数）与上一页/下一页，前后按钮触控尺寸
MUST ≥44px（`max-md:size-11 pointer-coarse:size-11`），每页 `Select` 与数字页码窗口 MUST 隐藏；
页面 MUST NOT 横向溢出、MUST NOT 出现双层 footer。

#### Scenario: 窄屏紧凑单行与 44px 触控

- **WHEN** 390 宽度渲染同一 `PaginationFooter`
- **THEN** 每页 `Select` 包装层与数字页码窗口带 `hidden md:flex`（窄屏隐藏）；上一页/下一页仍可见且带 `max-md:size-11 pointer-coarse:size-11`；范围计数保留；页脚不产生横向溢出且只有一层 `[data-slot="app-footer"]`

### Requirement: 分页页脚的无总数数据契约

数据契约无全局总数（`total` 不表示全局总数或仅 limit/offset）时，调用方 MUST 以 `pageCount`/`hasNext`/`rangeLabel`
映射既有语义，MUST NOT 改后端或编造全局总数；`onPageSizeChange` 缺省时 MUST NOT 渲染每页 `Select`。

#### Scenario: 无全局总数契约保留既有语义

- **WHEN** 订单列表以 `total=本页条数`、`pageCount`、`hasNext`、`rangeLabel` 渲染 `PaginationFooter`（无 `onPageSizeChange`）
- **THEN** 范围文案保留 `第 a–b 条（本页）`；`hasNext=true` 时下一页可用、末页禁用；数字页码窗口与真实链接仍按 `pageCount` 渲染；页脚无每页 `Select`；不伪造全局总数

### Requirement: 分页页脚经壳层渲染与安全区

`PaginationFooter` MUST 经 `PageFooter` 注册进壳层 `<footer data-slot="app-footer">`（`sticky bottom-0` +
`glass-panel` + `h-(--footer-panel-height)`），内容区底部安全区随 `--footer-height` 单源生效；无 Provider 时原位降级。
SaveBar 与分页不共存：同页同时出现按 `PageFooter` 既有注册顺序以「后注册者为准」，本轮不新增仲裁机制。

#### Scenario: 壳层 footer 与底部安全区

- **WHEN** 在 `AppShell` 内挂载 `PaginationFooter`（含 390 视口）并滚动
- **THEN** `<main data-has-footer="true">`、`<footer data-slot="app-footer">` 为 `sticky bottom-0` + `glass-panel` + `h-(--footer-panel-height)`，`PaginationFooter` 位于 `[data-slot="page-footer-slot"]` 且贴底覆盖内容；内容区 `.app-content-safe` 的 `padding-bottom` 为 `--footer-height` + `--content-inset`（`glass.css` 单源）

#### Scenario: SaveBar 与分页同时出现的注册顺序

- **WHEN** 同页同时挂载 `SaveBar` 与 `PaginationFooter`（当前无此页面，仅未来场景）
- **THEN** 按 `PageFooter` 既有注册顺序以后注册者为准，只渲染一个页脚；本轮不新增仲裁机制

### Requirement: DataPagination 页面迁至标准分页页脚

9 个 `DataPagination` 页面 SHALL 改为页面内挂 `PaginationFooter`，MUST NOT 保留内联分页（`ListPageLayout` 的
`footer` 插槽与卡片/页签内 `DataPagination`）；保留 `ListPageLayout` 其余结构与 `isEmpty` 时隐藏；页签未激活面板
随卸载注销页脚。`/domains` 同页两张列表 MUST 同一时刻只挂活动列表的一个 `PaginationFooter`（单层页脚）。

#### Scenario: 9 个 DataPagination 页面无内联分页残留

- **WHEN** 打开 `/tunnels`、`/sms`（记录页签）、`/mailboxes`、`/org-requests`、`/oauth-clients`、`/apps/points`、`/apps/skills` 目录、`/apps/skills?view=activity`、`/domains` 且列表有数据
- **THEN** 分页控件位于 `[data-slot="app-footer"]` 内的 `[data-slot="pagination-footer"]`，页面内容区无 `[data-slot="list-page-footer"]` 与内联分页；切换页签后旧面板卸载，页脚只反映当前活动页签

#### Scenario: 域名工作台同页双列表单层页脚

- **WHEN** `/domains` 同时渲染域名列表与解析记录面板（均有数据）
- **THEN** 同一时刻只存在一个 `[data-slot="app-footer"]` 内的 `PaginationFooter`；指针/焦点进入哪个列表卡片，页脚即切换为该列表的分页（翻页请求携带对应列表的 page/pageSize）

### Requirement: 手写分页页面迁至标准分页页脚

8 处手写分页页面 SHALL 改为 `PaginationFooter`，MUST NOT 保留手写分页按钮组或内联分页条：`/users`、
`/agent-attachments`（管理面与自助面）、`/audit`、`/contact`、`/pay/orders`、`/pay/system`（交易审计）、
`/invite-registrations`。保留各自分页 state/URL 同步/筛选重置逻辑与每页大小选择器；`/agent-attachments`
1 页也显示范围计数、0 行不显示；`/contact` 全高工作区高度 MUST 扣 `--footer-height` 避让页脚；
`/agent-quick-access` 的「返回上一页」非分页，不动。

#### Scenario: 手写分页全部迁移

- **WHEN** 打开 `/users`、`/agent-attachments`（admin 与自助）、`/audit`、`/contact`、`/pay/orders`、`/pay/system`（pay:admin 有交易审计）、`/invite-registrations` 且列表有数据
- **THEN** 页面不再存在手写「上一页/下一页」按钮组或 `第 x / y 页` 内联条；分页控件全部来自 `PaginationFooter` 并进壳层页脚；翻页请求参数、URL 同步与筛选重置行为不变

#### Scenario: AI 员工挂靠 1 页也显示范围计数

- **WHEN** `/agent-attachments` 返回 11 条挂靠（`total=11`，`pageSize=20`）
- **THEN** 壳层页脚显示 `第 1–11 条，共 11 条`，上一页/下一页禁用；返回 0 条时无页脚、无范围计数

### Requirement: 验收报告 before 捕获基线标注

自动生成的 before/after 图文报告（`tools/account-corporate-logo-report.mjs` 与 `tools/screenshot-account-corporate-logo.mjs`）SHALL 如实记录 before 截图实际捕获的 commit，MUST NOT 用当前 base/head 冒充；证据缺失时 MUST 标注 `unknown` 并在报告显式提示。

#### Scenario: before 捕获脚本记录实际 commit

- **WHEN** before 截图捕获脚本运行并传入实际捕获 commit（`argv[5]` 或 `BEFORE_COMMIT`，7~40 位 sha）
- **THEN** 证据目录写入 `before-commit.txt`（该 sha）且 `report.json.beforeCommit` 为同一真实值并附 `beforeCommitSource`；未传时写入 `unknown`，不猜测当前 base/head

#### Scenario: 报告生成器读取并标注实际 before commit

- **WHEN** 运行 `account-corporate-logo-report.mjs` 且证据目录含 `before-commit.txt` 或 `report.json.beforeCommit`
- **THEN** `report.json.beforeCommit` 与 `report.html` 的 before 列/摘要均标注该实际 commit（历史证据为 `5aa6d068`），不再标注当前 `origin/main` base；`UNCOVERED=0` 覆盖计算不回归

#### Scenario: 缺失 before commit 不冒充当前 base

- **WHEN** 证据目录既无 `before-commit.txt` 也无合法 `report.json.beforeCommit`
- **THEN** `report.json.beforeCommit` 为 `unknown`，`report.html` 标注 before 捕获 commit 为 unknown 并显示显式提示卡片；不得把当前 `origin/main` base 写入 before 基线列

### Requirement: 页面级筛选 Tabs 标准件（PageTabs）

页面级筛选/视图切换的 Tabs MUST 使用标准件 `PageTabs` / `PageTabsList`（`components/blocks/page-tabs.tsx`），内部只用官方 `Tabs`/`TabsList`/`TabsTrigger`。横向滚动 MUST 由外层 `[data-slot="page-tabs-scroll"]`（`overflow-x-auto`）承担；`TabsList` 自身 MUST NOT 设 overflow（line 下划线须静止可见）。`page-tabs.tsx` 之外 MUST NOT 覆盖 `TabsList`/`TabsTrigger` 的 `h-auto`/`flex-wrap`/`max-md:h-*`/`max-md:min-h-*`/`min-h-*`（lint `agent-ui/no-tabs-geometry-override`）。业务页面级 Tabs（`/apps` 分类、应用中心、组织子页/详情、申请审核、接入向导、工作邮箱、交易子导航/帮助、短信频道与详情）MUST 使用该标准件。

#### Scenario: 移动端页签不折行、不压缩、不溢出底槽

- **WHEN** 在 390 视口渲染 `/apps` 分类筛选（或任一使用 `PageTabs` 的页面级 Tabs）
- **THEN** `TabsList` 计算高度为 48px、class 含 `max-md:h-12`、不含 `h-auto`/`flex-wrap`；外层 `[data-slot="page-tabs-scroll"]` 容器 `overflow-x-auto` 可横向滚动；每个触发器计算高度为 47px（≥44 触控）且不溢出列表底边；点击页签触发 `onValueChange`（纯深链页签触发路由跳转）

#### Scenario: 桌面端保持官方高度

- **WHEN** 在 1440 视口渲染 `/apps` 分类筛选
- **THEN** `TabsList` 计算高度为 32px、触发器为 31px；横向无页面溢出；分类切换后卡片按分类过滤、切回「全部」恢复

#### Scenario: line variant 激活下划线静止可见

- **WHEN** 在 1440 与 390 视口打开 `/pay`（或任一 `variant="line"` 的 `PageTabs`）并采样激活触发器 `::after`
- **THEN** 激活下划线（`bottom:-5px`、高 2px）位于外层滚动容器 `[data-slot="page-tabs-scroll"]` 的可视范围内（`pb-2` 容纳，未靠滚动）；`TabsList` 自身 `overflow` 为 `visible`（clientHeight 31/47、scrollHeight 35/51）且 `scrollTop=0`；外层滚动容器无纵向滚动（`scrollHeight ≤ clientHeight`）；390 视口外层可横向滚动（`scrollWidth > clientWidth`）

#### Scenario: 触屏 coarse 下 1024 宽度也满足 44px

- **WHEN** 视口为 1024 且 `pointer: coarse` 命中
- **THEN** `PageTabs` 列表 `pointer-coarse:h-12`（48px）、触发器 `pointer-coarse:h-11`（44px ≥44）；该标准件内的 `pointer-coarse:h-11` 是 lint 规则允许项

#### Scenario: 标准件之外禁止几何覆盖

- **WHEN** 业务文件在 `page-tabs.tsx` 之外对 `TabsList`/`TabsTrigger` 写 `h-auto`/`flex-wrap`/`max-md:h-*`/`max-md:min-h-*`/`min-h-*`
- **THEN** `agent-ui/no-tabs-geometry-override` 报 error（`pnpm lint --deny-warnings` 失败），引导改用 `PageTabs`；确需例外时必须写 `oxlint-disable-next-line agent-ui/no-tabs-geometry-override -- 原因`

### Requirement: 侧栏标准应用图标（AppIcon inline）

hive 侧栏「应用」组对应真实应用的条目与系统组 `/tokens` MUST 在 `nav-items.ts` 用 `appKey` 声明（与 lucide `icon` 互斥），侧栏与命令面板 MUST 用 `<AppIcon appKey inline className="size-4" />` 渲染标准应用图标；非应用组条目与 `/apps` 目录入口沿用 lucide `icon`。lint `agent-ui/require-app-nav-icon` 门禁：`appKey` 与 `icon` 不得并存，「应用」组已知应用路径缺 `appKey` 即 error。

#### Scenario: 应用组条目渲染标准应用图标

- **WHEN** 以 admin 打开 hive 侧栏
- **THEN** 「应用中心」「错误监控」「技能库」「Chat 应用」「Magpie 服务」「API 令牌」「交易」等条目内为 `[data-slot="app-icon"]`（16×16、`size-4`、无 `rounded-*`/`glass-control`），有母图 key 渲染 `{centerOrigin}/icons/{key}/32.png`，无母图 key 渲染 `size-full` lucide 字形；「员工列表」等非应用组条目仍为 lucide 图标（无 `app-icon`）；「应用目录」入口仍为 lucide 网格

#### Scenario: 命令面板同源渲染标准应用图标

- **WHEN** 以 hive admin 打开命令面板
- **THEN** 应用组带 `appKey` 的条目（如 Chat 应用 / 错误监控 / 交易 / Token API）内为 `[data-slot="app-icon"]`（`size-4`、无 `rounded-*`/`glass-control`）；「员工列表」等非应用组条目仍为 lucide `svg`、无 `app-icon`

#### Scenario: nav-items 约束

- **WHEN** `nav-items.ts` 的条目同时写 `appKey` 与 `icon`，或「应用」组已知应用路径（如 `/pay`）缺 `appKey`
- **THEN** `agent-ui/require-app-nav-icon` 报 error

### Requirement: 应用图标 lint 门禁（no-app-icon-crop）

应用图标 MUST NOT 叠 CSS 圆角裁剪：`agent-ui/no-app-icon-crop` MUST 对以下三种情况报 error —— `<AppIcon>` 的 className（含 const/条件/模板/数组/对象/cn/clsx 等表达式解析）出现 `rounded-*`/`overflow-hidden`/`object-cover`；`components/blocks/app-icon.tsx` 之外的裸 `<img>` 使用 `/icons/`、`appIconUrl`、`iconSource`、`iconLibrarySource` 或经变量/模板间接传入的来源；`AppIcon` 之外手写 `data-slot="app-icon"` 的图标 tile。规则与其余 `agent-ui/*` 同门槛（error，`--deny-warnings` 全仓 0 诊断；disable 必须带 `-- 原因`）。

#### Scenario: 坏样例被拦截、好样例放行

- **WHEN** 用 `scripts/lint-agent-ui-rules.test.mjs` 对坏样例（`<AppIcon className="size-8 rounded-xl" />`、`<img src="/icons/x.png">`、手写 `data-slot="app-icon"`，以及 `const source = iconSource(...)` 后 `<img src={source}>`、`const conditional = cls ? "rounded-xl" : ""` 后 `<AppIcon className={conditional}>`、含插值模板/数组/对象 `clsx`）与好样例（`AppIcon` 标准用法、`app-icon.tsx` 自身、`page-tabs.tsx`、`nav-items.ts` 合规条目）运行 oxlint
- **THEN** 坏样例逐条报 `agent-ui/no-app-icon-crop` / `no-tabs-geometry-override` / `require-app-nav-icon` error 且退出码非 0；好样例 0 error、退出码 0；仓库根 `pnpm lint --deny-warnings` 0 warnings / 0 errors

### Requirement: `/apps` 外部应用链接目录

Hive 管理端「应用目录」`/apps`（`routes/admin/apps-catalog-page.tsx`，AdminOnly）SHALL 只提供外部产品站点的跳转链接，MUST NOT 列出任何内部 Hive 子应用，也 MUST NOT 出现「管理应用」按钮或 AppManageDialog。数据 MUST 来自本地单源 `apps/web/src/lib/app-directory.ts`，不请求 `/api/admin/apps`。卡片 MUST 经标准件 `components/blocks/external-app-link.tsx` 渲染；外链 MUST 为 `https://` 绝对地址、`target="_blank"`、`rel` 含 `noopener`；390 窄屏无横向溢出。

#### Scenario: 5 张外部应用卡只提供外链跳转

- **WHEN** internal admin 打开 `/apps`
- **THEN** 只出现 5 张 `[data-slot="card"]`（chat / tokenapi / center / omni / skills），每张卡有 `[data-slot="app-icon"]`（位于 `card-title` 前、`aria-hidden="true"`）与分类中文标签（产品应用/集成服务/中心）、描述；主按钮为 `<a>`，其 `href` 分别为 `https://chat.fde2e.com/`、`https://token-api.fde2e.com/`、`https://center.fde2e.com/`、`https://omni.fde2e.com/`、`https://skills.fde2e.com/`，`target="_blank"`、`rel="noopener noreferrer"`，触控类 `max-md:h-11 pointer-coarse:h-11`；不出现「管理应用」按钮或「管理应用」文本；页面对 `/api/admin/apps` 零请求

#### Scenario: 不展示任何内部 Hive 子应用

- **WHEN** internal admin 打开 `/apps`
- **THEN** 卡片 `data-app-key` 集合恰为 `["center","chat","omni","skills","tokenapi"]`，不含 `bugsinK`/`skills-hive`/`magpie`/`models`/`contact`/`pay`/`tunnels`/`domains`/`webrtc`/`dive`/`chat-config`/`tokens`/`mail`/`hive` 任一 key，页面文本不出现 Bugsink、Magpie 服务、模型管理、联系线索、交易、隧道、域名、WebRTC、Dive 远程配置、工作邮箱等内部应用名

#### Scenario: 自定义 origin env 覆盖与非法 origin 不产生死链

- **WHEN** 设置 `VITE_CHAT_ORIGIN` / `VITE_TOKENAPI_ORIGIN` / `VITE_CENTER_ORIGIN` / `VITE_OMNI_ORIGIN` / `VITE_SKILLS_ORIGIN` 为 `https://alpha-*.fde2e.com`，或把某 origin 污染为 `https://hive.fde2e.com` / `http://skills.fde2e.com` / 相对路径
- **THEN** 合法 https 覆盖后对应卡片「打开」`href` 为覆盖后的 https 地址（去尾斜杠 + `/`）；内部域/非 https/相对路径的卡片不渲染（卡数减少），不出现死链

### Requirement: 外部应用注册表单源

`apps/web/src/lib/app-directory.ts` SHALL 为外部应用目录的唯一事实源：只收录外部产品站点 `chat`（`https://chat.fde2e.com`）、`tokenapi`（`https://token-api.fde2e.com`）、`center`（`https://center.fde2e.com`）、`omni`（`https://omni.fde2e.com`）、`skills`（`https://skills.fde2e.com`），每项含 `key`/`name`/`description`/`category`/`origin`/`externalUrl()`。chat 复用 `chatOrigin()`、center 复用 `centerOrigin()`，其余读 `VITE_<KEY>_ORIGIN`；`externalUrl()` 只返回 `https://` 外部绝对地址。

#### Scenario: 外链只接受 https 外部绝对地址

- **WHEN** 调用 `externalUrl()` / `safeExternalHref()`
- **THEN** 5 个外部站点默认返回 `https://` 绝对地址（含尾斜杠）；`http://`、`javascript:`、相对路径 `//`、`https://hive.fde2e.com`、`https://account.fde2e.com`、含凭据 URL 与非 URL 一律返回 `null`；`INTERNAL_HIVE_APP_KEYS` 任一 key 不在注册表中

### Requirement: 外部应用外链标准件与 lint 要求

外部应用目录卡片的外链 MUST 经标准件 `components/blocks/external-app-link.tsx`（`ExternalAppLink` / `AppDirectoryCard`）渲染：官方 Button + `nativeButton={false}` → `<a target="_blank" rel="noopener noreferrer">` + 44px 触控；业务页面 MUST NOT 裸写 `<a target="_blank">`。本需求要求两条 lint 规则（实现由主代理在合并 feat-hive-app-icon-tabs-standard 后补入 `tools/lint/agent-ui-plugin.mjs` + `vite.config.ts`，同其余 `agent-ui/*` 为 error、`--deny-warnings` 0 诊断）。

#### Scenario: 标准件渲染外链属性

- **WHEN** 渲染 `<ExternalAppLink href="https://chat.fde2e.com/" />` 或 `<AppDirectoryCard />`
- **THEN** 外链 `<a>` 带 `target="_blank"`、`rel="noopener noreferrer"`、`aria-label` 可访问名与 `max-md:h-11 pointer-coarse:h-11` 触控类；`href` 为 `null` 时不渲染链接

#### Scenario: agent-ui/require-external-app-links 规则

- **WHEN** `app-directory.ts` 的任一 `origin` 不是 `https://` 外部绝对地址（如 `hive.fde2e.com`、`account.fde2e.com`、相对路径），或 `apps-catalog-page.tsx` 引用 `adminApps` / `AppManageDialog` / 「管理应用」
- **THEN** 补入后 `agent-ui/require-external-app-links` 报 error（`pnpm lint --deny-warnings` 失败）

#### Scenario: agent-ui/external-link-rel 规则

- **WHEN** 页面文件裸写 `<a target="_blank">` 外链而 `rel` 不含 `noopener`（或未经 `AppDirectoryCard` / `ExternalAppLink` 渲染）
- **THEN** 补入后 `agent-ui/external-link-rel` 报 error（`pnpm lint --deny-warnings` 失败）

### Requirement: 应用管理（`/apps/manage`）

原 `/apps` 的应用管理能力 SHALL 迁至独立路由 `/apps/manage`（`routes/admin/apps-manage-page.tsx`，`AdminAppsManagePage`，路由 `AdminOnly`，页面标题「应用管理」）。页面 MUST 保留原 `/apps` 管理能力与五态：12 个内部/外部应用列表、发布状态切换、灰度名单、应用授权、分类筛选、加载/空/错误/权限不足/成功 Toast。`/apps/manage` 的侧栏导航条目与 `ROUTE_META["/apps/manage"]` 由主代理合并 lane1 后补。

#### Scenario: 管理员从 `/apps/manage` 管理应用

- **WHEN** internal admin 打开 `/apps/manage`，或直接访问旧书签 `/apps`
- **THEN** `/apps/manage` 显示「应用管理」标题、12 张应用卡（图标 + 状态徽章 + 分类/可见范围 + 能力/名单/授权计数 + 「管理应用」按钮）与中文分类页签（全部/产品应用/集成服务/业务模块/接入应用）；点击「管理应用」打开 split 三段对话框（发布状态单选/停止服务二次确认/尝鲜名单/应用授权/回收授权），状态切换与名单/授权写入仍走原 `/api/admin/apps*` 契约；`/apps` 落外部应用目录

#### Scenario: 管理操作与错误态

- **WHEN** 管理员把应用切到停止服务未勾选确认、添加/移除尝鲜名单、授予/回收授权或 409 重复开通，或 `GET /api/admin/apps` 失败
- **THEN** 停服确认未勾选时提交禁用；名单/授权仍发原 PATCH/POST/DELETE 请求体并刷新列表；409 展示可读原因；加载失败显示「应用管理暂时无法加载」+ 可重试按钮；非 admin 访问 `/apps` 或 `/apps/manage` 由 `AdminOnly` 兜底权限不足态

### Requirement: 云资源控制台页（/cloud）

控制台 `/cloud` SHALL 呈现「云资源」作业台：
页面通过 `can("cloud:read")` 能力门（admin 直通；缺能力显示权限不足态且不请求接口），顶部展示 provider
与扫描范围（`scannedRegions`）、手动刷新动作（触发 `refresh=1`）、跨地域错误汇总（`errors[]` 以稳定码
+ 可读文案呈现，不出现上游原文）。主区为实例表，行内动作以 `can("cloud:operate")` 为能力门。
页面 MUST 使用 shadcn 官方件与 solid-glass 令牌、MUST 覆盖加载/空/错误/权限不足/成功五态、MUST 移动端卡片化。

#### Scenario: 未配置显示配置指引

- GIVEN `GET /api/cloud/providers` 返回 `configured:false`
- WHEN 管理员打开 `/cloud`
- THEN 页面展示配置指引（指出服务端环境变量 `UCLOUD_ACCESS_KEY_ID`/`UCLOUD_ACCESS_KEY_SECRET`），
  不请求 `/api/cloud/instances`，无 500/死链

#### Scenario: 部分地域失败可见

- GIVEN `GET /api/cloud/instances` 返回非空 `errors[]`
- WHEN 渲染页面
- THEN 已成功地域的实例正常展示，顶部错误汇总列出失败地域与稳定码对应的人话（不出现上游原文），不阻塞表格与动作

#### Scenario: 缺能力权限不足态

- GIVEN 非 admin internal 账号缺少 `cloud:read`
- WHEN 直接访问 `/cloud`
- THEN 页面显示缺 `cloud:read` 的权限不足态且不请求云资源接口

### Requirement: 云资源实例表与生命周期确认对话框

实例表 SHALL 展示名称/ID、类型标签（`轻量云主机` / `云主机`）、地域/可用区、状态徽标（`running`/`stopped`/
`starting`/`stopping`/`unknown` 五态映射）、规格（vCPU/内存/磁盘/磁盘类型）与 IP（私网/公网，空值显示「—」）。
生命周期动作 MUST 先弹出确认对话框（文案点明实例名称/地域/动作影响；`stop` 与 `reboot` 为高风险提示），
确认后以 `confirm:true` 提交；成功 toast + 刷新列表，失败展示可读错误（含 502 固定文案与 503 配置指引），
MUST NOT 展示上游 `Message`。

#### Scenario: 动作需确认

- GIVEN 管理员对一台 Running 的轻量云主机点击「停止」
- WHEN 打开确认对话框并确认
- THEN 请求体 `confirm:true` 且 `action:"stop"`；成功后列表刷新；取消对话框不发请求

#### Scenario: 动作失败可读错误

- GIVEN 动作端点返回 502 `E_CLOUD_PROVIDER`
- WHEN 确认对话框提交后失败
- THEN 页面展示固定可读错误与重试入口，不展示上游原文或密钥；列表保持原状态
