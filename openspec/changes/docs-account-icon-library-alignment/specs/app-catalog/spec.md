# app-catalog Specification (delta: docs-account-icon-library-alignment)

## REMOVED Requirements

### Requirement: account 图标视觉规范（液态玻璃 / 分层 / 六态）

(Reason: 2027-01-02 account 站点与中心图标库母图已换为 FDE2E 企业 LOGO v2 超椭圆瓦片（hive #81、主仓 PR #142 rebase merge `449f436c`），旧液态玻璃五节点设计 `design/accounts-domains/account-icon/` 已 superseded；规格不得再描述旧设计。)
(Migration: 旧设计仅作历史资产保留（README 加 SUPERSEDED 横幅）；新 Requirement「account 图标视觉规范（FDE2E 企业 LOGO v2 超椭圆瓦片）」取代，场景名沿用原名并改写为现行母图/档位/发布事实。)

## ADDED Requirements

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

## MODIFIED Requirements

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
