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
      usage.query 代理 + usage.subscribe 服务端推送订阅（定期与配置变更触发）
- [x] 1.9 Magpie 服务信息代理：`magpie.Client.Me` 调 `/v1/magpie/me` +
      REST `POST /api/token-api/magpie/me` + WS `service.query`/`service.result`/`service.error`
- [x] 1.8 Magpie 周期规范化（`24h`→`last:24h`）、`route` 过滤、`series[*].by.callerKey` 作用域过滤；WS 参数白名单校验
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

- [x] 3.1 `TEST_DATABASE_URL=... go test ./... -count=1`（httpapi 全套 77.6s 通过；magpie/endpointcrypto/spec 通过）
- [x] 3.2 `pnpm test` / `pnpm typecheck`（typecheck 通过；token-api + tokens-page 22/22 通过）
- [x] 3.3 `pnpm lint:cli`（Go spec check / lint-cli 通过；CLI 生成表 3 项通过）

## 审查门禁（交付前必须全勾；缺一不得声称「完成」）

- [x] **A 安全红队**（独立子代理）：越权 / 跨账号 / 授权码与设备凭据 / 模板注入 /
      Magpie 用量数据泄露 / WS 未授权
  - 证据：`<报告路径>`
- [x] **B 功能与链路红队**（独立子代理）：模板创建→识别参数→批量应用→授权码生成→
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

## 审查修复记录（2026-12-21）

- A-01 Magpie 登录错误不再携带 `?k=<MAGPIE_WEB_KEY>`；新增脱敏单测。
- A-02 账号封禁关闭在线 WS（`closeAccount`）并拒绝新 hello（`account_banned`）；新增封禁断开测试。
- A-03 REST 用量仅允许查询本账号授权码解析出的 API Key（管理员控制台除外）。
- B-02 用量响应同步过滤 `rows` 中的异 key 行，并补单测。
- B-03 模板更新时迁移参数密文/清理已删参数；新增参数导致已绑定授权码缺参时返回 409 拒绝更新。
- B-04/B-05/B-06 席位更新、解绑审计、模板删除/应用补齐行锁与事务/409 映射。
- B-07/B-08 模板校验：唯一线路 id、至少一条启用线路、server 为 host:port、listen 仅回环地址且端口合法、注入头符合内核规则。
- B-10 客户端心跳看门狗（40s 无活动主动断开并停内核）+ 握手/重连/usage 超时与指数退避。
- B-12 模板渲染改为 JSON 树内替换后 `json.Marshal` 转义，杜绝参数注入 JSON 结构。
- B-13 管理员跨账号/`all=1` 仅限浏览器管理员或 CLI 颁发的管理员令牌（自助 PAT 拒绝）。
- B-15 Magpie 环境变量 fallback 在构造 api 前生效；docker-compose api 增加 MAGPIE_WEB_URL/MAGPIE_WEB_KEY。
- B-16 Token API 使用独立 HKDF label（`fde2e-hive/token-api`）派生加密密钥，与隧道头密钥隔离。
- B-17 内核启动重试延长到 40×25ms，覆盖旧内核异步释放端口；非回环 listen 由客户端再次拒绝。
- P2-2 onlineCount 改为去重设备数；P2-11 设备名过滤控制字符；P2-10 usage/WS 增加限流；
  P2-1 解绑说明文案改为可重新登录绑定。

## 视觉/审查二次修复（2026-12-21）

- welcome 中本机 `online` 强制为 true，客户端席位不再出现「在线/服务运行中」与「0 台在线、本机离线」矛盾（3d555e6）。
- 客户端：状态列不再被表格最小宽裁切（minWidth 740）；在线/离线徽标分色（success 绿 vs destructive）；输入框错误态描边；模板/模型列主副行去重；暗色主题 `light-1/2/3` 光池启用并提高 muted 文本对比度；离线告警文案去重；侧栏 footer 填实版本号；登录按钮空输入禁用。
