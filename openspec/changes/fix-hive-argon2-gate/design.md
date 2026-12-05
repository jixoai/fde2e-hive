# Design: fix-hive-argon2-gate

## 现状

`api.passwordVerify chan struct{}`（容量 1）只被 `login`、`verifyDummyPassword`、
`mailResetOwnPassword` 使用。其余请求路径直接调用 `auth.HashPassword`/`VerifyPassword`：

- `auth_flows.go:246`（注册密码）、`:373`（邮箱验证码注册）、`:473/:483/:487`（改密）；
- `auth_email.go:473`（邮箱验证码重置）；
- `accounts.go:631`（管理员建号/重置，经 `accountPasswordHash`）；
- `accounts_sub.go:236`（创建子账号）。

`dummyPasswordHash()` 在包初始化时调用一次 `HashPassword`，属于启动期，不入闸门。

## 方案

1. 在 `auth.go` 增加 `hashPassword(ctx, password) (string, error)`，内部
   `acquirePasswordVerify` + defer release，调用 `auth.HashPassword`。
2. 保留并复用 `verifyPassword(ctx, password, encoded)`；所有直接 `VerifyPassword` 调用点
   改为 `a.verifyPassword` 或显式 acquire。
3. `accountPasswordHash` 改为 `(a *api) accountPasswordHash(ctx, password) (string, error)`，
   内部走 `a.hashPassword`；调用点 `adminCreateAccount`、`adminResetInitialPassword`、
   `createSubAccount` 传入 ctx。
4. 闸门 busy 复用 `passwordVerifyBusyError(...)`（429 + `Retry-After: 1`）；调用点若签名
   只返回 `*apierr.Error`，改为返回 `error`，保持 huma 头可写入。
5. 测试：在测试 env 中预占 `passwordVerify` 槽，逐一调用新接入的 handler，断言 429
   `E_RATE_LIMITED` 且没有写入/哈希发生；再加一个并发测试证明同时在途的哈希不超过容量。

## 取舍

- 统一封装而不是在 handler 里重复 acquire：避免遗漏和 release 泄漏。
- 不为管理员接口做“排队等待”特例：交互式请求统一 429 + Retry-After，重试由调用方决定。
- 不把闸门容量做成配置项：当前 48MiB 容器下容量 1 是安全默认；未来如需并发再单独立项。
