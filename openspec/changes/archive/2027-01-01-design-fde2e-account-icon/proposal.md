# Proposal: design-fde2e-account-icon —— FDE2E 账号（account.fde2e.com）液态玻璃应用图标 + center 图标库收编

## Why

Owner 2026-12-31：

1. 「使用 app-icons 设计 account 站点的图标（基于 fde2e 官方的 LOGO 来制作液态玻璃图标）」
2. 「account 站点的图标也要上传到 center.fde2e.com/icons（这是将成为项目标准，我们的应用公开信息、包括图标，都会上传到这里）」
3. 「account 的登录页和主页，也要搭配上 account 的图标」

现状：account（统一登录中心与用户端）没有自己的应用图标——登录/注册/找回页头用 lucide `ShapesIcon` 的 `BrandMark`
占位，侧栏与首页 hero 也没有 account 图标；`center.fde2e.com/icons` 图标库只收录了
center/cua/omni/bu/skills/browser 与 chat/dive/tokenapi，没有 `account` 条目；官方 FDE2E 品牌标记
（`assets/brand/logo-mark.png` 五节点树）此前只被用作 og 图/网站装饰，未进入应用图标体系。

## What Changes

1. **设计并交付 account 液态玻璃应用图标**（`design/accounts-domains/account-icon/`，本分支只交付设计资产，不改应用代码）：
   - 概念：官方 FDE2E 五节点树（金根 + 四色子节点）的液态玻璃重绘，金色根节点内嵌原创身份 glyph（圆头 + 圆角身体）；节点色全部取自 `logo-mark.png`。
   - 分层 Icon Composer 文档 `account.icon`（2 组 ≤4：`Nodes` 6 层、`Branches` 1 层），Liquid Glass 材质（outside specular、chromatic/neutral shadow、translucency、节点折射 12%/20%），
     default + dark + mono 注解 → 六态（default / dark / clear-light / clear-dark / tinted-light / tinted-dark）全部产出并目检。
   - 产物：`renders/icon-1024.png`（1024 RGBA 满幅 squircle 透明四角母图）+ `renders/1024.png` + `16/32/64/128/256/512.png` 7 档 + 六态证据；
     `web/icon-256.png`、`web/icon-64.png`、`web/icon-32.png`、`web/apple-touch-icon.png`（180 满幅）；`README.md`（概念/决策/provenance/命令/vitro 输出/图标库与网页约定/评审记录）；`screens/` 证据。
   - 可复现构建：`scripts/gen-artwork.py` + `scripts/build-icon.sh`；`vitro check --strict` 0 error / 0 warning。
2. **center 图标库收编（account 条目）**：
   - `apps-catalog/icons/account/master.png` 字节 = `renders/1024.png`；`apps-catalog/icons/library.json` 增
     `{ "id": "account", "name": "FDE2E 账号", "master": "master.png" }`（catalog-only，同 chat/dive/tokenapi）；
     名称路由 `https://center.fde2e.com/icons/account/{16,32,64,128,256,512,1024}.png`；内容寻址 7 档由
     `apps-catalog/scripts/gen-api.mjs --refresh-icon-assets --no-icons-bundle` 生成。
   - **本分支不写 `apps-catalog/`**（主仓工作区在途改动多，收编由编排器后续在主仓执行，见 README §7 的精确约定）。
3. **account 登录页与主页搭配图标（UX 线，另一分支）**：
   - `apps/web/public/account-icon/{icon-256,icon-64,icon-32,apple-touch-icon}.png` ← 复制本目录 `web/` 四文件；
   - `/login`、`/forgot-password`、`/register` 的 `auth-top` 品牌位用 `icon-64.png`（或 256 显示 40–48px）替换/搭配 `BrandMark`；
     accounts 首页 hero / 侧栏品牌位用 `icon-64.png`；`index.html` 增 account 图标 `<link rel="icon">`/`<link rel="apple-touch-icon">`。
   - **本分支不改 `apps/web`**（UX 线在自身分支拥有该路径），只在 README §8 给出文件与尺寸约定。

## Impact

- 新增目录 `design/accounts-domains/account-icon/`（仅设计资产与脚本，无生产代码）；新增本 change。
- 不改任何 server/API/数据库/schema；不改 `apps/web`；不改 `apps-catalog`。
- 后续依赖：编排器把 `web/` 同步到 UX 线的 `apps/web/public/account-icon/`，把 `renders/1024.png` 同步为主仓
  `apps-catalog/icons/account/master.png` 并登记 `library.json`；届时由对应 change 验收（本 change 交付设计物与约定）。
- app-catalog 规格增量（ADDED）：account 图标库条目与中心图标库收编约定、account 站点点位使用约定；不改已有需求。
