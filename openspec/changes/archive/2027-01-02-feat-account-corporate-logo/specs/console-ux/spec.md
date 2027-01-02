# console-ux Specification (delta: feat-account-corporate-logo)

## MODIFIED Requirements

### Requirement: 品牌元信息

控制台 MUST 提供品牌 favicon 与主题色：`favicon.svg`（与 BrandMark 同构、单色可辨识）、
亮/暗两套 `theme-color`（与页面底色同源）。页面加载 MUST NOT 产生 favicon 404。浏览器标签图标
MUST 按入口切换：accounts 入口（account.fde2e.com）的 `link[rel=icon]` MUST 指向
`/account-icon/icon-32.png` 并挂 `link[rel=apple-touch-icon]` 指向 `/account-icon/apple-touch-icon.png`；
hive 入口（hive.fde2e.com）MUST 指向 `/favicon.svg` 且 MUST NOT 保留 `apple-touch-icon`。
accounts 入口图标资产 MUST 为 FDE2E 企业 LOGO（v2 方括号标：墨底 `#040D19`、白标、品牌青
`#2FE8D9` 角件）的 macOS squircle 瓦片（透明角）；`apple-touch-icon.png` MUST 为满幅不透明方形
（不带烘焙圆角，由 iOS 自行蒙版）。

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

### Requirement: 账号站点图标（AccountBrandMark）

accounts 入口（account.fde2e.com）的登录页、首页、守卫壳与账户壳品牌头 MUST 通过
`AccountBrandMark` 展示账号站点图标：`<img src="/account-icon/icon-256.png">`，并以
`srcset` 引用 `icon-64.png`（32px 逻辑 2x 档）与 `icon-256.png`；资产落在
`apps/web/public/account-icon/`（`icon-256.png` 主标、`icon-64.png`、`icon-32.png`、
`apple-touch-icon.png`）。资产 MUST 为 FDE2E 企业 LOGO 的预成型超椭圆瓦片，`img` MUST NOT
叠加 `rounded-*` 或 `overflow-hidden` 二次裁剪（`object-contain` + 显式宽高，形状由资产自身透明角决定）。
资产缺失或加载失败 MUST 回退 `BrandMark`（lucide ShapesIcon tile，保留自身 tile 圆角），不出现破图。
hive 入口（hive.fde2e.com）MUST 继续使用 `BrandMark` 且 MUST NOT 渲染 `AccountBrandMark` 或请求
`/account-icon/*`。文档标题保持 accounts＝「FDE2E 账号」、hive＝「Hive 管理端」。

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

### Requirement: 第三方授权同意页企业级版式

`/oauth/authorize/consent` MUST 以企业级同意页呈现：应用图标（`clientId` 映射官方图标库
`chat-web → chat`，未收录 client 回退 lucide `AppWindowIcon` 字形 tile）、应用名与回跳域名、
当前账号行（头像首字母/名字/主邮箱/「当前账号」）、带图标的权限项、吸底「拒绝（outline）/
允许（主按钮）」动作区（移动端满宽 44px）与安全脚注；文案 MUST 为消费级白话，MUST NOT 出现
`clientId`、OIDC、scope、授权范围等内部术语，也 MUST NOT 以「客户端 <clientId>」作主标签。
应用图标为预成型超椭圆/圆形瓦片时 MUST NOT 再叠加 `rounded-*` 或 `overflow-hidden` 裁剪
（有图路径外层无圆角裁剪、`img` 无 `rounded-*`）；仅无母图/加载失败的字形 tile 保留自身圆角。

#### Scenario: 应用图标与回跳域名

- **WHEN** 已登录用户以 `request=<id>` 打开 chat-web 的授权同意页
- **THEN** 卡片头部显示应用名「FDE2E Chat」、回跳域名 `chat.fde2e.com`，应用图标为 `https://center.fde2e.com/icons/chat/128.png`（`AppIcon` 母图），不出现 `chat-web` 或「客户端」字样

#### Scenario: 未知客户端回退字形

- **WHEN** 授权请求的 `clientId` 不在图标库映射（如 `echo-web`）
- **THEN** 应用图标渲染 lucide 字形 tile（`data-slot=app-icon` 内为 `svg` 无 `img`，tile 保留 `rounded-xl` 与底色），应用名与回跳域名仍显示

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
