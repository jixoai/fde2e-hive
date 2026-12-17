# dive-remote-config — Tasks

## 0. 规格与契约

- [x] 0.1 proposal / design / specs 增量落盘
- [x] 0.2 CLI 元数据与 scope 白名单登记（`cli_operations.go` / `security.go`）

## 1. 后端

- [x] 1.1 迁移 `0023_dive.sql`
- [x] 1.2 `httpapi/dive.go`：profiles/device/sync/save/offline 全部操作
- [x] 1.3 密钥 AES-256-GCM 加密 + 掩码/明文规则
- [x] 1.4 长轮询 revision 广播 + 在线窗口
- [x] 1.5 OpenAPI `spec emit` + CLI `gen` + `spec check`
- [x] 1.6 Go 契约测试 `dive_test.go`（含跨账号/跨设备隔离、密文、长轮询）

## 2. Web

- [x] 2.1 `/apps/dive` 页面（配置档 / 设备 / 编辑 / 另存副本）
- [x] 2.2 页面单测与 typecheck

## 3. 验证

- [x] 3.1 `TEST_DATABASE_URL=... go test ./... -count=1`（全绿）
- [x] 3.2 `pnpm test` / `pnpm typecheck`
- [x] 3.3 `pnpm lint:cli`（Go spec lint-cli + CLI tests）

## 审查门禁（交付前必须全勾）

- [ ] **A 安全红队**（独立子代理）：未登录/错 scope/跨账号/跨设备/密钥泄露/长轮询越权
- [ ] **B 功能与链路红队**（独立子代理）：Dive 设备注册→选档→同步→共享保存→另存副本
- [ ] **C 视觉与设备红队**（独立子代理）：Web 页四档截图与五态
- [ ] **P0/P1 清零**；P2 进 backlog
