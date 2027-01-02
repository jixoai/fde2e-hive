# Proposal: fix-account-sidebar-mobile-aria —— accounts 移动抽屉品牌链接 aria-label 边缘态 + report before 捕获基线标注

## Why

PR #83（issue #82 修复）独立复核遗留 2 条 P3（issue #85），均已合并上线（`ab7aa2a8`），不影响功能：

- **P3-1 移动抽屉边缘态**：`apps/web/src/components/blocks/app-sidebar.tsx` 的品牌链接
  `aria-label="FDE2E 账号"` 条件是 `entry === "accounts" && state === "collapsed"`。1280 先收起再缩到
  390 打开抽屉时 `useSidebar().state` 仍为 `collapsed`，链接同时有 `aria-label` 与可见品牌文字，与
  「展开态（含移动抽屉）不叠 aria-label」的 spec 语义不符。
- **P3-2 report 证据基线口径**：`tools/account-corporate-logo-report.mjs` 把 before 截图列标成当前
  `origin/main` base（如 `bc537915`），但 before 截图实际捕获于 #81 之前（`5aa6d068` 时代），
  证据报告谎称 before 基线等于当前 base。

## What Changes

1. **P3-1 移动抽屉**：`app-sidebar.tsx` 仅在桌面收起态（`entry === "accounts" && !isMobile && state === "collapsed"`）
   设置 `aria-label="FDE2E 账号"`；移动抽屉（`isMobile=true`，即便 `state=collapsed`）不设 `aria-label`，
   可访问名由可见品牌文案承担（含「FDE2E」与 `account.fde2e.com`）。不改 `ui/sidebar.tsx` 原语全局行为。
2. **P3-1 测试**：`app-sidebar.test.tsx` 收紧桌面收起态（`aria-label` + role name 唯一）、桌面展开态（无
   `aria-label`），新增移动抽屉打开（`state=collapsed + isMobile=true`）断言（无 `aria-label`、名称含账号文案、
   `FDE2E 账号` role name 不存在）；基线 `ab7aa2a8` 上该移动断言失败（临时 worktree 证明）。
3. **P3-2 证据链**：
   - `tools/screenshot-account-corporate-logo.mjs` 增加 `beforeCommit` 参数（`argv[5]` / `BEFORE_COMMIT`，
     校验 7~40 位 sha），把实际 before 捕获 commit 写入证据目录 `before-commit.txt` 与
     `report.json.beforeCommit`/`beforeCommitSource`；缺省写 `unknown`，不猜测当前 base/head。
   - `tools/account-corporate-logo-report.mjs` 优先读取 `before-commit.txt`、其次 `report.json.beforeCommit`；
     `report.json` 与 `report.html` 标注实际 before 捕获 commit（历史证据 `5aa6d068`），缺省标 `unknown` 并在
     报告顶部显式提示，不以当前 `origin/main` base 冒充；同步移除报告里写死的旧门禁文案。
4. **规格 delta**：`openspec/changes/fix-account-sidebar-mobile-aria/specs/console-ux/spec.md`，
   MODIFIED「账号站点图标（AccountBrandMark）」（`da77d4ed` 已恢复该 requirement 标题）：正文增量
   「品牌链接仅在桌面收起态 MUST 保有可访问名；移动抽屉打开时 MUST NOT 携带仅桌面收起态使用的 `aria-label`」，
   保留既有 6 个场景，收紧「收起态品牌链接可访问名」为桌面口径并新增「移动抽屉打开时不叠桌面收起态
   aria-label」场景；另 ADDED「验收报告 before 捕获基线标注」。

## Impact

- 仅改 `apps/web/src/components/blocks/app-sidebar.tsx`、`apps/web/src/components/blocks/app-sidebar.test.tsx`、
  `tools/screenshot-account-corporate-logo.mjs`、`tools/account-corporate-logo-report.mjs` 与
  `openspec/changes/fix-account-sidebar-mobile-aria/`。
- 不改 server/design/assets；不改 `ui/sidebar.tsx` 原语；无视觉变更。
- 证据：历史截图目录实跑 report 生成器（`beforeCommit=5aa6d068`、UNCOVERED=0 不回归）；1280 收起/展开与
  390 抽屉三态 Playwright ariaSnapshot 复测。
