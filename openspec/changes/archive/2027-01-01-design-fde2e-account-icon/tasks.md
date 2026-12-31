# Tasks: design-fde2e-account-icon

## 1. 图标设计与产出（本分支交付）

- [x] 1.1 读 `app-icons` skill 与全部 references（format/principles/layers/materials/appearances/techniques/cli/composition/artwork/review/examples/centering/vitro-features）
- [x] 1.2 研究官方 FDE2E LOGO（`assets/brand/logo-mark.png` 五节点树像素采样）与家族图标语言（center/omni/skills/bu/chat 母图）
- [x] 1.3 定概念：官方五节点树液态玻璃重绘 + 金色根节点身份 glyph（圆头 + 圆角身体）；`scripts/gen-artwork.py` 生成全 1024 画布 SVG 图层
- [x] 1.4 构建分层 `account.icon`（2 组：`Nodes` 6 层 + `Branches` 1 层 ≤4 组），设 Liquid Glass 材质（outside specular、chromatic/neutral shadow、translucency、节点折射 12%/20%）
- [x] 1.5 外观：default + dark（system-dark、白玻璃枝干）+ mono（clear/tinted 灰度分级填充）；六态全部渲染并目检
- [x] 1.6 多轮视觉评审（Round 0–4：草图→材质→blur-material 竖缝诊断→身份 glyph 方向对比→定稿全检 16/32/64/256/1024 + 六态 + 家族对比）
- [x] 1.7 `vitro check account.icon --strict` → 0 error / 0 warning；`vitro verify` 受本机无 actool/ictool 限制（如实记录）
- [x] 1.8 导出 `renders/icon-1024.png`（1024 RGBA squircle 透明四角）+ `renders/1024.png` + `16/32/64/128/256/512.png`；六态 appearance 图
- [x] 1.9 导出 `web/icon-256.png`、`web/icon-64.png`、`web/icon-32.png`、`web/apple-touch-icon.png`（180 满幅不透明）
- [x] 1.10 `screens/` 视觉证据（六态总览、256 浅/深底、32/16/64 放大、vitro-check.txt）＋ `README.md`（概念/决策/文件/provenance/命令/vitro 输出/图标库与网页约定/评审）
- [x] 1.11 质量门自检：PNG 合法、尺寸精确、RGBA、非空、四角 alpha 检查、字节大小、临时目录清理

## 2. OpenSpec

- [x] 2.1 proposal + tasks + `specs/app-catalog/spec.md`（ADDED：account 图标库条目 / 视觉规范 / 登录页与首页使用）
- [x] 2.2 `openspec validate design-fde2e-account-icon --type change --strict --json` → 0 issues

## 3. 跨分支交接（非本分支执行，只出约定）

- [x] 3.1 编排器/主仓：`renders/1024.png` → `apps-catalog/icons/account/master.png`（sha256 `f6bdb4e4…` 与 `renders/1024.png` 一致；主仓 origin/main `2035dac95`），`library.json` 增 `{ id: account, name: FDE2E 账号, master: master.png }`，`gen-api.mjs --refresh-icon-assets` 生成 7 档与 index（`icons/index.json` 含 account，`sha256 a3f97755…`）
- [x] 3.2 UX 线：`web/*` → `apps/web/public/account-icon/`（hive main 已含 icon-256/64/32 + apple-touch-icon）；`AccountBrandMark` 用于 login/forgot/register/change-password/authorize/cli-authorize 与 accounts 首页 hero、侧栏（`app-sidebar.tsx`）、`entry-context` 的 icon/touch link（hive main `e5e64cc3`；线上 `index-LFVO3QPj.js` 为 #59 前构建，待部署复核）
- [x] 3.3 主仓 / 线上验证：`https://center.fde2e.com/icons/account/{16,64,1024}.png` 200 `image/png`；`https://center.fde2e.com/icons/index.json` 含 `account`（name「FDE2E 账号」、masterSha256 对表）；`https://account.fde2e.com/` 200（`apps/web/public/account-icon/*` 在 hive main；生产 bundle 待部署复核）
- 注：生产 account 站点 `index-LFVO3QPj.js` 为 PR #59 合并前构建，尚未含 `account-icon` 渲染；部署后复核（不影响本归档：代码、资产、图标库均已就绪）

## 归档记录（2027-01-01）

- 交付：PR #60 merge commit `cc4727e8`（design/accounts-domains/account-icon 45 文件 + openspec change）；主仓收编 `2035dac95`（account master + library.json + CATALOG_ONLY + 生成资产 + 规格）；UX 线 `e5e64cc3`（AccountBrandMark + account-icon 资产 + entry-context）。
- 归档：`openspec archive design-fde2e-account-icon --yes` CLI 合并 delta（app-catalog +3 added）→ `openspec/changes/archive/2027-01-01-design-fde2e-account-icon`；`openspec validate app-catalog --type spec --strict` 0 issue。
