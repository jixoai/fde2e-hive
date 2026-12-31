# app-catalog Specification (delta: design-fde2e-account-icon)

## Purpose

补充 FDE2E 账号（account.fde2e.com）的应用图标资产与中心图标库收编约定：account 作为 catalog-only 图标库条目进入
`center.fde2e.com/icons/{appId}/{size}.png` 名称路由，并在 account 登录页与用户端首页使用同一图标。

## ADDED Requirements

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
- **THEN** 404（既有 nginx 契约）；母图 `apps-catalog/icons/account/master.png` 字节等于 `design/accounts-domains/account-icon/renders/1024.png`（1024×1024 RGBA 满幅 squircle，四角透明）

### Requirement: account 图标视觉规范（液态玻璃 / 分层 / 六态）

account 图标 SHALL 以分层 Icon Composer 文档 `design/accounts-domains/account-icon/account.icon` 为唯一源（≤4 组、
Liquid Glass 材质、default + dark + mono 注解、六态渲染证据），并继承官方 FDE2E 五节点树与 account 身份语义。

#### Scenario: 分层与材质

- **WHEN** 用 `vitro info account.icon` 读取 `design/accounts-domains/account-icon/account.icon`
- **THEN** 2 组（`Nodes` 6 层、`Branches` 1 层，≤4 组上限）、default/dark/mono 三套值齐全；`Nodes` 有 outside specular、色影与折射（12%/20%），`Branches` 有中性阴影且无折射

#### Scenario: vitro 门禁

- **WHEN** 运行 `vitro check account.icon --strict`
- **THEN** 0 error / 0 warning（无缺图、无 SVG 描边/隐形形状、无 upscale、无平台残留、无 Vitro-only 效果）

#### Scenario: 六态与档位

- **WHEN** 复核 `renders/` 与 `screens/`
- **THEN** default / dark / clear-light / clear-dark / tinted-light / tinted-dark 六态 1024 渲染齐全并记录评审；`renders/icon-1024.png` 为 1024×1024 RGBA、四角 alpha=0（与 chat master 同形制）；16/32/64/128/256/512/1024 七档尺寸精确、RGBA、非空

#### Scenario: 品牌继承与区分度

- **WHEN** 将 account 与 center（四菱形）、hive（六边形簇）、chat（F）并排
- **THEN** account 独占「五节点树 + 金色根身份」结构可一眼区分；五节点色取自 `assets/brand/logo-mark.png`（金/青/紫/绿/红）；金色根节点含原创身份 glyph（非 SF Symbol）

### Requirement: account 登录页与用户端首页使用 account 图标

account 站点 SHALL 在登录/注册/找回页品牌位与用户端首页品牌位使用 account 图标（`apps/web/public/account-icon/`
下 `icon-256.png`、`icon-64.png`、`icon-32.png`、`apple-touch-icon.png`，来源本目录 `web/` 四文件）；登录页 `.auth-top`
品牌位 MUST 展示图标与「FDE2E」字标（装饰 `aria-hidden`，不替代标题文本）；用户端首页 hero/侧栏品牌位 MUST 展示同一图标；`index.html`
MUST 提供 account 图标 `<link rel="icon" type="image/png" sizes="32x32">` 与 `<link rel="apple-touch-icon">`（与既有 `favicon.svg` 可并存）。

#### Scenario: 登录页品牌位

- **WHEN** 打开 `account.fde2e.com/login`（亮/暗两套主题）
- **THEN** `auth-top` 显示 account 图标（`/account-icon/icon-64.png` 或 256 档）与「FDE2E」字标，无破图、无 404

#### Scenario: 首页品牌位

- **WHEN** 登录后打开 account 用户端首页
- **THEN** hero 或侧栏品牌位显示 account 图标，与登录页同一资产；无 404

#### Scenario: favicon 与 touch 图标

- **WHEN** 加载 account 站点任意页面
- **THEN** `/account-icon/icon-32.png` 与 `/account-icon/apple-touch-icon.png`（180×180、满幅不透明）200；不新增 404
