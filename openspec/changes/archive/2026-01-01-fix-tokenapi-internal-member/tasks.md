# Tasks: fix-tokenapi-internal-member

## S. 规格契约

- [x] S1 `openspec/specs/token-api/spec.md` 更新成员账号直接登录与成员启用映射要求：human-only；internal human 管理员启用无需组织关系；external 仍需有效组织成员；agent 拒绝
- [x] S2 增加「管理员启用的内部 human 成员」场景（login 200 + WS welcome；internal agent 不可启用）

## C. 核心

- [x] C1 `tokenapi_members.go` 新增 `tokenAPIMemberAccountAllowed`；登录门改用 helper，保留 `org_membership_invalid` 审计与可读错误
- [x] C2 `tokenapi_ws.go` 成员 WS 门改用 helper，保留 `org_membership_invalid` 错误码
- [x] C3 `tokenAPICreateMember` 统一拒绝 `actor_kind != "human"` 目标（管理员与非管理员）
- [x] C4 `tokenapi_members_test.go` 新增 `TestTokenAPIMemberInternalHumanAccountLoginAndWS`；agent 创建返回 400

## V. 验证与收尾

- [x] V1 `cd server && go test ./internal/httpapi -run 'TestTokenAPI' -count=1`（隔离库）通过
- [x] V2 `go build ./cmd/hive` 通过；全包 `go test ./internal/httpapi` 仅既有无关用例 `TestChannelSSEMultiFrameHeartbeatDisconnect`（SSE 心跳时序）失败，TokenAPI 相关回归全绿
- [ ] V3 独立子代理复核（P0/P1=0）：本机子代理 API `127.0.0.1:18899` 拒绝连接，两次启动均失败；已人工逐行复核 diff（human-only + internal human 免组织 + external 组织门不变）
- [x] V4 提交推送子仓、部署 Hive 生产（go-202701011312，二进制 sha256 与本地构建一致）并验证 healthz 200 / 容器 healthy

## 归档记录（2027-01-01）

- 提交 `76d994c` 推送至 origin/main；生产镜像 `fde2e/hive:go-202701011312` 部署，`fde2e-hive-api/dataplane/pay` 均 healthy，`https://hive.fde2e.com/healthz` 与 `https://account.fde2e.com/healthz` 200。
- 验证：`go test ./internal/httpapi -run 'TestTokenAPI'` 通过；`go build ./cmd/hive` 通过；`go run ./cmd/hive spec check` OK。
- 生产数据核对：2 条 active member access 的成员账号为 internal human（无组织关系），修复后满足 `tokenAPIMemberAccountAllowed`。
