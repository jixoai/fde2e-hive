# Tasks: fix-hive-token-scope-mobile

## 1. 复现与修复

- [x] 1.1 390×844 复现并记录：dialog/picker/ScrollArea 视口 rect 与 6 个分组
  - 修复前：dialog 743px、picker 375px、ScrollArea 视口高度 **0**；6 组存在但不可达。
- [x] 1.2 修复窄屏布局（<md 取消 picker 固定高度，外层 DialogContent 单一滚动；
      桌面两栏不变；同时压缩窄屏预设/底部 chips）
  - `0d8520b`：`permission-picker.tsx`、`tokens-page.tsx`；同类
    `invite-registrations-page.tsx` 同步修复。
- [x] 1.3 复测 390×844 / 1440×900：列表视口高度、可滚动、可勾选 mail:*、无横向溢出
  - 生产：390 列表 326×922（无内滚，外层唯一滚动），1440 列表 592×287；
    mail:read/write/send/admin 均可勾选；`docScrollWidth == clientWidth`。

## 2. 验证与交付

- [x] 2.1 `pnpm vitest run` / `typecheck` / `lint` / `build` 全绿
  - 61 文件 / 592 用例通过；typecheck 通过；lint 0 warnings/0 errors；build 通过。
- [x] 2.2 生产或本地等价环境截图（390/1440）与测量数据入
      `.worktrees/hive-program/evidence/cli-mail-20261205/`
  - `mobile-token-scopes-fixed.png`、`desktop-token-scopes-fixed.png`（生产实测，见 verify.md）。
- [x] 2.3 子仓提交推送；主仓指针；生产前端更新；archive
  - 子仓 `0d8520b` 已推送；生产前端已更新（tag `go-202612052245`）；
    change 归档为 `2026-12-06-fix-hive-token-scope-mobile`；主仓指针随 docs 提交更新。

## 审查门禁

- [x] **A 安全**：不改授权/API；令牌 scope 仍按显式选择提交，回归测试通过
- [x] **B 功能**：窄屏可勾选 mail:read/mail:write/mail:send；创建令牌请求 scopes 与选择一致
  - Playwright 逐项点击 `aria-checked` false→true，选择计数 6→8；未提交真实创建请求。
- [x] **C 视觉**：390×844 / 1440×900 截图，无横向溢出、无零高度列表；P0/P1 清零
