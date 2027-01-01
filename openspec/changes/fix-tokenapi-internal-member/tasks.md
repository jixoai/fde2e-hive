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

- [ ] V1 `cd server && go test ./internal/httpapi -run 'TestTokenAPI' -count=1`（隔离库）通过
- [ ] V2 `go test ./internal/httpapi` 相关回归与 `go build ./cmd/hive` 通过
- [ ] V3 独立子代理复核（P0/P1=0）
- [ ] V4 提交推送子仓、更新 fde2e 主仓指针、部署 Hive 生产并验证成员登录/WS 恢复
