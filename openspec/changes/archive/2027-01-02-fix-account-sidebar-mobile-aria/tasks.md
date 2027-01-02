# Tasks: fix-account-sidebar-mobile-aria

## 1. P3-1 移动抽屉边缘态

- [x] 1.1 `app-sidebar.tsx`：`aria-label` 条件改为 `entry === "accounts" && !isMobile && state === "collapsed"`；移动抽屉不叠 `aria-label`
- [x] 1.2 `app-sidebar.test.tsx`：桌面收起（`aria-label` + role name 唯一）/ 桌面展开（无 `aria-label`）/ 移动抽屉打开（`state=collapsed + isMobile=true`，无 `aria-label`、名称含账号文案、`FDE2E 账号` role name 不存在）断言
- [x] 1.3 负向证明：基线 `ab7aa2a8` 临时 worktree 跑新移动断言失败

## 2. P3-2 报告证据基线标注

- [x] 2.1 `tools/screenshot-account-corporate-logo.mjs`：接收实际 `beforeCommit`（`argv[5]`/`BEFORE_COMMIT`），写 `before-commit.txt` + `report.json.beforeCommit`/`beforeCommitSource`；缺省 `unknown`
- [x] 2.2 `tools/account-corporate-logo-report.mjs`：读取 `before-commit.txt`/`report.json.beforeCommit`，HTML/JSON 标注实际 before commit；缺省 `unknown` 并显式提示，不冒充当前 base
- [x] 2.3 实跑：历史证据目录生成 report（beforeCommit=`5aa6d068`、UNCOVERED=0 不回归）；缺失 beforeCommit 样本生成报告标 `unknown` + 提示

## 3. 规格 delta 与门禁

- [x] 3.1 `openspec/changes/fix-account-sidebar-mobile-aria/specs/console-ux/spec.md`：MODIFIED「账号站点图标（AccountBrandMark）」（桌面收起/展开/移动抽屉场景）+ ADDED 报告 before 基线标注；`openspec validate fix-account-sidebar-mobile-aria --strict` 0 issue；模拟 archive 后 console-ux 无重复 requirement
- [x] 3.2 门禁：`pnpm --filter @fde2e-hive/web test`、`pnpm -r typecheck`、`git diff --check`
- [x] 3.3 三态实测（1280 收起/展开、390 抽屉）Playwright ariaSnapshot；端口 13789 先登记 PORT.md，结束按 pid 回收并 lsof 证无监听
- [x] 3.4 明确路径提交（不 push/merge/开 PR）
