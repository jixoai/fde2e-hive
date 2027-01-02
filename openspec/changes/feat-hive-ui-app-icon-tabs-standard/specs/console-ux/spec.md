# console-ux Specification (delta: feat-hive-ui-app-icon-tabs-standard)

## ADDED Requirements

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

## MODIFIED Requirements

### Requirement: 第三方授权同意页企业级版式

`/oauth/authorize/consent` MUST 以企业级同意页呈现：应用图标（`clientId` 映射官方图标库
`chat-web → chat`，未收录 client 回退 lucide `AppWindowIcon` 字形 tile）、应用名与回跳域名、
当前账号行（头像首字母/名字/主邮箱/「当前账号」）、带图标的权限项、吸底「拒绝（outline）/
允许（主按钮）」动作区（移动端满宽 44px）与安全脚注；文案 MUST 为消费级白话，MUST NOT 出现
`clientId`、OIDC、scope、授权范围等内部术语，也 MUST NOT 以「客户端 <clientId>」作主标签。
应用图标为预成型超椭圆/圆形瓦片时 MUST NOT 再叠加 `rounded-*` 或 `overflow-hidden` 裁剪
（有图路径外层无圆角裁剪、`img` 无 `rounded-*`）；无母图/加载失败的字形兜底 MUST 只渲染裸 lucide 字形（无 `rounded-*`、无 `--glass-control` 底色、无内距），任何路径 MUST NOT 出现 CSS 圆角裁剪。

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
