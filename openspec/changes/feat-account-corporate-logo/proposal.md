# Proposal: feat-account-corporate-logo —— account 入口品牌图标改用 FDE2E 企业 LOGO（超椭圆）+ 取消预成型图标二次圆角裁剪

## Why

Owner 2026-01-02 原话：

> 「account 的图标我很不满意，它应该用 fde2e 的企业 LOGO 去做。而且在绝对不能出现圆角裁剪（比如授权页），因为我们已经是超椭圆了」

现状：account 入口图标是液态玻璃五节点树自绘资产，与 FDE2E 企业品牌识别不一致；`AccountBrandMark` 给
`<img>` 叠 `rounded-lg object-cover`，授权页 `AppIcon` 外层 `overflow-hidden rounded-xl`、内部
`img rounded-xl object-cover`，对已经带透明超椭圆轮廓的预成型图标造成二次圆角裁剪（授权页尤其明显）。

## What Changes

1. **资产**：`apps/web/public/account-icon/` 四文件改为 FDE2E 企业 LOGO v2（`design/pages/brand.html`
   `#lg2-mark` 路径逐字复用）的 macOS squircle 瓦片：墨底 `#040D19` + 白标 + 品牌青 `#2FE8D9` 角件；
   用 `appicon/cli.mjs generate --container macos-squircle`（824/1024 安全框、透明角）产出
   `icon-256.png`、`icon-64.png`、`icon-32.png`；`apple-touch-icon.png` 为 180×180 全出血墨底方形（无烘焙圆角）。
   内容 SVG 与 provenance（源路径/命令/sha256）落在 `apps/web/public/account-icon/README.md`。
2. **渲染**：`AccountBrandMark` 的 `img` 去掉 `rounded-*`/`object-cover`，改 `object-contain` + 显式
   `width`/`height`，由资产自带超椭圆轮廓；回退 `BrandMark` tile 保留自身圆角。
3. **AppIcon / 授权页**：`AppIcon` 有图路径不叠 `overflow-hidden rounded-*` —— 外层无裁剪、`img` 无
   `rounded-*`（`object-contain`）；无母图/失败字形回退保留 tile 圆角与底色。授权页去掉调用处
   `className="size-12 rounded-xl"`；管理端应用中心两处自绘 `<img>` 图标瓦片同步去除二次裁剪。
4. **规格 delta**：`console-ux` 的「品牌元信息」「账号站点图标（AccountBrandMark）」「第三方授权同意页企业级版式」
   与 `app-catalog` 的「应用图标展示与回退」「account 登录页与用户端首页使用 account 图标」MODIFIED，
   保持既有场景名，补充「account 入口品牌＝企业 LOGO」「预成型超椭圆资产不得二次圆角裁剪」场景。
5. **测试与证据**：单测覆盖上述负向断言（旧代码红）；1280/390 × light/dark 的 login / accounts 首页 /
   OAuth 授权页 before-after 截图与 DOM 实测值。

## Impact

- 仅 `apps/web`：4 个公开 PNG 资产、`account-brand-mark.tsx`、`app-icon.tsx`、`oauth-consent-page.tsx`、
  `admin/center-page.tsx`、对应单测与 `public/account-icon/README.md`。
- 不改后端/数据库/OpenAPI/CLI；不改 `design/`、`assets/brand/` 母版与 `public/favicon.svg`（hive 入口不变）。
- 已知后续（不在本仓/本分支）：主仓 `apps-catalog/icons/account/master.png` 与
  `design/accounts-domains/account-icon/` 仍为旧五节点设计；待主仓收编 change 用新超椭圆企业 LOGO 母图替换并重生七档后，
  `app-catalog` 的「account 图标库条目」「account 图标视觉规范」再随主仓对齐（本分支不改这两条，避免声称未交付之物）。
