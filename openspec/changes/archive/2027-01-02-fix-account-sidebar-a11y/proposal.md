# Proposal: fix-account-sidebar-a11y —— accounts 侧栏收起态品牌链接可访问名 + #81 复核 P3 工具收尾

## Why

PR #81 独立复核遗留的 P2 a11y 与 P3 证据工具问题（issue #82）：

- accounts 入口侧栏**收起态**：`app-sidebar.tsx` 的品牌链接内文字用
  `group-data-[collapsible=icon]:hidden` 隐藏后，链接的 accessible name 变为空（Playwright
  ariaSnapshot 为 `- link:`），读屏用户无法知道这个仅含图标的链接是「FDE2E 账号」首页入口。
- `tools/account-corporate-logo-report.mjs` 生成的 `report.json` 里 `head` 为
  `HEAD_PLACEHOLDER`（report.html 已绑真实 head），两条 DOM 断言 actual 写死 `"ok"`（非真实
  测量值），且局部放大裁片（crop 实际 11 张：5 对 + 1 单张）在报告文案中无一致口径。
- `apps/web/src/routes/guards.test.tsx` 仍用全祖先 `closest(".overflow-hidden")`，与 #81 spec
  「img 到直接图标壳层/品牌位之间无 overflow-hidden（Card 等页面布局容器不计）」语义不一致，
  页面布局容器若带 `overflow-hidden` 会误报。

## What Changes

1. **P2 a11y**：`apps/web/src/components/blocks/app-sidebar.tsx` 的 accounts 入口品牌链接在
   收起态（`useSidebar().state === "collapsed"`）设置 `aria-label="FDE2E 账号"`；展开态不设
   `aria-label`，可访问名保持现状（由品牌文案承担）。不改 `ui/sidebar.tsx` 原语全局行为；hive
   入口保持原样（`BrandMark` + 文本）。
2. **P3 测试语义**：`apps/web/src/routes/guards.test.tsx` 改为「img 到直接品牌壳层（header）
   之间无 overflow-hidden」的链式断言，并保留 `img` 自身无 `overflow-hidden`/`rounded-*`。
3. **P3 report 工具**：
   - `tools/account-corporate-logo-report.mjs` 生成报告时把 `git rev-parse HEAD` 注入
     `report.json` 的 `head` 字段（校验 40 位 sha，附 `headSource`）；
   - 两条写死 `"ok"` 的 DOM 断言 actual 改为真实测量值（`chainHidden=N` 链计数）；
   - 新增「局部放大裁片」章节：以 `SHOT_OUT_DIR` 中实际存在的 `crop-before/after-*.png` 清点
     （当前 11 张：5 对 + 1 单张 `before-catalog-check`），文案与数量、文件名一一对应；
   - `tools/screenshot-account-corporate-logo.mjs` 的 `HEAD` 缺省从 `git rev-parse HEAD` 注入。
4. **测试与规格**：`app-sidebar.test.tsx` 增加收起态 `getByRole("link", { name: "FDE2E 账号" })`
   / `toHaveAccessibleName` 断言（旧代码失败）与展开态不叠 `aria-label` 断言；
   `console-ux` 的「账号站点图标（AccountBrandMark）」MODIFIED，保留既有场景名，新增
   「收起态品牌链接可访问名」场景。

## Impact

- 仅改 `apps/web/src/components/blocks/app-sidebar.tsx`、对应单测、`apps/web/src/routes/guards.test.tsx`、
  `tools/account-corporate-logo-report.mjs`、`tools/screenshot-account-corporate-logo.mjs` 与
  `openspec/changes/fix-account-sidebar-a11y/`。
- 不改 server/cli/design/assets；不改 `ui/sidebar.tsx` 原语；无视觉变更。
- 证据：重新生成 `report.html`/`report.json`（head 绑定真实 HEAD、UNCOVERED=0）；Playwright
  1280/390 展开/收起两态 `toHaveAccessibleName` / ariaSnapshot 复测。
