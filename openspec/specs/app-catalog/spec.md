# app-catalog Specification

## Purpose
定义 Hive 应用目录与发布状态（内部可用、尝鲜名单、公开、停止服务），以及应用对权限模板和可授予能力的声明，形成开放/关闭应用的完整闭环。

## Requirements

### Requirement: 应用目录实体与分类

系统 SHALL 把应用建模为一等实体并持久化应用目录，至少包含三类：产品应用（Chat、TokenAPI、Dive 远程配置）、集成服务（Bugsink、Skills、Magpie 服务、模型管理）与业务模块（联系线索）。应用 SHALL 声明 key、名称、描述、入口路由、分类、默认权限模板、可授予能力白名单与可见 realm；应用目录 SHALL 同时持久化名单与授权：`app_state_subjects(app_id, subject_type account|org, subject_id)` 承载 beta 名单，`app_authorizations(id, app_id, account_id/org_id 二选一, status active|revoked, source admin|register|org, template_id, granted_by, created_at, revoked_at)` 承载「谁被授权某应用」。应用列表与入口 MUST 以应用目录为唯一事实源，MUST NOT 依赖硬编码页面列表。

#### Scenario: 目录列出应用与集成服务

- **WHEN** 管理员打开应用管理页
- **THEN** 可见产品应用（Chat、TokenAPI、Dive 远程配置）、集成服务（Bugsink、Skills、Magpie 服务、模型管理）与业务模块（联系线索）的分类视图，每项显示发布状态与默认模板

#### Scenario: 初始归类与状态

- **WHEN** 迁移完成并读取应用目录
- **THEN** Chat/TokenAPI 初始 `public_on`、Dive 初始 `internal_only`（后续由管理员开放）、Bugsink/Skills/Magpie/模型管理/联系线索/隧道/域名/WebRTC 初始 `internal_only`；存量外部 Chat 用户获得 active `app_authorizations` 与 `chat.basic`，迁移后仍可访问 Chat

### Requirement: 应用发布状态与范围

应用 SHALL 具有发布状态 `internal_only | beta | public_on | public_off`；状态 × realm 矩阵 MUST 为：`internal_only` internal 可用、external 隐藏且 403；`beta` internal 可用、external 仅名单内主体或所属 active org 可用；`public_on` internal 可用、external 按应用授权可用；`public_off`（停止对用户开放）external 隐藏入口、拒绝新授权与新开通、停止服务处置既有外部凭证，**internal 仍可管理与迭代使用**并保留数据与状态。可用 MUST 同时满足状态允许、active 应用授权或 public_on 下按能力授权规则确立的授权、以及具备对应能力；状态变更 MUST 立即生效并写审计。

#### Scenario: 公开应用停止服务

- **WHEN** 管理员将一个 public_on 应用置为 public_off
- **THEN** 外部客户的可见性立即隐藏，新授权被拒；既有外部凭证/会话按各应用契约失效并审计；internal 管理面仍可查看与迭代

#### Scenario: 尝鲜名单

- **WHEN** 应用状态为 beta 且名单包含指定主体或组织
- **THEN** 名单内客户可见并可用，名单外客户不可见且直接访问接口被拒（403）；组织名单命中以成员所属 active org 判定

#### Scenario: internal_only 对内部可用

- **WHEN** internal 员工访问 internal_only 应用（如 Dive 未公开时）且具备所需能力
- **THEN** 可按授权使用；external 访问同一入口被隐藏/403

### Requirement: 应用权限模板与可授予能力

每个应用 SHALL 绑定默认权限模板与允许授予该应用的能力白名单；向主体或组织授予应用时 MUST 建立/回收 `app_authorizations` 并只授予应用白名单内且目标 realm 可授予的能力（grant 记 `source='app'` 与 `app_key`，排除 internal-only）。应用授权与模板/组织授权分两层：回收应用只回收本应用 `source='app'` 的能力，MUST NOT 冲掉其它应用能力、模板基线或组织能力。应用状态、模板与白名单 MUST 在服务端强制，不得只做前端显隐。

#### Scenario: 套用应用默认模板

- **WHEN** 管理员为 external 客户开通 Chat 应用
- **THEN** 建立 active app_authorizations，仅授予 Chat 白名单内 external 可授予能力（source='app'），不授予 internal 能力，不影响该客户其它应用能力

#### Scenario: 回收应用不冲掉模板基线

- **WHEN** 管理员回收某客户 Chat 应用授权
- **THEN** app_authorizations 置 revoked 且仅回收 source='app' 的 Chat 能力；客户模板/组织授予的 chat.basic 仍在

### Requirement: 应用入口可见性与停止服务

accounts「我的应用」对 internal 账号 SHALL 把 hive 托管的控制台应用（pay/tunnels/webrtc/domains/mail/tokens/contact/bugsink/skills/magpie/models/dive/tokenapi 等）聚合为单一「Hive」入口（跳 `https://hive.fde2e.com/`，图标用字形兜底），外站产品应用（Chat 等）保留独立卡片；external 账号仍按发布状态×realm×授权只显示其可用的外站产品应用（不渲染「Hive」卡）。管理端/用户端 SHALL 按发布状态、可见矩阵、应用授权与账号 realm 渲染应用入口；停止服务或不可用时 MUST 展示可读的停止/不可用状态，不产生死链或 500。客户端应用（Chat、TokenAPI、Dive 等）直接调用接口时 MUST 返回明确可读的停止服务错误，并按各应用唯一契约执行凭证吊销/拒绝并审计。

#### Scenario: 已停止应用入口

- **WHEN** 外部用户打开已停止服务的应用入口
- **THEN** 显示应用已停止服务/不开放的说明，不继续请求业务接口

#### Scenario: 未授权与内部应用不出现在我的应用

- **WHEN** external 客户打开 accounts「我的应用」
- **THEN** 只列出该账号可用的应用；未授权（无 active app_authorizations 且未通过 public_on 授权规则）与 internal_only 应用 MUST NOT 渲染卡片，也不出现「联系管理员开通」引导

#### Scenario: internal 账号的我的应用为单一 Hive 应用

- **WHEN** internal 账号（admin 或普通员工）打开 accounts「我的应用」
- **THEN** 目录中的 hive 控制台应用聚合为一张「Hive」卡（名称 Hive，打开 `https://hive.fde2e.com/`），不逐条渲染 交易/隧道/WebRTC/域名/工作邮箱/应用目录 等卡片；Chat 等外站产品应用保留各自卡片；external 账号不显示「Hive」卡

### Requirement: 接入能力作为应用

隧道、域名自助、WebRTC 等自助接入能力 SHALL 登记为接入应用并沿用同一发布状态与授权模型；接入能力 MUST 默认对 external 关闭，需显式置为 public_on/beta 并授权后方可使用，并配置配额/审批策略。

#### Scenario: 自助接入默认不对客户开放

- **WHEN** 外部客户查看可用应用
- **THEN** 隧道/域名/WebRTC 自助入口默认不可见，除非管理员将其置为 public_on 或加入 beta 名单并授权

### Requirement: 应用图标展示与回退

accounts 用户端「我的应用」与首页快捷卡、hive 管理端「应用目录」/「应用中心」及侧栏应用组 MUST 通过标准件 `AppIcon`（`components/blocks/app-icon.tsx`）渲染应用图标；图标源 `{centerOrigin}/icons/{appKey}/{size}.png`（`VITE_CENTER_ORIGIN` 可覆盖，默认 `https://center.fde2e.com`；`inline` 形态取 32 档）；加载失败或未收录 MUST 回退 lucide 单色字形（不出现破图、不阻塞卡片）。图标装饰（`aria-hidden`），应用名以文本呈现。**任何路径都 MUST NOT 出现 CSS 圆角裁剪**：有母图时外层与 `img` 均无 `rounded-*`/`overflow-hidden`，`img` 用 `object-contain` + `size-full`，形状交给预成型超椭圆资产；字形兜底也不画圆角底片（无 `rounded-*`、无 `--glass-control`、无背景色、无内距），裸 lucide 字形（桌面 tile `size-1/2`，`inline` 形态 `size-full`）。`inline` 形态为侧栏/菜单 16px 专用：容器 `size-4`（可被 className 覆盖）、无底、无内距。裸 `<img>` 引用 `/icons/` 或 `appIconUrl` 只允许出现在 `components/blocks/app-icon.tsx`（应用中心等显式来源统一经 `AppIcon src` 走同一无裁剪路径）；lint `agent-ui/no-app-icon-crop` 门禁。

#### Scenario: 有母图应用渲染图标库图

- **WHEN** 外部客户打开 accounts「我的应用」，服务端返回 `chat`、`dive`、`tokenapi`
- **THEN** 对应卡片图标 tile 内为 `<img src="https://center.fde2e.com/icons/chat/64.png">`（dive/tokenapi 同构），
  图片 `aria-hidden`，卡片名称为可读文本

#### Scenario: 加载失败或无母图时回退字形

- **WHEN** `<img>` 触发 `error` 事件，或应用 key 不在图标库（如 `bugsink`、`magpie`、未知 key）
- **THEN** 同一容器内改渲染对应 lucide 字形（无图 key 用映射字形；未映射 key 用默认字形），
  容器 class 不含 `rounded-*`/`glass-control`/`overflow-hidden`、计算 `border-radius` 为 `0px`、无背景色，不显示破图

#### Scenario: 图标库环境变量可覆盖

- **WHEN** 构建时设置 `VITE_CENTER_ORIGIN=https://alpha-center.fde2e.com`
- **THEN** `appIconUrl` 返回 `https://alpha-center.fde2e.com/icons/{key}/{size}.png`（去除重复尾斜杠）

#### Scenario: 有母图路径不二次圆角裁剪

- **WHEN** 渲染有母图的 `AppIcon`（如 `appKey="chat"`）并检查 DOM
- **THEN** 从 `img` 到直接图标壳层 `[data-slot="app-icon"]` 之间无 `overflow-hidden` 容器（`Card` 等页面布局容器不计）；`[data-slot="app-icon"]` 的 class 不含 `rounded-*` 与 `overflow-hidden`，内部 `img` 的 class 不含 `rounded-*` 且 `border-radius` 计算值为 `0px`

#### Scenario: 全出血方形上传母图按原图呈现

- **WHEN** 图标库某 key 的上传母图为全出血方形（四角 alpha=255，如 `tokenapi` 的 `center.fde2e.com/icons/tokenapi/*.png`）
- **THEN** `AppIcon` 仍按原图完整渲染（`object-contain`、不叠 `rounded-*`/`overflow-hidden`），不为其新增圆角或超椭圆遮罩；上传契约「正方形 8-bit PNG、512..1536」不变——是否自带超椭圆轮廓由上传者决定，UI 不再二次造型

#### Scenario: inline 形态（侧栏/菜单 16px）

- **WHEN** 渲染 `<AppIcon appKey="chat" inline className="size-4" />` 或 `<AppIcon appKey="bugsink" inline className="size-5" />`
- **THEN** 容器 class 含 `size-4`（无 `size-10`/无内距/无底/无 `rounded-*`），有母图时 `img` 的 `src` 为 `{centerOrigin}/icons/{key}/32.png`；无母图时字形 `svg` class 含 `size-full`；className 覆盖生效（`size-5` 不再含 `size-4`）

#### Scenario: 显式 src 走同一无裁剪路径

- **WHEN** 应用中心为应用渲染本地预览或中心母图来源的图标（`<AppIcon appKey={key} src={source} />`）
- **THEN** 容器 `data-image="true"`、无 `rounded-*`/`overflow-hidden`，`img` 为 `object-contain`；`src` 失败触发 `error` 后回退裸字形（`data-image="false"`，无 `img`）

### Requirement: account 图标库条目（catalog-only）

FDE2E 账号（`account`）SHALL 作为 catalog-only 条目收录进中心图标库：母图 `apps-catalog/icons/account/master.png`
与 `library.json` 的 `{ "id": "account", "name": "FDE2E 账号", "master": "master.png" }`；不得写入 `catalog.json`
应用列表，也不得进入版本化图标包。

#### Scenario: 名称路由取 account 图标七档

- **WHEN** 客户端请求 `https://center.fde2e.com/icons/account/64.png`
- **THEN** 返回 200 `image/png`、64×64 RGBA（`no-cache` + CORS）；`icons/index.json` 的 `apps` 含 `account`（`name: "FDE2E 账号"`、`masterSha256` 与母图一致）；16/32/64/128/256/512/1024 七档由 sips 管线从母图生成

#### Scenario: account 不进 catalog 应用列表

- **WHEN** 读取 `apps-catalog/catalog.json` 与 `/api/v1/apps`
- **THEN** 不出现 `id: "account"` 的目录应用条目；account 只存在于图标库（`icons/account/` + `library.json` + `index.json`）

#### Scenario: 母图与未知路径

- **WHEN** 请求 `/icons/account/master.png` 或 `/icons/account/目录/未知尺寸`
- **THEN** 404（既有 nginx 契约）；母图 `apps-catalog/icons/account/master.png` 字节等于主仓 `assets/brand/app-icons/account/master.png`（sha256 `d6e8106a676f42bdf9c1b8fdfcae682da00b7a958b687864720ff40f4a013af2`，1024×1024 8-bit RGBA 满幅超椭圆、四角透明），由 appicon `macos-squircle` 从 `design/pages/brand.html` `#lg2-mark` 生成

### Requirement: account 图标视觉规范（FDE2E 企业 LOGO v2 超椭圆瓦片）

account 图标 SHALL 以 FDE2E 企业 LOGO v2（方括号标，`design/pages/brand.html#lg2-mark` 路径逐字复用：白标 + 青角）为唯一内容源，经主仓 `appicon` 的 `macos-squircle` 容器生成超椭圆瓦片（墨底 `#040D19`、白标、青角 `#2FE8D9`、透明角）；1024 母版 `assets/brand/app-icons/account/master.png`（sha256 `d6e8106a…`）为唯一母图，catalog 副本 `apps-catalog/icons/account/master.png` 逐字节一致。图标 MUST NOT 再叠加圆角裁剪；旧液态玻璃五节点设计（`design/accounts-domains/account-icon/`）已 superseded。

#### Scenario: 分层与材质

- **WHEN** 检查 `assets/brand/app-icons/account/account-logo.svg`、`master.png` 与 `design/accounts-domains/account-icon/`
- **THEN** 现行母图为单层 FDE2E 企业 LOGO v2 超椭圆瓦片（白标 + 青角 `#2FE8D9` + 墨底 `#040D19`，四角 alpha=0）；旧分层 Icon Composer 液态玻璃设计已 superseded，仅作历史资产保留且不得作为图标源

#### Scenario: vitro 门禁

- **WHEN** 校验现行 1024 母图 `assets/brand/app-icons/account/master.png` 与主仓 `apps-catalog/icons/account/master.png`
- **THEN** 两者逐字节一致且 sha256 为 `d6e8106a676f42bdf9c1b8fdfcae682da00b7a958b687864720ff40f4a013af2`（1024×1024 8-bit RGBA）；appicon `macos-squircle` 重复生成逐字节一致；`vitro check` 仅约束已 superseded 的旧设计

#### Scenario: 六态与档位

- **WHEN** 复核 `icons/index.json`、live `https://center.fde2e.com/icons/account/*.png` 与主仓 `apps-catalog/icons/generated/aa4ee029…/`
- **THEN** `icons/index.json` account `sha256=aa4ee0292a9fa5f50339a7a429e942974fc844822fabe470ba603eee5e29aca5`、`masterSha256=d6e8106a…`；16/32/64/128/256/512/1024 七档与 live 逐字节一致（7/7）、四角 alpha=0

#### Scenario: 品牌继承与区分度

- **WHEN** 将 account 与 center（四菱形）、hive（六边形簇）、chat（F）并排
- **THEN** account 为 FDE2E 企业 LOGO v2 方括号标超椭圆瓦片，与家族其它图标可一眼区分；不再使用旧液态玻璃五节点树（已 superseded）

### Requirement: account 登录页与用户端首页使用 account 图标

account 站点 SHALL 在登录/注册/找回页品牌位与用户端首页品牌位使用 account 图标（`apps/web/public/account-icon/` 下 `icon-256/64/32.png`、`apple-touch-icon.png`）；资产 MUST 为 FDE2E 企业 LOGO（v2 方括号标，路径逐字复用 `design/pages/brand.html#lg2-mark`）的 macOS squircle 瓦片（墨底 `#040D19`、白标、青 `#2FE8D9` 角件，透明角）。登录页品牌位 MUST 展示图标与「FDE2E」字标（`aria-hidden`，不替代标题）；首页 hero/侧栏品牌位 MUST 展示同一图标。`index.html` MUST 提供 `<link rel="icon" type="image/png">` 与 `<link rel="apple-touch-icon">`。图标 MUST NOT 再叠加圆角裁剪（见 console-ux「账号站点图标」）。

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

### Requirement: 应用中心公开信息登记

Hive 管理端 SHALL 提供 center.fde2e.com 的公开信息登记与发布：管理员可登记应用名称/简介/描述/
分类/类型/发布者/关键词，并发布为 `api/v1/app-public/<key>.json` 与 `index.json` 增量包。
字段约束 MUST 与主仓 catalog 一致（名称≤64、简介≤40、描述≤800、关键词≤16×32、分类与类型枚举、
key slug 且非 64 位 hex）。登记与发布 MUST 写审计且同事务；未配置 `CENTER_PUBLISH_DIR` 时发布
MUST 返回 503 `E_CENTER_PUBLISH_UNCONFIGURED` 且登记行仍可保存；未配置 `CENTER_ORIGIN` 时列表
MUST 返回 503 `E_APP_NOT_CONFIGURED`。

#### Scenario: 登记并发布应用公开信息

- **WHEN** 管理员在「应用中心」页编辑 `account` 的公开信息并保存，然后点击「发布信息」
- **THEN** `PUT /api/admin/center/apps/account` 校验通过并写入 `center_apps` 与 `center.app.update`
  审计；`POST /api/admin/center/apps/account/publish` 写出 `api/v1/app-public/account.json` 与
  `index.json`，回写 `published_at` 并写 `center.app.publish` 审计；列表发布状态变为「已发布」，
  再次编辑后变为「有更新待发布」

### Requirement: 应用中心图标母图登记与七档发布

Hive 管理端 SHALL 支持图标母图登记与发布：上传非隔行 8-bit `image/png` 母图（正方形 512..1536 px、
≤8 MiB）后校验并派生 16..1024 七档与 Hive 命名空间图标集哈希（`hive-local-v1`），保存母图与 128px
预览；发布写 `icons/<key>/<size>.png`、`icons/<sha256>/<size>.png` 并合并 `icons/index.json`。登记
与发布写审计；未配置发布目录 503。

#### Scenario: 上传图标母图并发布七档阶梯

- **WHEN** 管理员上传 1024×1024 PNG 母图到 `POST /api/admin/center/icons/account` 后点击「发布图标」
- **THEN** 上传校验 PNG 与尺寸，派生七档并计算图标集哈希，保存母图与 128px 预览
  （`GET /api/admin/center/icons/account/preview` 返回 `image/png`、no-store、nosniff）；发布写出
  `icons/account/<size>.png` 与 `icons/<sha256>/<size>.png`（名称路由与哈希路由字节一致），并在
  `icons/index.json` 中合并 `account` 条目（带 `namespace:hive-local-v1`；保留既有 `chat` 等 CI 条目）

### Requirement: 图标管线并发门与上传边界

图标派生 MUST 以 capacity-1 门串行化（上传读体前占门、发布重派生时占门，占用中 429
`E_RATE_LIMITED` + Retry-After）；上传（20/分 burst 10）与发布（30/分 burst 10）按管理员限流。
上传体 MUST 只读一次且 ≤8 MiB、60s 读截止，Content-Type 须为 `image/png`。

#### Scenario: 图标管线并发与上传限制

- **WHEN** 第一个图标派生占用 capacity-1 门时第二个上传到达；或同一管理员超过上传预算；或上传体
  超过 8 MiB / 读超时；或 Content-Type 不是 image/png
- **THEN** 并发第二请求与超预算 429 `E_RATE_LIMITED`（带 Retry-After）；超 8 MiB 413
  `E_CENTER_ICON_TOO_LARGE`；读超时 408 `E_CENTER_ICON_TIMEOUT`；非 image/png 400 `E_VALIDATION`

### Requirement: 图标母图为非隔行 8-bit 且内存有界

图标输入 MUST 为非隔行 8-bit PNG 正方形 512..1536 px、≤8 MiB；16-bit 与 Adam7 隔行母图 MUST 在
解码前拒绝（400 `E_VALIDATION`，提示导出 8-bit）。图标处理 MUST 在 48 MiB api 容器
（`GOMEMLIMIT=24MiB`、`GOGC=50`）内以有界内存完成：上传体落临时文件、按行流式解码（palette 条目
按 stdlib 合并路径舍入以与参考解码逐字节一致）、非保留阶梯流式过滤哈希、上传只保留 128px 预览、
母图分块写库/分块读回、发布逐档编码直写文件且不保留整批阶梯字节；截断 PNG 与坏 CRC MUST 拒绝。

#### Scenario: 16-bit 拒绝与 8-bit 噪声有界内存

- **WHEN** 管理员上传 1536² 16-bit PNG（~7-8 MiB），或上传 1536² 8-bit 随机噪声 PNG（~7 MiB）
  后立即在同一进程发布图标
- **THEN** 16-bit 返回 400 `E_VALIDATION`（「图标母图须为 8-bit PNG」）且服务不 OOM；8-bit 噪声
  上传 200、立即发布 200，四十八兆容器 `memory.events` max/oom 为 0；上传体落临时文件、发布按
  1 MiB SQL 分块流式读母图、逐档编码直写文件（不保留整批阶梯字节）；截断 PNG（无 IEND）与
  16-bit 均被拒绝

### Requirement: 拒绝覆盖中心 CI 生成的图标

中心 `/icons/index.json` 中已有 CI 生成条目（无 Hive namespace）的 key，其发布 MUST 返回 409
`E_CENTER_ICON_OWNED_BY_CI` 且不改动 index/名称路由文件；`icons/index.json` 已存在但不可解析时
发布 MUST fail-closed 不覆盖。

#### Scenario: 拒绝覆盖中心 CI 生成的图标

- **WHEN** 管理员对中心 `/icons/index.json` 已有 CI 条目（无 namespace，如 `chat`）的 key 点击「发布图标」
- **THEN** 返回 409 `E_CENTER_ICON_OWNED_BY_CI`，`icons/index.json` 与 `icons/<key>/` 不被改动；
  页面显示「中心 CI 生成」并禁用上传/发布按钮，提示在主仓 `apps-catalog/icons/<key>/master.png` 更新

### Requirement: 应用中心管理面合并读取与权限边界

Hive 管理端列表 SHALL 合并 center manifest、`/icons/index.json` 与 Hive 本地登记，并在管理页
提供「登记新应用」入口（输入 key → `PUT /api/admin/center/apps/{key}` 建初始登记行，随后可编辑/发布）；
center 读取失败 MUST 以 `degraded` 体现并仍返回本地登记，不返回 500。管理面端点 MUST 仅 internal
admin 可用（非 admin 403、未登录 401；self-service PAT 403）；非法输入与未登记对象 MUST 分别返回
400 `E_VALIDATION` 与 404；写入的文本含 NUL/非 UTF-8、关键词为空数组或空白项、publisherId 非
`fde2e`、名称/简介/描述/关键词超长 MUST 400。

#### Scenario: 非法输入与权限边界

- **WHEN** 非管理员调用任一 `/api/admin/center/*` 端点；或上传非 PNG / 256×256 / 非正方形母图；
  或提交名称/简介/描述为空的公开信息；或发布未在 Hive 登记的应用/图标
- **THEN** 非管理员 403（未登录 401）；非法公开信息/图标 400 `E_VALIDATION`；未登记 404；均不落库、
  不改动中心静态文件

#### Scenario: 中心站点不可达时降级展示

- **WHEN** center.fde2e.com 的 manifest 或 icons/index.json 读取失败
- **THEN** `GET /api/admin/center/apps` 返回 200，`degraded` 列出失败块（`manifest`/`icons`），
  页面显示「部分中心数据读取失败」提示并继续展示 Hive 本地登记；仅 `CENTER_ORIGIN` 未配置时返回
  503 `E_APP_NOT_CONFIGURED`
