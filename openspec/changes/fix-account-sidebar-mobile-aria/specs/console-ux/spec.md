# console-ux Specification (delta: fix-account-sidebar-mobile-aria)

## MODIFIED Requirements

### Requirement: 账号站点图标（AccountBrandMark）

accounts 入口（account.fde2e.com）的登录/首页/守卫壳/账户壳品牌头 MUST 通过 `AccountBrandMark` 展示账号站点图标：`<img src="/account-icon/icon-256.png">`，`srcset` 引用 `icon-64.png` 与 `icon-256.png`；资产 MUST 为企业 LOGO 的预成型超椭圆瓦片，`img` MUST NOT 叠加 `rounded-*` 或 `overflow-hidden` 二次裁剪；失败 MUST 回退 `BrandMark`（tile 可带圆角）。hive 入口 MUST 继续用 `BrandMark`，MUST NOT 渲染 `AccountBrandMark` 或请求 `/account-icon/*`；标题保持 accounts「FDE2E 账号」、hive「Hive 管理端」。品牌链接仅在桌面收起态 MUST 保有可访问名；移动抽屉打开时 MUST NOT 携带仅桌面收起态使用的 `aria-label`（见场景）。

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

#### Scenario: 收起态品牌链接可访问名

- **WHEN** accounts 入口侧栏在桌面（`isMobile=false`）处于收起态（`data-collapsible=icon`，品牌文字被 `group-data-[collapsible=icon]:hidden` 隐藏）
- **THEN** 品牌链接仍具人可读 accessible name（`aria-label="FDE2E 账号"` 或 `sr-only` 文本），`getByRole("link", { name: "FDE2E 账号" })` 命中且 `toHaveAccessibleName("FDE2E 账号")`（role name 唯一）；桌面展开态不叠 `aria-label`，可访问名由可见品牌文案承担（含「FDE2E」与 `account.fde2e.com`）；hive 入口品牌链接保持「Hive 管理端」文本名

#### Scenario: 移动抽屉打开时不叠桌面收起态 aria-label

- **WHEN** accounts 入口在窄屏（`isMobile=true`）打开移动抽屉，且侧栏 `state` 仍为 `collapsed`（如 1280 先收起再缩到 390）
- **THEN** 品牌链接 MUST NOT 携带 `aria-label="FDE2E 账号"`（或任何仅桌面收起态使用的 `aria-label`），可访问名由可见品牌文案承担（含「FDE2E」与 `account.fde2e.com`）；`getByRole("link", { name: "FDE2E 账号" })` 不命中

## ADDED Requirements

### Requirement: 验收报告 before 捕获基线标注

自动生成的 before/after 图文报告（`tools/account-corporate-logo-report.mjs` 与 `tools/screenshot-account-corporate-logo.mjs`）SHALL 如实记录 before 截图实际捕获的 commit，MUST NOT 用当前 base/head 冒充；证据缺失时 MUST 标注 `unknown` 并在报告显式提示。

#### Scenario: before 捕获脚本记录实际 commit

- **WHEN** before 截图捕获脚本运行并传入实际捕获 commit（`argv[5]` 或 `BEFORE_COMMIT`，7~40 位 sha）
- **THEN** 证据目录写入 `before-commit.txt`（该 sha）且 `report.json.beforeCommit` 为同一真实值并附 `beforeCommitSource`；未传时写入 `unknown`，不猜测当前 base/head

#### Scenario: 报告生成器读取并标注实际 before commit

- **WHEN** 运行 `account-corporate-logo-report.mjs` 且证据目录含 `before-commit.txt` 或 `report.json.beforeCommit`
- **THEN** `report.json.beforeCommit` 与 `report.html` 的 before 列/摘要均标注该实际 commit（历史证据为 `5aa6d068`），不再标注当前 `origin/main` base；`UNCOVERED=0` 覆盖计算不回归

#### Scenario: 缺失 before commit 不冒充当前 base

- **WHEN** 证据目录既无 `before-commit.txt` 也无合法 `report.json.beforeCommit`
- **THEN** `report.json.beforeCommit` 为 `unknown`，`report.html` 标注 before 捕获 commit 为 unknown 并显示显式提示卡片；不得把当前 `origin/main` base 写入 before 基线列
