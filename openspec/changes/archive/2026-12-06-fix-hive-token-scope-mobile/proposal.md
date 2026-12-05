# Proposal: fix-hive-token-scope-mobile

## Why

生产 Playwright 实测 `/tokens` 创建令牌对话框在 390×844 下，作用域选择器卡片高 375px，
但标题、搜索、角色预设与已选状态占满垂直空间，内部滚动列表视口高度为 0；6 个 scope 分组
（tunnel/token/audit/account/mail/turn）不可见、不可勾选。桌面 1440×900 正常但首屏只能看到
前 3 行，需要内部滚动才能触达“邮件”组。该缺陷使用户无法在窄屏上按最小权限创建仅含
`mail:read` / `mail:write` / `mail:send` 的令牌，与 CLI 邮件能力交付直接冲突。

## What Changes

- 调整创建令牌对话框与 `PermissionPicker(dialog)` 的窄屏 flex/滚动布局：左侧表单在窄屏
  `max-h` 内滚动，选择器列表获得可用的最小高度；桌面两栏布局不变。
- 为 390×844 增加可验证口径：列表视口高度 > 0、可滚动到全部 scope、可勾选邮件 scope、
  无横向溢出；1440×900 列表视口 ≥260px。
- 不改权限模型、scope 白名单、API 或令牌创建契约。

## Impact

- `apps/web/src/routes/tokens-page.tsx`、`apps/web/src/components/blocks/permission-picker.tsx`。
- `variant=page` 的能力目录页不受影响；仅 dialog 变体的窄屏布局。
- 补充 `api-tokens` 主规格中的窄屏可操作要求。

## Non-goals

- 不重做令牌创建向导的信息架构。
- 不改变默认 scope 选择或写权限二次确认。
- 不涉及生产后端、CLI 二进制或数据库。
