# console-ux Specification (delta: feat-accounts-consent-ux)

## MODIFIED Requirements

### Requirement: 品牌元信息

控制台 MUST 提供品牌 favicon 与主题色：`favicon.svg`（与 BrandMark 同构、单色可辨识）、
亮/暗两套 `theme-color`（与页面底色同源）。页面加载 MUST NOT 产生 favicon 404。浏览器标签图标
MUST 按入口切换：accounts 入口（account.fde2e.com）的 `link[rel=icon]` MUST 指向
`/account-icon/icon-32.png` 并挂 `link[rel=apple-touch-icon]` 指向 `/account-icon/apple-touch-icon.png`；
hive 入口（hive.fde2e.com）MUST 指向 `/favicon.svg` 且 MUST NOT 保留 `apple-touch-icon`。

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

## ADDED Requirements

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

accounts 入口（account.fde2e.com）的登录页、首页、守卫壳与账户壳品牌头 MUST 通过
`AccountBrandMark` 展示账号站点图标：`<img src="/account-icon/icon-256.png">`，并以
`srcset` 引用 `icon-64.png`（32px 逻辑 2x 档）与 `icon-256.png`；资产落在
`apps/web/public/account-icon/`（`icon-256.png` 主标、`icon-64.png`、`icon-32.png`、
`apple-touch-icon.png`）。资产缺失或加载失败 MUST 回退 `BrandMark`（lucide ShapesIcon
tile），不出现破图。hive 入口（hive.fde2e.com）MUST 继续使用 `BrandMark` 且 MUST NOT 渲染
`AccountBrandMark` 或请求 `/account-icon/*`。文档标题保持 accounts＝「FDE2E 账号」、
hive＝「Hive 管理端」。

#### Scenario: AccountBrandMark 渲染与回退

- **WHEN** 渲染 `AccountBrandMark` 且图片请求失败触发 `error`
- **THEN** 组件卸载 `img` 并渲染 `BrandMark`（含 `svg`），`alt` 可由调用方传（默认装饰性空串）

#### Scenario: accounts 登录与首页品牌

- **WHEN** 打开 accounts `/login` 或登录后首页
- **THEN** 登录页头部与首页品牌行显示账号站点图标（尺寸约 32–36px，含 64/256 两档 srcset），不再显示 lucide ShapesIcon 通用品牌

#### Scenario: hive 入口不加载账号站点图标

- **WHEN** 打开 hive 入口任一外部壳层页面（Hive 登录页、守卫页或管理台侧栏）
- **THEN** 品牌为 `BrandMark`（`data-slot=brand-mark`），页面不出现 `img[data-slot=account-brand-mark]`，不请求 `/account-icon/*`

### Requirement: 第三方授权同意页企业级版式

`/oauth/authorize/consent` MUST 以企业级同意页呈现：应用图标（`clientId` 映射官方图标库
`chat-web → chat`，未收录 client 回退 lucide `AppWindowIcon` 字形 tile）、应用名与回跳域名、
当前账号行（头像首字母/名字/主邮箱/「当前账号」）、带图标的权限项、吸底「拒绝（outline）/
允许（主按钮）」动作区（移动端满宽 44px）与安全脚注；文案 MUST 为消费级白话，MUST NOT 出现
`clientId`、OIDC、scope、授权范围等内部术语，也 MUST NOT 以「客户端 <clientId>」作主标签。

#### Scenario: 应用图标与回跳域名

- **WHEN** 已登录用户以 `request=<id>` 打开 chat-web 的授权同意页
- **THEN** 卡片头部显示应用名「FDE2E Chat」、回跳域名 `chat.fde2e.com`，应用图标为 `https://center.fde2e.com/icons/chat/128.png`（`AppIcon` 母图），不出现 `chat-web` 或「客户端」字样

#### Scenario: 未知客户端回退字形

- **WHEN** 授权请求的 `clientId` 不在图标库映射（如 `echo-web`）
- **THEN** 应用图标渲染 lucide 字形 tile（`data-slot=app-icon` 内为 `svg` 无 `img`），应用名与回跳域名仍显示

#### Scenario: 允许与拒绝动作

- **WHEN** 用户点击「允许」或「拒绝」
- **THEN** 分别 `POST /api/oauth/consent/<id>` `{decision:approve|deny}` 并整页跳转服务端返回的 `redirectUrl`（拒绝带 `error=access_denied`），同时显示 `role=status` 回执「已允许/已拒绝，正在返回…」与手动继续链接；失败时就地 `Alert` 可读错误、不跳转、按钮恢复可用

#### Scenario: 已允许过提示

- **WHEN** `GET /api/oauth/consent/<id>` 返回 `alreadyApproved=true`
- **THEN** 页面显示「你之前已允许过该应用」提示（本次仍需确认），「允许」按钮仍可用

#### Scenario: 五态覆盖

- **WHEN** 同意页处于加载中、读取失败（5xx）、请求无效（缺 `request` 或 4xx 终态）、已允许过、已提交成功
- **THEN** 分别呈现同形骨架（`aria-busy`、动作区禁用）、`ErrorState` 可重试（重试后恢复内容）、「授权请求无效」错误态 + 返回我的账号、已允许过提示、成功回执
