# FDE2E 账号 — 应用图标（account.fde2e.com）

> ⚠️ **SUPERSEDED（2027-01-02）** — 本目录的液态玻璃五节点树设计已作废，**不得再作为 account 图标源**。
> 新真源：主仓 `assets/brand/app-icons/account/`（`account-logo.svg` sha256 `200699a9…` + `master.png`
> sha256 `d6e8106a676f42bdf9c1b8fdfcae682da00b7a958b687864720ff40f4a013af2`，FDE2E 企业 LOGO v2 超椭圆瓦片）
> 与 hive `apps/web/public/account-icon/`（#81 已上线 account.fde2e.com）；主仓 PR #142（rebase merge `449f436c`）
> 已发布中心图标库：live `https://center.fde2e.com/icons/account/{16..1024}.png` 与主仓
> `apps-catalog/icons/generated/aa4ee029…/` 逐字节一致，`icons/index.json` account
> `sha256=aa4ee0292a9fa5f50339a7a429e942974fc844822fabe470ba603eee5e29aca5`。
> 以下全部内容仅作历史资产保留（不删），不再作为规格或构建依据。

> 产物目录：`design/accounts-domains/account-icon/`。分层 Liquid Glass 应用图标（Icon Composer `.icon`）＋ 1024 主图与尺寸阶梯 ＋ 网页就绪文件 ＋ 视觉评审证据。
> 源：官方 FDE2E 品牌标记 `assets/brand/logo-mark.png`（主仓，只读参考）；制作工具 `app-icons` skill 与 Vitro `0.2.6`。

## 1. 概念（一句话）

**官方 FDE2E 五节点树（金色根节点 + 青/紫/绿/红四个子节点）的液态玻璃重绘，金色根节点里嵌入一个身份 glyph（圆头 + 圆角身体）——「你是这个账号的根，四个应用节点挂在你下面」**。

- 它是 FDE2E 官方 LOGO 家族（`logo-mark.png` 的 5 点节点树）的忠实续作：节点排布、连线结构、五个官方节点色（取自 logo 像素：金 `#F1B83F`、青 `#4CCEF8`、紫 `#9D7DF3`、绿 `#61DC98`、红 `#EF5C49`）全部保留。
- 「account」语义由金色根节点里的身份 glyph 承担：金色节点 = 当前账号 / 身份枢纽；四个彩色子节点 = 该账号可用的应用（对应 `account.fde2e.com` 的「我的应用」）。glyph 为原创几何形（圆 + 圆角矩形），非 SF Symbol。
- 与家族其它图标可区分：`center` = 四菱形、`hive` = 六边形簇、`chat` = 白色 F、`skills` = 四角星；`account` 独占「五节点树 + 金根身份」。淡紫靛底（`#161154 → #4636DE`）与品牌紫色族同调，但结构唯一。

## 2. 设计决策

| 决策 | 理由 |
|---|---|
| 节点/连线几何按 App 图标重画（根节点 r=122、子节点 r=90、枝干 54pt、子节点间距 214pt） | 原 logo 的细线（~7px）在 32px 下消失；加粗后 32px 仍读得出「一根主干 + 四分支 + 五个点」；16px 保留色点簇轮廓 |
| 图层拆分：`Nodes`（6 层：identity + 5 节点）＋ `Branches`（1 层） | 2 组 ≤ 4 组上限；`Nodes` 用 chromatic 阴影（彩色玻璃投影），`Branches` 用中性阴影；各节点独立渐变填充可在 dark/mono 单独换色 |
| 枝干是一个合并玻璃件（主 + 横 + 四垂枝在同一个 SVG 内重叠） | 同组多层玻璃会熔成一块，接缝无高光；一根「玻璃树状件」读作整体 |
| 分支组关闭折射（refractivity off） | 试过 0.1/0.2 与 0.2/0.35：在 32px 会把下垂枝切成缺口；节点组保留 12%/20% 折射做玻璃感 |
| 背景用两段线性渐变 `#161154 → #4636DE`（不走 automatic-gradient） | 深靛底让四个彩色节点与金色根节点都有足够明度对比；dark 切到 `system-dark`（系统自动深底） |
| 节点填充为两段垂直渐变（上亮下深），根节点金 `#FFD05E → #E8A22B` | 提供「玻璃体」体积感；同一渐变在层级用透明度 `0.4/0.7/1` 的做法的替代，避免扁平 |
| 无烘焙高光阴影：遵循 HIG（不把阴影/高光抹进 artwork，交给系统材质） | 阴影/高光/折射全部走 group/layer 材质属性，由 Icon Composer / 系统渲染器按外观动态绘制 |
| 身份 glyph 在 mono 里用 `#5A5A5A`、根节点近白 | 保证 clear/tinted 下「金色根 + 身份」仍是图标里最亮、最可辨的元素 |

**Liquid Glass 材质（写入 `account.icon/icon.json`）**

- `Nodes`：individual lighting，specular **outside**，shadow **chromatic 50%**（dark 用 `layer-color 55%`），translucency 28%（dark 22%、mono 0），refractivity 12%/depth 20%。
- `Branches`：individual lighting，specular **outside**，shadow neutral 45%（dark 35%、mono 60%），translucency 15%（dark 0、mono 0），无折射。
- 外观：**default / dark / clear-light / clear-dark / tinted-light / tinted-dark 六态全部产出并目检**；mono 注解（clear + tinted）为独立灰度填充：根节点 `#FFFFFF→#ECECEC`、身份 glyph `#5A5A5A`、四子节点 `#B4B4B4→#8E8E8E` / `#A6A6A6→#808080`、枝干 `#FFFFFF→#D2D2D2`。

## 3. 文件清单

```
design/accounts-domains/account-icon/
├─ account.icon/                 Icon Composer 分层文档（icon.json + Assets/，可直接在 Icon Composer 打开）
│   ├─ icon.json                 2 groups / 7 layers；渲染用材质与外观注解全在此
│   └─ Assets/                   identity.svg, node-account/cyan/violet/green/red.svg, branches.svg
├─ assets/                       源 SVG（全 1024×1024 画布；scripts/gen-artwork.py 生成）
├─ scripts/
│   ├─ gen-artwork.py            几何与 SVG 生成（唯一几何真源）
│   └─ build-icon.sh             从零可复现构建：SVG → .icon → 材质 → 渲染导出
├─ renders/                      ← center 图标库母图与档位
│   ├─ icon-1024.png             1024×1024 RGBA 满幅 squircle，透明四角（母图，与 chat/dive master 同形制）
│   ├─ 1024.png                  同 icon-1024.png 的字节副本（library.json 的 master 指向）
│   ├─ 16/32/64/128/256/512.png  sips 降档（同 apps-catalog gen-api.mjs 的 sips 管线）
│   ├─ appearance-default.png / -dark / -clear-light / -clear-dark / -tinted-light / -tinted-dark.png 六态证据（1024，系统应用形状裁切）
├─ web/                          就绪复制件（UX 线复制到 apps/web/public/account-icon/）
│   ├─ icon-256.png  icon-64.png  icon-32.png
│   └─ apple-touch-icon.png      180×180，满幅不透明方形（系统自行圆角）
├─ screens/                      视觉评审证据
│   ├─ appearances/account-Overview.png（六态总览；六态单图见 renders/appearance-*.png）
│   ├─ preview-256-light-dark.png（浅/深底 256 预览）
│   ├─ small-default-32-16-64-zoomed.png（32/16/64 最近邻放大）
│   └─ vitro-check.txt           vitro check / info / verify / doctor 原始输出
└─ README.md                     本文件
```

## 4. Provenance（素材来源）

- **官方品牌标记**：`/Users/admin/Development/GitHub/jixoai/fde2e/assets/brand/logo-mark.png`（1024×1024，黑底 5 点节点树）；节点色由该 PNG 逐像素采样（金 `(241,184,63)`、青 `(76,206,248)`、紫 `(157,125,243)`、绿 `(97,220,152)`、红 `(239,92,73)`）。
- **结构测量**：根节点圆心 `(512,390) r≈52`、四个子节点 `y=637 r≈37`、x 中心 `237/420/603/786`、横梁 `y≈530`；本图标按 App 图标重新缩放/加粗，未直接贴图。
- **家族视觉语言参照**（只读）：`assets/brand/app-icons/{center,omni,skills,bu}/master.png`、`fde2e-edge-tools/.../chat/master.png`；`.icon` 格式参照 `~/.zcode/skills/app-icons/examples/knot/`。
- 全部 SVG/PNG 均为本图标新绘（无系统图标、无 SF Symbols、无第三方图）。

## 5. 生成命令

```bash
# 全自动：SVG 生成 → account.icon → 材质与外观注解 → 母图/档位/web/六态/总览
cd design/accounts-domains/account-icon
bash scripts/build-icon.sh
```

等价手工命令（`V=/Applications/Vitro.app/Contents/Resources/vitro`）：

```bash
python3 scripts/gen-artwork.py
$V new account.icon \
  --group "Nodes=assets/identity.svg,assets/node-account.svg,assets/node-cyan.svg,assets/node-violet.svg,assets/node-green.svg,assets/node-red.svg" \
  --group "Branches=assets/branches.svg" --background "linear:#161154,#4636DE" --platform ios,macos
# ……随后 scripts/build-icon.sh 内的 set 序列（default / dark / mono）……
$V render account.icon --appearance default --size 1024 -o renders/icon-1024.png
for n in 16 32 64 128 256 512; do sips -z $n $n renders/icon-1024.png --out renders/$n.png; done
$V render account.icon --appearance all --overview -o screens/appearances
```

## 6. vitro 校验输出（原文见 `screens/vitro-check.txt`）

```
$ vitro check account.icon --strict
account.icon: no problems                                       # errors 0 / warnings 0
$ vitro info account.icon
account.icon: iOS, macOS, 2 groups, 7 layers
visible groups: default 2, dark 2, clear-light 2, clear-dark 2, tinted-light 2, tinted-dark 2
group “Nodes”: individual lighting, specular outside, translucency 28%, chromatic shadow 50%, refraction 12% / 20%
group “Branches”: individual lighting, specular outside, translucency 15%, neutral shadow 45%
$ vitro verify account.icon -o verify/
actool (ios): fails — unable to find utility "actool"            # 本机无 Xcode/actool
ictool not found                                                  # 本机无 Xcode/Icon Composer
```

- `vitro check --strict`：**0 error / 0 warning**（组数 ≤4、无缺图、无 SVG 描边/隐形形状、无 upscale、无平台残留、无 Vitro-only 效果）。
- `vitro verify` sink：本机未装 Xcode，`actool`/`ictool` 不存在，无法做「actool 编译 + Vitro/ictool 双渲染对比」（app-icons skill 允许；`vitro doctor` 全部必需项通过，渲染走私人 IconRendering 框架 + Metal GPU）。若日后在 Xcode 机器上，可直接 `vitro verify account.icon -o verify` 对照。
- 未使用 `vitro fit-groups`（本就 2 组）、未用 `vitro fix strokes`（无 stroke/隐形形状）。

## 7. center.fde2e.com/icons 图标库约定（仅历史；已 superseded，现行约定见主仓 `assets/brand/app-icons/account/README.md`）

- 目录：`apps-catalog/icons/account/master.png`（母图），内容字节 = `renders/1024.png`（1024×1024 RGBA 满幅 squircle，四角 alpha=0）。
- 索引：`apps-catalog/icons/library.json` 增一条：`{ "id": "account", "name": "FDE2E 账号", "master": "master.png" }`（catalog-only：不进 `app-icons` 版本化包，不进 `catalog.json` 的 apps，不参与 `/api/v1`）。→ 名称路由 `https://center.fde2e.com/icons/account/{16,32,64,128,256,512,1024}.png`。
- 生成：`node apps-catalog/scripts/gen-api.mjs --refresh-icon-assets --no-icons-bundle` 产出内容寻址 `icons/generated/<hash>/<size>.png` 与 `icons/index.json`；`library.json` 由 `sync-icons.mjs` 登记（catalog-only）。
- 7 档尺寸：16 / 32 / 64 / 128 / 256 / 512 / 1024（本目录 `renders/` 即为这 7 档源；`render/1024.png` 与 `icon-1024.png` 逐字节相同）。

## 8. 网页使用（仅历史；UX 线现行资产为 FDE2E 企业 LOGO 超椭圆，见 `apps/web/public/account-icon/README.md`）

UX 线**不**直接改本分支；复制 `web/` 四个文件 → `apps/web/public/account-icon/`：

| 文件 | 尺寸 | 用途 |
|---|---|---|
| `icon-256.png` | 256×256 | 登录页页头品牌图（`auth-top`，配合「FDE2E」字标）；账户首页 hero / 侧栏头部 |
| `icon-64.png` | 64×64 | 顶栏 / 侧栏品牌小图（2x 屏的 32 逻辑像素位） |
| `icon-32.png` | 32×32 | 导航/小尺寸内嵌、`<link rel="icon">` 后备 |
| `apple-touch-icon.png` | 180×180 | iOS 主屏（满幅不透明，系统圆角） |

建议用法（与 `BrandMark` 替换关系，UX 线按自身实现决定）：

- 登录页 `/login`（`login-page.tsx` 的 `auth-top`）：把 `<BrandMark />` 换为 `<img src="/account-icon/icon-64.png" width="32" height="32" alt="" aria-hidden="true">`（或 256 做 40–48px 显示），与 `FDE2E` 字标并排；`/forgot-password`、`/register` 同。
- 首页 `/`（accounts 用户端 hero / 侧栏头 `sidebar-head`）：账号头像旁或 hero 上方放 `icon-64.png`（或 256 显示 40px），品牌位 `FDE2E · 账号`。
- `index.html`：`<link rel="icon" type="image/png" sizes="32x32" href="/account-icon/icon-32.png">`、`<link rel="apple-touch-icon" href="/account-icon/apple-touch-icon.png">`（保留现有 `favicon.svg` 亦可并存，account 域建议用本图标）；`theme-color` 可对齐品牌底色 `#4636DE` / 暗 `#0d0d0d`。
- 图像均 RGBA 透明四角（除 touch），可直接放在浅/深任意底上，不需自加圆角或底色。

## 9. 视觉评审记录（两轮以上）

- **Round 0（草图）**：首版几何扁平、枝干直穿节点内部、无玻璃感 → 判定「结构对、材质无」。修：枝干止于子节点顶内 12pt、节点加渐变、材质开折射/高光/阴影。
- **Round 1（材质）**：default 有玻璃边与色影，但 dark 下枝干变「深蓝暗线」几乎消失；mono 四子节点同灰度、层次平。修：dark 枝干改纯白玻璃（translucency off）、节点 shadow 改 layer-color；mono 手工分级灰 + 根节点近白 + glyph 深灰。
- **Round 2（诊断）**：512/1024 渲染在金色节点两侧出现竖向细缝 → 定位为 `blur-material`（节点组）导致；关掉后消失。另测折射 0.1/0.2 → 32px 垂枝缺口，故 Branches 关闭折射，Nodes 保留 12%/20%。
- **Round 3（概念方向对比）**：比较「纯节点树」「根节点加身份 glyph（圆头+跑道身体 / 圆头+半身 / 圆头+方块身）」「节点外圈光环」「自动渐变底 / 线性底」。判定：光环在 32px 成噪点、淘汰；`automatic-gradient` 底在 default 偏平、淘汰；**圆头 + 圆角矩形身体的 glyph（gA）在 256 清晰、32 仍作「人」读，且不像 SF Symbol `person.fill`** → 选定。
- **Round 4（定稿全检）**：六态 1024 + 总览、256 浅/深底预览、64/32/16 最近邻放大。判定：default 玻璃边/阴影/折射在位、彩色节点与金根对比清楚；dark 下白枝干清晰、四色节点可辨；clear/tinted 下白根 + 灰子节点层次保持、glyph 可读；16px 保留「金点 + 色点簇」轮廓，32px 读得出树形与身份点；与 Chat/Center/Hive/Skills 并排（family sheet）可一眼区分。**通过**。
- **已知取舍**：16px 下身份 glyph 已合并为「亮块」，仅保留「金根点」语义（节点树整体轮廓仍在）；这是 HIG 允许的小尺寸简化，无法在 `.icon` 内按尺寸换层。

## 10. 质量门自检

- 所有 PNG：合法 PNG、尺寸精确（sips/ffmpeg 复验）、RGBA（color type 6）、非空（有显著像素方差）；`renders/icon-1024.png`、`renders/1024.png` 与 7 档四角 alpha=0（squircle 透明角，与 chat master 一致：y=0 行透明区间 x∈[317,706]）。
- `web/apple-touch-icon.png` 180×180、四角不透明（满幅方形）。
- 字节大小：1024=1.87 MB、512=184 KB、256=54 KB、128=17.6 KB、64=6.5 KB、32=3.1 KB、16=1.7 KB、apple-touch=76.6 KB。
- 无遗留 vitro 进程；临时目录 `/tmp/account-icon-work` 已清理。
