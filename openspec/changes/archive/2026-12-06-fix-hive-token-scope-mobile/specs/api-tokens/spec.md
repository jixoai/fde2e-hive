# api-tokens Specification

## ADDED Requirements

### Requirement: 令牌作用域选择器可操作

创建令牌对话框中的作用域选择器 SHALL 在 390×844 与 1440×900 视口下提供非零高度、
可滚动的分组列表；MUST NOT 因标题、搜索或角色预设占用全部高度而出现零高度列表。
全部已注册 scope（含 `mail:read` / `mail:write` / `mail:send` / `mail:admin`）MUST
可通过滚动触达并勾选，页面 MUST NOT 出现横向溢出。

#### Scenario: 窄屏选择邮件 scope

- **WHEN** 用户在 390×844 视口打开 `/tokens` 的创建令牌对话框并滚动作用域列表
- **THEN** 列表视口高度大于 0，邮件分组可见，能够勾选 `mail:read`/`mail:write`/`mail:send`，
  且对话框与页面均无横向溢出

#### Scenario: 桌面两栏不被破坏

- **WHEN** 用户在 1440×900 视口打开同一对话框
- **THEN** 表单与作用域选择器保持两栏布局，列表视口高度不小于 260px，可滚动到全部 scope
