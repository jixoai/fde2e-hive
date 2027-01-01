# console-ux Specification (delta: feat-hive-mobile-header-autohide)

## MODIFIED Requirements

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

### Requirement: Steps 组件 Sheet 内嵌形态

`Steps` 组件 SHALL 支持可选 `variant?: "default" | "sheet" | "dialog"`（默认 `"default"`），
`variant="sheet"` 供 Sheet 内嵌向导复用、`variant="dialog"` 供 Dialog 内嵌向导复用，均不改变默认页面形态的既有行为与 API。
`dialog` 形态 MUST 保持同一套 `ol`/`li`、`aria-current="step"`、`data-status`、已完成步回跳与焦点归还语义；
步骤条 MUST 为紧凑纵向排列，根布局 MUST 为 `min-h-0 flex-1 flex-col`，内容区 MUST 自带
`min-h-0 flex-1 overflow-y-auto` 纵向滚动，页脚 MUST 仅 `shrink-0`（头部/页脚内距与边框由调用方 Dialog 承接）。
窄屏（<md）内嵌形态 MUST 无横向溢出且步骤触发器与页脚按钮触控高度 ≥44px。
`default` 页面形态的 `footer` prop 仍 MUST 可用（未传则 Steps 不渲染页脚）；`/capabilities` 页面级步骤主操作
SHALL 改由壳层 `PageFooter` 承载（见「页脚操作区与首批接入」），`Steps` 组件默认形态与 Sheet/Dialog 内嵌形态不变。

#### Scenario: 默认页面形态不回归

- **WHEN** 渲染 Steps 且未提供 `variant`（默认 `"default"`）
- **THEN** 根布局、内容区与页脚（传 `footer` 时 `flex-col-reverse + 边框 + sm:flex-row`；不传则不渲染页脚）与此前一致，`Steps` 默认形态外观不变；`/capabilities` 的步骤主操作由壳层页脚承载（`/capabilities` 断言见「页脚操作区与首批接入」）

#### Scenario: Sheet 内嵌形态复用同一语义

- **WHEN** 创建隧道 Sheet 以 `Steps variant="sheet"` 渲染 3 步向导
- **THEN** 步骤条纵向紧凑排列、当前步 `aria-current="step"`、已完成步按钮可回跳、内容区独立滚动（`pb-6`）、页脚按钮在 Sheet 底部且不撑出横向滚动

#### Scenario: Dialog 内嵌形态复用同一语义

- **WHEN** 注册 OIDC 应用对话框以 `Steps variant="dialog"` 渲染两步向导
- **THEN** `data-variant="dialog"`，步骤条纵向紧凑、当前步 `aria-current="step"`、已完成步按钮可回跳、内容区独立滚动且 `pb-4`、页脚只占 `shrink-0` 且工作按钮在对话框底部不撑出横向滚动

## ADDED Requirements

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
