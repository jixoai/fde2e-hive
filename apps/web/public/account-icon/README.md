# account 图标资产（FDE2E 企业 LOGO 超椭圆）

> account 入口（account.fde2e.com）的品牌图标：**FDE2E 企业 LOGO v2**（方括号标，当前 2026-10-21 现行）
> 做成 macOS squircle 应用图标瓦片。**不得再叠加圆角裁剪**——圆角由资产自身的超椭圆透明角承担。

## 源与几何（只读引用，不复制母版）

- **LOGO 真源**：主仓 `/Users/admin/Development/GitHub/jixoai/fde2e/design/pages/brand.html` 的 `#lg2-mark`
  （v2「品牌 Logo 标识升级方案」，只读；路径逐字复用，不重绘不改几何）：
  - 白标：`M0 0 H55 V14 H14 V86 H86 V42 H100 V100 H0 Z`
  - 青色角件：`M61 0 H100 V36 H86 V14 H61 Z`
- **品牌色**：墨 `#040D19`、品牌青 `#2FE8D9`；白标 `#FFFFFF`。
- **内容 SVG**：`account-logo.svg`（1024 画布、viewBox 0 0 100 100、白标 + 青角、无底）。
- **不是** `design/assets/logo/FDE2E__agent_512.png`（`>_` 终端图为 meta 产品图标，归档已判定不用），
  也不是旧的液态玻璃五节点树设计。

## 复现命令（appicon 工具链，macOS squircle 824/1024 安全框）

在 `apps/web/public/account-icon` 下、主仓 `appicon` 依赖已安装时：

```bash
# 1) 超椭圆瓦片档位（macos-squircle：824/1024 安全框、透明角、墨底 #040D19、logo 占瓦片 0.52）
node <main-repo>/appicon/cli.mjs generate account-logo.svg \
  --name fde2e-account --out <tmp>/out-web \
  --container macos-squircle --background '#040D19' --content-scale 0.52 --sets png,masters
cp <tmp>/out-web/png/256x256.png icon-256.png
cp <tmp>/out-web/png/64x64.png  icon-64.png
cp <tmp>/out-web/png/32x32.png  icon-32.png

# 2) iOS touch 图标：全出血墨底方形（无烘焙圆角；iOS 自己蒙版）→ 180×180 不透明 RGB
node <main-repo>/appicon/cli.mjs generate account-logo.svg \
  --name fde2e-account-touch --out <tmp>/out-touch \
  --container plain-square --background '#040D19' --content-scale 0.52 --sets masters
sips -z 180 180 <tmp>/out-touch/fde2e-account-touch-full.png --out apple-touch-icon.png
# 再经 sharp flatten 去掉 alpha → 8-bit RGB（colortype 2）满幅不透明
```

## 产物与 sha256（本目录）

| 文件 | 尺寸 | 形制 | sha256 |
|---|---|---|---|
| `icon-256.png` | 256×256 RGBA | macos-squircle 透明角 | `698a37a0778e3010281edaebd9fd4a1b26447ac05c7bbab745735c7349755a5b` |
| `icon-64.png` | 64×64 RGBA | macos-squircle 透明角 | `318ebf4ca1456a9a0e07c9656a56424f90b5b22a7d5ca167e00358db58b1d278` |
| `icon-32.png` | 32×32 RGBA | macos-squircle 透明角（favicon） | `e58bbf11136372eaacde51ea7a232c15fbc41b5aa0f68546834931d57a59feec` |
| `apple-touch-icon.png` | 180×180 RGB | 满幅墨底方形、四角不透明、无圆角 | `f7f7a67851f8b72aa7a9ff53ae121455a07265fd6800c5ab0b6ca5e5043718dc` |
| `account-logo.svg` | 1024 画布 | 内容源（白标 + 青角） | `200699a9e6d6bdd8f8007415057df4e401c86ecfb607b5397202822e975bf133` |

## 使用约定

- `AccountBrandMark`：`<img src="/account-icon/icon-256.png" srcset="…icon-64.png 64w, …icon-256.png 256w">`，
  **不加** `rounded-*` / `overflow-hidden`，`object-contain` 由资产透明角呈现超椭圆。
- `apple-touch-icon.png` 为满幅方形，不做圆角、不做透明；`icon-32.png` 供 accounts 入口 `link[rel=icon]`。
- hive 入口继续用 `/favicon.svg`，与本目录无关。
- 主仓 `apps-catalog/icons/account/master.png`（`assets/brand/app-icons/account/master.png` 原样副本，
  sha256 `d6e8106a676f42bdf9c1b8fdfcae682da00b7a958b687864720ff40f4a013af2`）已换为同一企业 LOGO v2
  超椭圆母图并随主仓 PR #142（rebase merge `449f436c`）发布：中心图标库
  `icons/index.json` account `sha256=aa4ee0292a9fa5f50339a7a429e942974fc844822fabe470ba603eee5e29aca5`，
  live `https://center.fde2e.com/icons/account/{16..1024}.png` 与主仓
  `apps-catalog/icons/generated/aa4ee029…/` 逐字节一致（7/7）。旧设计
  `design/accounts-domains/account-icon/`（液态玻璃五节点）已 superseded，仅作历史资产保留。
