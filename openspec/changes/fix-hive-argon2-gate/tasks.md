# Tasks: fix-hive-argon2-gate

## 1. 调用点收口

- [ ] 1.1 枚举所有请求路径 `HashPassword`/`VerifyPassword`，记录文件:行与归属 handler
      （`dummyPasswordHash` 启动期除外，写明理由）
- [ ] 1.2 `auth.go` 增加 `hashPassword(ctx, ...)` 封装；busy 统一 429 `E_RATE_LIMITED` +
      `Retry-After: 1`
- [ ] 1.3 接入注册（密码/邮箱验证码）、浏览器改密、邮箱验证码重置
- [ ] 1.4 `accountPasswordHash` 改为 `api` 方法并接入管理员建号/重置/创建子账号
- [ ] 1.5 `grep` 审计：除启动期 dummy 与测试外，无直接 argon2 调用

## 2. 测试与门禁

- [ ] 2.1 闸门占用测试：每个新接入 handler 返回 429，未发生哈希/写入
- [ ] 2.2 并发测试：`-race` 下同时在途哈希不超过闸门容量
- [ ] 2.3 `go test ./...`、`go vet ./...`、`hive spec check` 全绿
- [ ] 2.4 生产部署与 smoke：登录/注册/改密/重置低并发正常；占满槽时 429 + Retry-After

## 3. 交付

- [ ] 3.1 子仓提交推送；主仓指针；部署 tag 记录
- [ ] 3.2 关闭 issue #7（附调用点清单与测试证据）
- [ ] 3.3 archive 本 change；更新 PLAN

## 审查门禁

- [ ] **A 安全**：越权/租户隔离不变；闸门不可绕过；429 不泄露账号存在性
- [ ] **B 功能**：注册、改密、邮箱重置、管理员建号/重置、子账号创建全部走同一闸门
- [ ] **C 视觉**：本 change 无 UI 变更；跑 Web 既有测试确认无回归（或引用最近一次 592 用例绿）
