# Tasks: fix-hive-argon2-gate

## 1. 调用点收口

- [x] 1.1 枚举所有请求路径 `HashPassword`/`VerifyPassword`，记录文件:行与归属 handler
      （`dummyPasswordHash` 启动期除外，写明理由）

      审计表（实现前 → 现在）：

      | 文件:行（改前） | handler / 用途 | 改后入口 |
      |---|---|---|
      | `auth_flows.go:246` | `authFlowRegisterOpen` 开放注册密码哈希 | `a.hashPassword` |
      | `auth_flows.go:373` | `authFlowRegisterInviteRegistration` 邀请注册（事务内） | `a.hashPassword` |
      | `auth_flows.go:473` | `authFlowChangePassword` 旧密码校验 | `a.verifyPassword` |
      | `auth_flows.go:483` | `authFlowChangePassword` 同密码二次校验 | `a.verifyPassword` |
      | `auth_flows.go:487` | `authFlowChangePassword` 新密码哈希 | `a.hashPassword` |
      | `auth_email.go:473` | `authPasswordEmailVerify` 邮箱验证码重置 | `a.hashPassword` |
      | `accounts.go:631`（经 `:338`） | `adminCreateAccount` 管理员建号 | `a.accountPasswordHash(ctx)` → `a.hashPassword` |
      | `accounts.go:631`（经 `:492`） | `adminResetInitialPassword` 管理员重置 | `a.accountPasswordHash(ctx)` → `a.hashPassword` |
      | `accounts_sub.go:236` | `createSubAccount` 创建子账号 | `a.accountPasswordHash(ctx)` → `a.hashPassword` |
      | `mail.go:460` | `mailResetOwnPassword` 邮箱自助改密（已覆盖） | 显式 acquire/release（不变） |
      | `auth.go:132` | `login` 已覆盖 | `a.verifyPassword`（不变） |
      | `auth.go:253` | `verifyDummyPassword` 已覆盖 | 显式 acquire（不变） |

      例外（不计入请求路径）：`dummy_hash.go:19` 的 `auth.HashPassword` 由
      `sync.OnceValue` 在包作用域惰性执行一次，属启动期单线程；注释已在调用点标注。
      `internal/bootstrap/*` 的 `HashPassword`/`VerifyPassword` 是运维 CLI 单进程
      启动路径（建号/同步管理员），不经过 HTTP 请求，不在本闸门范围。
      测试文件的直接调用不计入。

- [x] 1.2 `auth.go` 增加 `hashPassword(ctx, ...)` 封装；busy 统一 429 `E_RATE_LIMITED` +
      `Retry-After: 1`

      实现：`auth.go` 的 `hashPassword(ctx, password)` 走
      `acquirePasswordVerify` + `defer release`；busy 由统一映射
      `passwordVerifyBusyErrorFrom(err, msg)` → `passwordVerifyBusyError`（429 +
      `Retry-After: 1`），调用点不得降级为 400/401/500。

- [x] 1.3 接入注册（密码/邮箱验证码）、浏览器改密、邮箱验证码重置

      注册两腿均在策略/邀请码校验之后才取闸门（无效邀请码不烧 argon2，事务在 busy
      时整体回滚）；改密三次 argon2（旧密码 verify → 同密码 verify → 新密码 hash）
      各自 acquire/release，不在同一请求内长占单槽。

- [x] 1.4 `accountPasswordHash` 改为 `api` 方法并接入管理员建号/重置/创建子账号

      新签名 `(a *api) accountPasswordHash(ctx context.Context, password string) (string, error)`；
      三个调用点传 ctx 并直接返回 huma error（保留 `Retry-After`）；策略失败仍是
      400 `E_VALIDATION`。

- [x] 1.5 `grep` 审计：除启动期 dummy 与测试外，无直接 argon2 调用

      命令：`grep -rn "HashPassword\|VerifyPassword" --include="*.go" internal/httpapi/*.go | grep -v _test.go`
      剩余命中仅：`auth.go:253`（dummy 校验，闸门内）、`auth.go:265`（`verifyPassword` 内）、
      `auth.go:282`（`hashPassword` 内）、`mail.go:460`（显式闸门内）、
      `dummy_hash.go:19`（已标注的启动期例外）。

## 2. 测试与门禁

- [x] 2.1 闸门占用测试：每个新接入 handler 返回 429，未发生哈希/写入

      `server/internal/httpapi/argon_gate_test.go`（预占 `passwordVerify` 槽 + 注入
      `hashPasswordFn`/`verifyPasswordFn` 计数器，断言 429 / `E_RATE_LIMITED` /
      `Retry-After`，且 argon2 次数为 0、无账户/凭证/审计/验证码写入）：

      - `TestArgonGateRegisterOpenBusy`
      - `TestArgonGateRegisterInviteBusy`（另断言邀请码 `used_count` 未递增）
      - `TestArgonGateChangePasswordBusy`（断言不是 401 `E_INVALID_CREDENTIALS`）
      - `TestArgonGateChangePasswordSecondVerifyBusy`（第二次 verify busy 也被显式处理）
      - `TestArgonGateEmailResetBusy`（验证码未被消费/未增 attempts）
      - `TestArgonGateAdminCreateBusy`
      - `TestArgonGateAdminResetBusy`
      - `TestArgonGateSubAccountCreateBusy`

      反证（临时把调用点改回直接 `auth.HashPassword`/旧 401 分支后重跑）：上述用例
      均按预期失败（如 `busy error = 401 E_INVALID_CREDENTIALS, want 429 E_RATE_LIMITED`），
      证明测试不是空绿。

- [x] 2.2 并发测试：`-race` 下同时在途哈希不超过闸门容量

      `TestArgonGateConcurrentWritesSerialise`：3 注册 + 3 改密 + 2 管理员重置同时发起，
      断言峰值在途 argon2 == 1（≤ 容量 1）、精确调用数（hash 8 / verify 6）、结束后
      槽位无泄漏。命令：`go test -count=1 -race ./internal/httpapi/` → ok（125.3s）。

- [x] 2.3 `go test ./...`、`go vet ./...`、`hive spec check` 全绿

      - `cd server && go test -count=1 ./...` → 全部 ok（`internal/httpapi` 24.1s）
      - `go vet ./...` → 无输出
      - `go run ./cmd/hive spec check` → `spec check: OK (api/openapi.json)`
      - `go test -count=1 -race ./internal/httpapi/` → ok（125.3s）

- [x] 2.4 生产部署与 smoke：登录/注册/改密/重置低并发正常；占满槽时 429 + Retry-After
  - 生产镜像 tag `go-202612060702`；api/frps/dataplane/stalwart/pg 全部 healthy；管理员登录
    200、`/api/auth/me` 200；API 日志无 panic/ERROR。低并发登录正常；占满槽的 429
    由单测覆盖（生产不人为占槽）。

## 3. 交付

- [x] 3.1 子仓提交推送；主仓指针；部署 tag 记录
  - 子仓 `816aa23` 已推送；生产镜像 `go-202612060702`；主仓指针随本次 docs 提交同步。
- [x] 3.2 关闭 issue #7（附调用点清单与测试证据）
  - 已关闭：https://github.com/jixoai/fde2e-hive/issues/7#issuecomment-7447544604
- [x] 3.3 archive 本 change；更新 PLAN
  - 已归档为 `2026-12-06-fix-hive-argon2-gate`；主规格 `mail-hardening` 已更新；
    PLAN 的 ARGON2 行与状态块已更新。

## 审查门禁

- [x] **A 安全**：越权/租户隔离不变；闸门不可绕过；429 不泄露账号存在性
      （授权仍在 requireAdmin/requireSession 之后；busy 文案三条路径统一为「密码校验繁忙 /
      注册请求过于频繁」，不含账号信息）
- [x] **B 功能**：注册、改密、邮箱重置、管理员建号/重置、子账号创建全部走同一闸门
      （见 1.1 审计表与 2.1/2.2 测试）
- [x] **C 视觉**：本 change 无 UI 变更；跑 Web 既有测试确认无回归
      （引用最近一次 `0d8520b` 后的 Web 门禁：61 文件/592 用例全绿；本 change 未触碰前端）
