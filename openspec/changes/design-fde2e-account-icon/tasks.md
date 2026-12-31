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

- [ ] 3.1 编排器/主仓：`renders/1024.png` → `apps-catalog/icons/account/master.png`，`library.json` 增 account 条目，`gen-api.mjs --refresh-icon-assets` 生成 7 档与 index
- [ ] 3.2 UX 线：`web/*` → `apps/web/public/account-icon/`，登录/注册/找回页品牌位 + 用户端首页 hero/侧栏 + `index.html` link 标签
- [ ] 3.3 主仓 / 线上验证：`/icons/account/64.png` 200、`index.json` 含 account、account 登录/首页无 404（部署后）
