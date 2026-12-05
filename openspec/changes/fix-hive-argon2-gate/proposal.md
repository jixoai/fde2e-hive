# Proposal: fix-hive-argon2-gate

## Why

`feat-hive-mail-hardening` 2.3 只把「登录 + 邮箱自助改密」纳入共享 argon2 闸门
`api.passwordVerify`（容量 1，等待 10s）。独立复核与 issue #7 发现改密、注册、邮箱验证码
重置、管理员建号/重置等请求路径仍直接调用 `auth.HashPassword` / `auth.VerifyPassword`。
argon2id 单次约 19 MiB，而生产 api 容器 `mem_limit: 48m`、`GOMEMLIMIT=24MiB`；
并发请求可在闸门外叠加哈希，仍有 OOM 风险。

## What Changes

- 所有**请求路径**的 argon2 哈希与校验统一经过 `api.passwordVerify` 闸门：
  - 登录（已覆盖）、邮箱自助改密（已覆盖）；
  - 注册（密码/邮箱验证码注册）、浏览器自助改密；
  - 邮箱验证码重置密码；
  - 管理员创建账号、创建子账号、重置初始密码。
- 提供 `api.hashPassword(ctx, ...)` / `api.verifyPassword(ctx, ...)` 封装；管理端
  `accountPasswordHash` 改为方法并接收 context。
- 闸门占用时统一返回 429 `E_RATE_LIMITED` + `Retry-After: 1`，不无限堆积 goroutine；
  不改变登录/邮箱重置现有的 429 语义。
- 普通单测无法覆盖 48MiB 压测；用闸门占用注入测试验证每个新调用点都走闸门，并保留
  `-race` 并发测试。

## Impact

- `server/internal/httpapi/auth_flows.go`、`auth_email.go`、`accounts.go`、
  `accounts_sub.go`、`auth.go`（封装），以及对应测试。
- 管理员建号/重置在闸门繁忙时会新增 429 响应；正常低并发无行为变化。
- 不改变 API 形状、OpenAPI 或前端。

## Non-goals

- 不调整 argon2id 参数（仍为 OWASP 基线 m=19456,t=2,p=1）。
- 不把 `dummyPasswordHash()` 的包初始化哈希纳入请求闸门（启动期单线程，仅一次）。
- 不抽取 auth worker、不改 48MiB 容器限制。
