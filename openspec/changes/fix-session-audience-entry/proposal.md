# fix-session-audience-entry — 双入口会话受众不匹配视为未登录

## 背景

2026-12-31 生产事故：`hive.fde2e.com` 上残留旧登录（拆域前）留下的 host-only `hive_session`
Cookie，其会话受众为 `accounts`。`/api/auth/me` 是双入口共用接口返回 200，SPA 守卫据此认为
已登录并渲染控制台；而所有 `/api/admin/*` 调用返回 403「管理接口只接受 hive 管理端会话」，
控制台大量页面显示「加载失败 … 检查网络或稍后重试。」。

根因：`/api/auth/me` 不告知前端当前会话属于哪个 host 受众，双入口守卫无法区分跨入口会话。

## What Changes

- `/api/auth/me` 响应新增 `sessionAudience`（`accounts` | `hive` | `null`）；机器凭据（API 令牌）
  无 host 受众，返回 `null`；`/api/auth/me` 对跨入口会话仍返回 200 供前端判定。
- 前端双入口守卫（`RequireAuth`、`RedirectIfAuthenticated`、`HiveLoginPage`）按入口校验受众：
  hive 入口要求 `hive`、accounts 入口要求 `accounts`；不匹配视为未登录并跳对应入口登录页
  （hive 入口 `/login?redirectTo=<当前 hive URL>` 经 accounts 登录与授权确认换取 hive 受众会话），
  不渲染控制台或满屏错误。
- `server/docs/contract.md` §4.2 补 `sessionAudience` 字段与入口判定说明。

## 非目标

- 不改后端受众门（`enforceSessionAudience`）与 `sessions.audience` 语义。
- 不自动签发 SSO（仍刚性经 accounts 登录 + 授权确认页「允许」换 `sso_code`）。
- 不新增端点，不改 `/api/auth/me` 之外接口的鉴权主体。

## 验收

- 后端：`/api/auth/me` 对 accounts / hive 浏览器会话返回对应 `sessionAudience`，机器凭据为 `null`；
  `go build ./...`、`go vet ./...`、`gofmt -l .` 空、`spec emit/check/lint-cli`、`cli gen --check` 绿；
  新增 Go 测试在临时库通过（含生产复现：accounts 会话 `/api/auth/me` 200 但 `/api/admin/accounts` 403）。
- 前端：`pnpm typecheck`、目标 vitest 与全量 vitest 绿、`pnpm build` 绿、`vp lint` 无新增错误、
  `pnpm audit:contrast` 40 PASS；守卫/登录页用例覆盖两种入口 × 两种受众 × 缺失/`null` 的 fail-open。
- `openspec validate fix-session-audience-entry --type change --strict --json` 0 issue；独立子代理复核 MERGE。
