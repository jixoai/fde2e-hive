# console-ux Specification (delta: feat-hive-app-directory-external)

## ADDED Requirements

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

## MODIFIED Requirements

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
