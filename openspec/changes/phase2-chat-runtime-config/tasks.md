# Tasks

- [x] 1.1 后端：`chatStoredConfig` 改存 `magpieServiceId` + `showModelSelector`；新增 `chatResolveGatewayServiceFrom`/`chatRequireMagpieService`/`chatBoundServiceID`；PUT `/api/apps/chat/config` 校验服务存在且启用，GET 返回 `magpieServiceId`/`magpieServiceName`/只读 `baseUrl`；`/api/apps/chat/test` 改 `magpieServiceId` + 临时 `apiKey`；`/api/chat/public-config` 与 `/api/chat/config` 的 `config.baseUrl` 由生效服务派生、`showModelSelector` 下发；无可用服务时 `enabled:false`
- [x] 1.2 后端：Magpie 服务被 chat 配置绑定时拒绝停用/删除（409）；`/api/chat/key/ensure` 首次绑定使用 chat 配置的服务（未配置回退默认启用服务），并同步 `SetKeyOff(balance<=0)`
- [x] 1.3 后端：零余额 off-key 语义覆盖 `chatEnsureUserKey`（首次创建，失败删除 orphan）、`updateMagpieBinding`（失败回滚 concurrency/cost/off）、`grantMagpieBalances`（单项失败与事务失败回滚 cost/off）
- [x] 1.4 测试：Go `apps_chat_test.go`/`apps_magpie_test.go` 覆盖绑定/派生/回退/409/off-key；`go test ./internal/httpapi -run 'TestChat|TestMagpie'` 通过
- [x] 1.5 控制台 `/apps/chat`：启用服务下拉 Select + 只读派生 baseUrl + `showModelSelector` Switch；无可用服务提示去 Magpie 页配置；单测 7 项新增/更新通过
- [x] 1.6 CLI `hive chat config get|set|test`：`--magpie-service-id`、`--show-model-selector` 取代 `--base-url`；生成表与 OpenAPI 重生成一致
- [x] 1.7 OpenAPI `spec emit` / `cli gen` 重生成，`spec check`、`cli gen --check`、`lint:cli` 通过

## 审查门禁（三轴独立子代理，P0/P1 清零才可勾完成）

- [ ] A 安全红队：绑定/派生/off-key 写路径与回滚、审计脱敏、409 绑定保护、无服务 fail-closed
- [ ] B 功能与链路红队：模型选择器开关、Magpie 绑定配置、chat key ensure 派生服务、CLI/Web 投影
- [ ] C 视觉与设备红队：`/apps/chat` 页面（Select/Switch/五态/移动端）、E2E 截图报告

> 证据路径：`.agents/reports/` / `evidence/`（由归档前补齐）；审查禁用 Codex，只用独立子代理。
