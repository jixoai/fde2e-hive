# Design: feat-hive-oidc-admin-ui

## 1. 范围与原则

- 只补 UI 与一个只读 API（我的授权列表）+ CLI list；不改 OIDC 协议端点、不改授权模型、无迁移。
- 管理面复用现有 `admin-oauth-client-*` API 与 `hive oauth clients ...` CLI；
  secret 一次性展示沿用服务端现有响应，前端不缓存、不写日志。
- 视觉沿用 Hive 管理台：shadcn base-nova、solid-glass、语义令牌、亮暗双主题；
  设计参考 OpenDesign 项目 `hive-oidc-admin` 的 1440/390 原型（本 change 的实现映射见 §4）。

## 2. 后端

### 2.1 新增用户授权列表

`GET /api/oauth/consents`（session 或 user scope；不接受机器凭据绕过浏览器边界）：

```json
{
  "items": [
    {
      "clientId": "echo-web",
      "clientName": "Echo Web",
      "scopes": ["openid", "profile", "email"],
      "grantedAt": "2026-12-03T03:38:52Z",
      "updatedAt": "2026-12-03T03:38:52Z"
    }
  ]
}
```

- 查询 `oidc_consents` join `oidc_clients`，`account_id = session.account`，`revoked_at IS NULL`，
  按 `updated_at DESC`；不返回 secret/token/redirect 细节。
- 撤销继续用 `DELETE /api/oauth/consents/{clientId}`（已有事务吊销 token）。
- operation 元数据：`x-hive-audience=user`、`x-hive-name=oauth consents list`；
  若判定为浏览器专属，按 CLI 平价规则写 `x-hive-reason`，但本操作设计为 CLI 可读，默认暴露。

### 2.2 CLI

`cli/internal/cmd/oauth.go` 增加 `consents list` 子命令，映射新 operation；表格列
`CLIENT_ID NAME SCOPES GRANTED_AT`，`--json` 原样输出。`hive gen` 重生成命令表。

## 3. 前端

### 3.1 路由与导航

- 管理组新增 `/oauth-clients`（`RequireAdmin`），导航「OIDC 应用」；
- 账户组新增 `/account/authorized-apps`（登录即可），账户页加入口；
- 路由懒加载，沿用现有 AppShell/侧栏。

### 3.2 管理页

- 列表：表格/窄屏卡片、搜索、类型/状态筛选、分页、五态；
- 注册：右侧 Sheet 两步（信息 → 确认），public 强制 PKCE；成功后 confidential 显示一次性
  secret + 复制 + 关闭警示；
- 详情：元信息、回调、scopes、状态、停用/启用、轮换 secret、可复制 CLI 命令；
- 危险操作统一 AlertDialog，文案说明影响；请求失败用 `errorMessage` 人话化。

### 3.3 已授权应用页

- 列表卡片：应用名/client_id、scopes、授权时间、撤销按钮；
- 空态「还没有应用使用你的 Hive 账号」；撤销二次确认，成功后 invalidate 列表。

### 3.4 API/hooks

`apps/web/src/lib/api.ts` 增加 admin OIDC client 类型与函数、`oauthConsents` 列表/撤销；
`hooks.ts` 增加 query keys 与 mutations；所有列表走 TanStack Query，不手写 fetch。

## 4. 与 OpenDesign 原型的映射

OpenDesign 项目：`hive-oidc-admin`（产品原型，1440/390，亮暗，五态）。实现时：

- 列表页 → `/oauth-clients` + `DataTable`/卡片；
- 注册 Sheet → 现有 `Sheet` + `Form`；
- 详情/secret → `Sheet` + `AlertDialog` + 一次性 secret 卡片；
- 已授权应用 → 账户中心卡片列表；
- 颜色/圆角/间距只用现有 CSS 令牌，不复制原型里的硬编码值。

## 5. 测试与验收

- Go：consent list 集成测试（只返回本人、排序、无 secret）；撤销后列表消失 + userinfo 401。
- CLI：`hive oauth consents list` 生成表、JSON、未登录错误；`pnpm lint:cli`。
- Web：列表/空/错/权不足/创建成功 secret 一次性/撤销确认；`pnpm typecheck` + `pnpm test:web`。
- 生产：注册测试 client → 列表可见 → 详情轮换 secret → 撤销授权 → userinfo 401；
  截图 1440/390 亮暗。
