# console-ux Specification (delta: feat-token-in-url-auth)

## MODIFIED Requirements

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
- **THEN** 页面标题与分组面包屑不被 Tab 命中（不是 button/link），顶栏可聚焦项仍只为侧栏开关、作用域切换器、命令面板、通知、主题与账户菜单（以及 URL 令牌身份时的标识非交互文本）
