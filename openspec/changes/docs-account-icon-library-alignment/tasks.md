# Tasks: docs-account-icon-library-alignment

## S. 规格与文档

- [x] S1 `openspec/specs/app-catalog/spec.md`：「account 图标视觉规范」标题/正文/四场景改写为 FDE2E 企业 LOGO v2 超椭圆瓦片（d6e8106a、不得二次圆角裁剪、旧液态玻璃 superseded）
- [x] S2 `openspec/specs/app-catalog/spec.md`：catalog-only「母图与未知路径」母图对比改为主仓 `assets/brand/app-icons/account/master.png`（d6e8106a，macos-squircle 从 `#lg2-mark` 生成）
- [x] S3 `apps/web/public/account-icon/README.md`：主仓已收编并发布（#142 449f436c、live center sha aa4ee029…/d6e8106a…、7/7 一致、旧设计 superseded）
- [x] S4 `design/accounts-domains/account-icon/README.md`：顶部 SUPERSEDED 横幅（2027-01-02、新真源、live center sha），§7/§8 标注仅历史
- [x] S5 grep `液态玻璃|五节点|origin/glyph|renders/1024.png` 于 `openspec/specs` 与 account README：无旧事实残留（仅历史横幅/superseded 表述）
- [x] S6 新建 change `docs-account-icon-library-alignment`（proposal/tasks/specs delta：REMOVED 旧标题 + ADDED 新标题，MODIFIED catalog-only）

## G. 门禁

- [x] G1 `openspec validate docs-account-icon-library-alignment --strict` 0 issue；`openspec validate app-catalog --strict` valid
- [x] G2 `git diff --check` 无输出
- [x] G3 纯文档不改代码，无需 web test；不碰资产/代码/server/cli/design 图片本体
- [x] G4 明确路径 `git add`，commit trailer `🤖jixoai/fde2e-hive@loch48⌨️`；不 push/merge
