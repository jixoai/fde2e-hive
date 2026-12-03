# Tasks: feat-hive-oidc-admin-ui

## 0. 设计与契约

- [ ] 0.1 OpenDesign 原型评审（`hive-oidc-admin`：列表/注册/详情/已授权应用/五态/390）
- [ ] 0.2 API 契约：`GET /api/oauth/consents` DTO + operation 元数据；OpenAPI 重生成

## 1. 后端

- [ ] 1.1 sqlc：`ListActiveOIDCConsentsByAccount`（join client，按 updated_at DESC）
- [ ] 1.2 huma：`oauth-consents-list` handler；只读当前账号；拒绝机器凭据
- [ ] 1.3 集成测试：只返回本人、排序、无 secret；撤销后列表消失且 token 失效
- [ ] 1.4 `hive spec emit` + `spec check` 通过

## 2. CLI

- [ ] 2.1 `hive oauth consents list` 映射新 operation，表格/JSON
- [ ] 2.2 `hive gen` 重生成命令表；`pnpm lint:cli` + CLI 测试

## 3. Web 数据层

- [ ] 3.1 `api.ts` 增加 admin OIDC client 类型/函数与 user consents 类型/函数
- [ ] 3.2 `hooks.ts` query keys + list/create/update/disable/rotate/revoke mutations
- [ ] 3.3 契约测试：字段/路径/错误映射

## 4. Web 管理页

- [ ] 4.1 `/oauth-clients` 列表：搜索/筛选/分页/五态/窄屏卡片
- [ ] 4.2 注册向导：两步、public 强制 PKCE、失败人话化
- [ ] 4.3 一次性 secret 卡片：仅创建/轮换后显示，复制 + 关闭警示
- [ ] 4.4 详情：停用/启用、轮换、CLI 命令复制、危险操作二次确认
- [ ] 4.5 导航与路由权限（RequireAdmin）

## 5. Web 已授权应用

- [ ] 5.1 `/account/authorized-apps` 列表/空/错/正常态
- [ ] 5.2 撤销二次确认 + invalidate + token 吊销提示
- [ ] 5.3 账户页入口

## 6. 验收

- [ ] 6.1 Go/CLI/Web/typecheck/spec/OpenSpec 全绿
- [ ] 6.2 生产 smoke：注册→列表→轮换→撤销→userinfo 401
- [ ] 6.3 截图 1440/390 亮暗；HTML 报告；UNCOVERED=0
- [ ] 6.4 子仓提交/推送/主仓指针；archive
