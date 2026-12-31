# console-ux Specification (delta: feat-hive-center-management)

## ADDED Requirements

### Requirement: 管理端导航含「应用中心」入口

Hive 管理端侧栏「应用」分组 SHALL 在「应用目录」之后提供「应用中心」入口（路径 `/apps/center`，
面包屑 `ROUTE_META["/apps/center"] = {title:"应用中心", group:"应用"}`），该入口与页面 MUST 仅
internal admin 可见/可访问（`adminOnly` + 路由 `AdminOnly`）；页面 MUST 遵循五态矩阵（加载骨架/
空态/可重试错误/权限不足/成功 Toast）与中文枚举映射（分类、类型、发布状态不直出英文值）。

#### Scenario: 管理员打开应用中心页

- **WHEN** internal admin 在 Hive 管理端点击侧栏「应用中心」
- **THEN** 进入 `/apps/center`，可见「应用目录」与「图标库」两个标签页，展示 center 应用与本地
  登记、发布状态与操作按钮；非管理员看不到该导航项，直接访问 `/apps/center` 得到权限不足态
