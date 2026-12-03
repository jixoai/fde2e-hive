# Tasks: feat-hive-oidc-admin-ui

## 0. 设计与契约

- [ ] 0.1 OpenDesign 原型评审（`hive-oidc-admin`：列表/注册/详情/已授权应用/五态/390）
  - 运行时 `563cf859-…` 仍在生成、暂无 artifact；页面按已确认 brief（web / 一个核心流程 / 精致产品界面）
    与 spec 实现，待 artifact 落地后做视觉对表。
- [x] 0.2 API 契约：`GET /api/oauth/consents` DTO + operation 元数据；OpenAPI 重生成

## 1. 后端

- [x] 1.1 sqlc：`ListActiveOIDCConsentsByAccount`（join client，按 updated_at DESC）
- [x] 1.2 huma：`oauth-consents-list` handler；只读当前账号；拒绝机器凭据
- [x] 1.3 集成测试：只返回本人、无 secret；撤销后列表消失且 access/refresh token 被撤销
- [x] 1.4 `hive spec emit` + `spec check` 通过

## 2. CLI

- [x] 2.1 `hive oauth consents list` 映射新 operation，表格/JSON
- [x] 2.2 `hive gen` 重生成命令表；`pnpm lint:cli` + CLI 测试

## 3. Web 数据层

- [x] 3.1 `api.ts` 增加 admin OIDC client 类型/函数与 user consents 类型/函数
- [x] 3.2 `hooks.ts` query keys + list/create/update/disable/rotate/revoke mutations
- [x] 3.3 契约测试：字段/路径/错误映射（`api.oidc.test.ts`）

## 4. Web 管理页

- [x] 4.1 `/oauth-clients` 列表：搜索/筛选/分页/五态/窄屏卡片
- [x] 4.2 注册向导：两步、public 强制 PKCE、失败人话化
- [x] 4.3 一次性 secret 卡片：仅创建/轮换后显示，复制 + 关闭警示
- [x] 4.4 详情：停用/启用、轮换、CLI 命令复制、危险操作二次确认
- [x] 4.5 导航与路由权限（RequireAdmin）

## 5. Web 已授权应用

- [x] 5.1 `/account/authorized-apps` 列表/空/错/正常态
- [x] 5.2 撤销二次确认 + invalidate + token 吊销提示
- [x] 5.3 账户页入口（安全设置按钮 + 侧栏）

## 6. 验收

- [x] 6.1 Go/CLI/Web/typecheck/spec/OpenSpec 全绿
- [x] 6.2 生产 smoke：注册→列表→轮换→撤销→userinfo 401
- [x] 6.3 截图 1440/390 亮暗（`.agents/reports/hive/oidc-admin-ui/shots`）；HTML 报告
- [ ] 6.4 子仓提交/推送/主仓指针；archive
