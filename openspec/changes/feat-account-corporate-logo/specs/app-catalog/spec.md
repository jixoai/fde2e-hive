# app-catalog Specification (delta: feat-account-corporate-logo)

## MODIFIED Requirements

### Requirement: 应用图标展示与回退

accounts 用户端「我的应用」与首页快捷卡 MUST 为每个应用渲染图标 tile（40px）：图标源为官方图标库名称路由
`{centerOrigin}/icons/{appKey}/{size}.png`（`VITE_CENTER_ORIGIN` 可覆盖，默认 `https://center.fde2e.com`，
按 tile 逻辑尺寸选 2× 档，取 64/128 档）；图标加载失败或该 key 未在图标库收录时 MUST 回退为 lucide 单色字形
tile（不出现破图占位、不阻塞卡片渲染）。图标为装饰（`aria-hidden`），应用名称仍以文本呈现；
卡片 MUST NOT 以图标请求失败显示错误态或阻塞「打开」入口。有母图路径的 `AppIcon` MUST NOT 对预成型图标
再叠加 `rounded-*`/`overflow-hidden` 裁剪：外层容器在展示图片时无 `rounded-*` 与 `overflow-hidden`，
`img` 无 `rounded-*`（`object-contain` + `size-full`），形状交给资产自身透明角；只有字形回退 tile 保留
`rounded-xl` 与 `--glass-control` 底。

#### Scenario: 有母图应用渲染图标库图

- **WHEN** 外部客户打开 accounts「我的应用」，服务端返回 `chat`、`dive`、`tokenapi`
- **THEN** 对应卡片图标 tile 内为 `<img src="https://center.fde2e.com/icons/chat/64.png">`（dive/tokenapi 同构），
  图片 `aria-hidden`，卡片名称为可读文本

#### Scenario: 加载失败或无母图时回退字形

- **WHEN** `<img>` 触发 `error` 事件，或应用 key 不在图标库（如 `bugsink`、`magpie`、未知 key）
- **THEN** 同一 tile 内改渲染对应 lucide 字形（无图 key 用映射字形；未映射 key 用默认字形），
  字形 tile 保留圆角与玻璃底，不显示破图

#### Scenario: 图标库环境变量可覆盖

- **WHEN** 构建时设置 `VITE_CENTER_ORIGIN=https://alpha-center.fde2e.com`
- **THEN** `appIconUrl` 返回 `https://alpha-center.fde2e.com/icons/{key}/{size}.png`（去除重复尾斜杠）

#### Scenario: 有母图路径不二次圆角裁剪

- **WHEN** 渲染有母图的 `AppIcon`（如 `appKey="chat"`）并检查 DOM
- **THEN** 从 `img` 到直接图标壳层 `[data-slot="app-icon"]` 之间无 `overflow-hidden` 容器（`Card` 等页面布局容器不计）；`[data-slot="app-icon"]` 的 class 不含 `rounded-*` 与 `overflow-hidden`，内部 `img` 的 class 不含 `rounded-*` 且 `border-radius` 计算值为 `0px`

#### Scenario: 全出血方形上传母图按原图呈现

- **WHEN** 图标库某 key 的上传母图为全出血方形（四角 alpha=255，如 `tokenapi` 的 `center.fde2e.com/icons/tokenapi/*.png`）
- **THEN** `AppIcon` 仍按原图完整渲染（`object-contain`、不叠 `rounded-*`/`overflow-hidden`），不为其新增圆角或超椭圆遮罩；上传契约「正方形 8-bit PNG、512..1536」不变——是否自带超椭圆轮廓由上传者决定，UI 不再二次造型

### Requirement: account 登录页与用户端首页使用 account 图标

account 站点 SHALL 在登录/注册/找回页品牌位与用户端首页品牌位使用 account 图标（`apps/web/public/account-icon/`
下 `icon-256.png`、`icon-64.png`、`icon-32.png`、`apple-touch-icon.png`）；资产 MUST 为 FDE2E 企业 LOGO
（v2 方括号标，路径逐字复用 `design/pages/brand.html` `#lg2-mark`）的 macOS squircle 瓦片（墨底
`#040D19`、白标、品牌青 `#2FE8D9` 角件，透明角）；登录页 `.auth-top`
品牌位 MUST 展示图标与「FDE2E」字标（装饰 `aria-hidden`，不替代标题文本）；用户端首页 hero/侧栏品牌位 MUST 展示同一图标；`index.html`
MUST 提供 account 图标 `<link rel="icon" type="image/png" sizes="32x32">` 与 `<link rel="apple-touch-icon">`（与既有 `favicon.svg` 可并存）。
图标展示 MUST NOT 再叠加圆角裁剪（见 console-ux「账号站点图标（AccountBrandMark）」）。

#### Scenario: 登录页品牌位

- **WHEN** 打开 `account.fde2e.com/login`（亮/暗两套主题）
- **THEN** `auth-top` 显示 account 图标（`/account-icon/icon-64.png` 或 256 档，无圆角裁剪）与「FDE2E」字标，无破图、无 404

#### Scenario: 首页品牌位

- **WHEN** 登录后打开 account 用户端首页
- **THEN** hero 或侧栏品牌位显示 account 图标，与登录页同一资产；无 404

#### Scenario: favicon 与 touch 图标

- **WHEN** 加载 account 站点任意页面
- **THEN** `/account-icon/icon-32.png` 与 `/account-icon/apple-touch-icon.png`（180×180、满幅不透明无烘焙圆角）200；不新增 404

#### Scenario: account 品牌图标为企业 LOGO 超椭圆

- **WHEN** 检查 account 入口图标资产与页面渲染
- **THEN** 图标为超椭圆（透明角、连续曲率）而非圆角矩形；页面上的 `AccountBrandMark` 不叠 `rounded-*`/`overflow-hidden`，由资产形状承担圆角
