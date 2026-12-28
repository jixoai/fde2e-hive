# phase2-chat-runtime-config

## Why

Owner 2026-12-28 第二阶段需求 #1 / #3 / #6：

1. 聊天页需要能整体隐藏模型选择器（`showModelSelector`），面向只给固定模型的酒店/员工端场景。
2. Chat 运行时网关地址不应由管理员手填为任意 URL——应绑定到已启用的 Magpie 服务，
   派生 `baseUrl` 与登录者专属 Magpie Key 的 baseUrl 保持同源，避免“配置指向网关 A、用户 Key 在网关 B”。
3. 余额为 0 仍能聊天：Hive 已确认 chat 使用登录者本人专属 Magpie Key，但 Magpie 的 total cost cap
   只按“已结算 cost + 在途预留成本”拒绝，极小首请求预留低于上限仍放行。Hive 侧修复：余额为 0 时
   必须把 Magpie Key 置为 off（`SetKeyOff(true)` / off-key），余额 > 0 时 on-key 并保留正数 cost 上限。

## What Changes

1. **模型选择器开关**：`chatStoredConfig` / 管理 GET+PUT DTO / `chatPublicConfigBody` /
   `chatRuntimeConfigDTO`（`/api/chat/config` 的 `config`）新增布尔 `showModelSelector`
   （默认 true；旧 stored JSON 缺字段仍为 true）；管理 UI `/apps/chat` 新增 Switch；
   CLI `hive chat config set --show-model-selector`；`get` 表格显示 SHOWMODELSELECTOR。
2. **默认网关绑定 Magpie 服务**：`chatStoredConfig` 从 `baseUrl` 改为 `magpieServiceId`；
   PUT 校验 Magpie 服务存在且已启用（否则 400）；GET 返回 `magpieServiceId` + 只读派生 `baseUrl`
   + 可选 `magpieServiceName`；解析函数 `chatResolveGatewayService` 优先配置的启用服务、否则回退
   默认启用服务、无可用服务返回明确 503；`/api/chat/public-config` 与 `/api/chat/config` 的
   `config.baseUrl` 由此派生；首次绑定专属 Magpie Key 使用同一解析出的服务；Magpie 服务被 chat
   配置绑定时拒绝停用/删除（409）；`/api/apps/chat/test` 输入改为 `magpieServiceId`（可空用已保存/默认）
   + 临时 `apiKey`；管理 UI 改为启用服务下拉 + 只读派生 baseUrl；CLI `set --magpie-service-id`、
   `test --magpie-service-id` 取代 `--base-url`。无旧兼容层（alpha 阶段），旧 stored JSON 的 `baseUrl` 忽略。
3. **零余额 off-key 语义**：所有写路径在 `SetTotalCostLimit` 之后按目标余额同步 `SetKeyOff`：
   - `chatEnsureUserKey` 首次创建：AddCallerKey → SetConcurrency → SetTotalCostLimit →
     余额 ≤ 0 时 SetKeyOff(true)；任一步失败删除 orphan（现有 removeOrphan 扩展）；
   - `updateMagpieBinding`：SetConcurrency → SetTotalCostLimit → SetKeyOff(newBalance<=0)；
     失败回滚旧 concurrency / cost / off（off 由 oldCents<=0 推导）；
   - `grantMagpieBalances`：每个目标 SetTotalCostLimit → SetKeyOff(next<=0)；DB tx 失败回滚
     cost 与 off（由 previousCents<=0 推导）。
4. **OpenSpec / OpenAPI / CLI**：OpenAPI 契约与 CLI 操作投影重新生成；补/改 Go、web、CLI 测试。

## Non-goals

- 未为生产数据写迁移脚本（无新迁移；主代理部署后通过既有 admin binding API 触发余额同步/off-key）。
- 不改动 `chat_auth.go` 的登录/会话/吊销逻辑（由并发 auth 子代理负责）；仅改其中 chat 运行时配置与
  `chatEnsureUserKey` 的网关服务解析与零余额 off-key 部分。
- 不做旧 stored JSON 的迁移/兼容层；仅缺字段默认 true。
