# Tasks: fix-account-sidebar-a11y

## 1. P2 a11y（accounts 侧栏收起态品牌链接）

- [x] 1.1 `app-sidebar.tsx`：accounts 入口品牌 `SidebarMenuButton` 在收起态（`useSidebar().state === "collapsed"`）设 `aria-label="FDE2E 账号"`；展开态不设；hive 入口不变
- [x] 1.2 `app-sidebar.test.tsx`：收起态 `getByRole("link", { name: "FDE2E 账号" })` + `toHaveAccessibleName("FDE2E 账号")`；展开态不叠 `aria-label` 且可访问名含 FDE2E 与 account.fde2e.com
- [x] 1.3 负向证明：基线 `bc537915` 复制收起态新断言应失败（旧代码可访问名为空）

## 2. P3 测试与报告工具

- [x] 2.1 `guards.test.tsx`：全祖先 `closest(".overflow-hidden")` 改为「img 到直接品牌壳层（header）之间无 overflow-hidden」链式断言（Card 等布局容器不计）
- [x] 2.2 `tools/account-corporate-logo-report.mjs`：`report.json` 的 `head` 注入 `git rev-parse HEAD`（含 40 位 sha 校验）；两条 DOM 断言 actual 改真实测量值（`chainHidden=N`）；局部放大裁片按实际文件清点（11 张：5 对 + 1 单张 `before-catalog-check`）并在 report.html 列出
- [x] 2.3 `tools/screenshot-account-corporate-logo.mjs`：`HEAD` 缺省从 `git rev-parse HEAD` 注入（不再 `unknown`）

## 3. 规格 delta 与门禁

- [x] 3.1 `openspec/changes/fix-account-sidebar-a11y/specs/console-ux/spec.md`：MODIFIED「账号站点图标（AccountBrandMark）」保留既有 5 个场景名，新增「收起态品牌链接可访问名」场景；`openspec validate fix-account-sidebar-a11y --strict` valid
- [x] 3.2 门禁：`pnpm --filter @fde2e-hive/web test`、`pnpm -r typecheck`、`pnpm run audit:contrast`、`git diff --check`
- [x] 3.3 证据：重新生成 `/private/tmp/hive-account-logo/shots/report.{html,json}`（head 真实、UNCOVERED=0）；Playwright 1280/390 展开/收起两态可访问名实测

## 4. 提交

- [x] 4.1 明确路径提交（不 push/merge/开 PR）
