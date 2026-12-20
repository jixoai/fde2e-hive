# token-api-service — Tasks

## 0. 规格与契约

- [x] 0.1 proposal / design / specs 增量落盘
- [x] 0.2 CLI 元数据（`cli_operations.go`）与 token scope 白名单（`security.go`）登记

## 1. 后端

- [x] 1.1 迁移 `0029_token_api.sql`（templates / codes / devices）
- [x] 1.2 `internal/magpie` 客户端 + 单测（login、caller-key 匹配、用量代理过滤）
- [x] 1.3 `httpapi/tokenapi.go`：模板参数识别/CRUD、授权码 CRUD/revoke/restore/reveal、
      设备列表/解绑、批量应用模板
- [x] 1.4 `httpapi/tokenapi_ws.go`：WebSocket 握手/hello/席位广播/配置推送/撤销断开/
      usage.query 代理
- [x] 1.5 config/env：`MAGPIE_WEB_URL` / `MAGPIE_WEB_KEY` 接入 `config.Load` 与 `main.go`
- [x] 1.6 OpenAPI `spec emit` + CLI `gen` + `spec check` + `spec lint-cli`
- [x] 1.7 Go 契约测试 `tokenapi_test.go`（跨账号、scope、模板参数校验、批量应用、席位上限、
      WS 绑定/广播/断开、Magpie 用量结构）

## 2. Web 控制台

- [x] 2.1 `/apps/token-api` 页面：授权码列表/创建/席位修改/注销/设备详情，模板列表/编辑
      （自动识别参数字段），批量应用对话框（逐授权码填写参数）
- [x] 2.2 API 客户端类型与 scope 字典（`tokenapi:read` / `tokenapi:write`）
- [x] 2.3 页面单测、typecheck、`pnpm test`

## 3. 验证

- [ ] 3.1 `TEST_DATABASE_URL=... go test ./... -count=1`
- [ ] 3.2 `pnpm test` / `pnpm typecheck`
- [ ] 3.3 `pnpm lint:cli`（Go spec lint-cli + CLI tests）

## 审查门禁（交付前必须全勾；缺一不得声称「完成」）

- [ ] **A 安全红队**（独立子代理）：越权 / 跨账号 / 授权码与设备凭据 / 模板注入 /
      Magpie 用量数据泄露 / WS 未授权
  - 证据：`<报告路径>`
- [ ] **B 功能与链路红队**（独立子代理）：模板创建→识别参数→批量应用→授权码生成→
      WS 连接绑定→席位可见→配置下发→注销断开→用量查询
  - 证据：`<报告路径>`
- [ ] **C 视觉与设备红队**（独立子代理）：375×667 / 390×844 / 768×1024 / 1440×900 四档截图；
      五态（加载/空/错/权限不足/成功）齐备
  - 证据：`<报告路径>`
- [ ] **P0/P1 清零**；P2 进入 backlog
- [ ] 缺陷分级表已回填

## 验收

- [ ] 相关单测 / 脚本输出已贴报告（命令 + 退出码 + 关键行）
- [ ] E2E HTML 图文报告（脚本生成）
- [ ] 规格变更已回写 change
