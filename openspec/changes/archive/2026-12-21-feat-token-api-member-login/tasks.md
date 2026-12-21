# Tasks: feat-token-api-member-login

## 1. 实现

- [x] 1.1 迁移 `server/db/migrations/0030_token_api_members.sql`（kind/member_account_id/唯一索引/token_api_member_tokens）并应用测试库
- [x] 1.2 DTO 扩展 `kind`/`member` 与 LEFT JOIN accounts（username/display_name），全部扫描/调用点更新
- [x] 1.3 成员管理端点（list/create/get/update/revoke/restore/delete/devices-delete）+ 审计 + scope/owner/admin 边界
- [x] 1.4 公共成员登录 `POST /api/token-api/member/login`（publicAPIPaths、登录安全语义、席位绑定、hm_ 令牌、审计）
- [x] 1.5 WS 成员分支（memberToken、welcome kind/member、设备 secret 校验、closeAccount 匹配 memberAccountID）
- [x] 1.6 reveal 成员 400；codes 专属端点仅 guest；模板批量应用接受 member access id
- [x] 1.7 CLI `hive token-api members ...` 子命令与测试、README、OpenAPI/生成表刷新

## 2. 测试

- [x] 2.1 Go 成员治理/隔离/管理员测试、登录安全测试、scope 测试
- [x] 2.2 Go WS 成员全链路（welcome/seats/config/service/usage/revoke/restore/unbind/封禁/伪造过期令牌/secret）+ guest 回归
- [x] 2.3 `go vet ./...`、`go test ./internal/magpie -count=1`、`go test ./internal/httpapi -run 'TestTokenAPI|TestSecurity' -count=1`
- [x] 2.4 `pnpm api:spec:check`、`pnpm lint:cli`、`cd cli && go run . gen --check`、CLI 测试

## 3. 审查门禁（交付前由主会话填证据）

- [ ] 3.1 A 安全红队（独立子代理）：越权/成员密码/令牌泄露/WS 绕过/跨账号
- [ ] 3.2 B 功能与链路红队（独立子代理）：成员启用→登录→WS→模板/席位/用量→注销/解绑/封禁
- [ ] 3.3 C 前端/CLI/规格一致性核对（独立子代理）
