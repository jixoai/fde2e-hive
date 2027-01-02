# Proposal: docs-account-icon-library-alignment —— hive 文档与规格对齐 account 图标（FDE2E 企业 LOGO v2 超椭圆）

## Why

account 站点图标与中心图标库母图已切换为 FDE2E 企业 LOGO v2 方括号标超椭圆瓦片：

- hive #81（`7fa9c3fa`，归档 `bc537915`）已上线 `account.fde2e.com`；`apps/web/public/account-icon/` 为现行资产。
- 主仓 PR #142（rebase merge `449f436c`）已发布新母图：`apps-catalog/icons/account/master.png` 字节等于
  `assets/brand/app-icons/account/master.png`（sha256 `d6e8106a676f42bdf9c1b8fdfcae682da00b7a958b687864720ff40f4a013af2`），
  生成集 `aa4ee0292a9fa5f50339a7a429e942974fc844822fabe470ba603eee5e29aca5`，live
  `center.fde2e.com/icons/account/{16..1024}.png` 与主仓生成集逐字节一致（7/7）。

遗留问题：hive 规格与 README 仍在描述旧液态玻璃五节点设计（`openspec/specs/app-catalog/spec.md` 的
「account 图标视觉规范（液态玻璃 / 分层 / 六态）」四条场景、catalog-only 场景仍指向
`design/accounts-domains/account-icon/renders/1024.png`；`apps/web/public/account-icon/README.md` 仍称主仓与
`design/` 是旧五节点待收编；`design/accounts-domains/account-icon/README.md` 无 superseded 标识）。PR #142
复核遗留 P2：文档与规格须与已上线事实对齐。

## What Changes

1. `openspec/specs/app-catalog/spec.md`：
   - 「account 图标视觉规范」标题与正文/四场景改写为「FDE2E 企业 LOGO v2 超椭圆瓦片」（墨底 `#040D19` 白标青角
     `#2FE8D9`、透明角、1024 母版 `d6e8106a…`、不得二次圆角裁剪、旧液态玻璃五节点 superseded）；场景名保留
     （分层与材质/vitro 门禁/六态与档位/品牌继承与区分度），内容改为现行母图/生成集/发布事实。
   - catalog-only 场景「母图与未知路径」：母图字节对比对象改为主仓 `assets/brand/app-icons/account/master.png`
     （sha256 `d6e8106a…`），由 appicon `macos-squircle` 从 `#lg2-mark` 生成。
2. `apps/web/public/account-icon/README.md`：末尾「主仓仍是旧五节点待收编」改为已完成（#142 已发布、live center
   sha 与 7/7 逐字节一致、旧设计 superseded）。
3. `design/accounts-domains/account-icon/README.md`：顶部加 SUPERSEDED 横幅（2027-01-02、新真源路径与 live
   center sha），§7/§8 标注仅历史；历史资产不删。
4. OpenSpec change `docs-account-icon-library-alignment`：proposal/tasks + `app-catalog` delta
   （REMOVED 旧标题 + ADDED 新标题，MODIFIED catalog-only）。`console-ux` 与其他 spec 已核对无旧表述，不改。

## Impact

- 仅文档与规格：`openspec/specs/app-catalog/spec.md`、`apps/web/public/account-icon/README.md`、
  `design/accounts-domains/account-icon/README.md`、`openspec/changes/docs-account-icon-library-alignment/`。
- 不改代码/资产/server/cli/图片本体；不改 `design/` 图片与 `assets/brand/` 母版；不部署、不 push/merge。
- 纯文档，无 web test 需求；门禁 = `openspec validate … --strict`、`git diff --check`、grep 残留清零。
