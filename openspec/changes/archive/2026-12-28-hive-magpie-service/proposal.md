# hive-magpie-service

## Why

chat.fde2e.com 之前通过管理员在 `/apps/chat` 填写的共享 API Key 公开下发到纯前端站点，
任何访客都能在浏览器看到该 Key，存在滥用与额度不可控风险。需要把 Magpie 服务独立建模：
Hive 既管理 Magpie 实例凭据，也管理“分组（普通/VIP/SVIP）→ 用户专属 Magpie Key”的生命周期，
并由 chat 登录用户身份决定其本人专属 Key；充值即修改该 Key 的 total cost 上限。

## What Changes

1. **Hive Magpie 服务管理**：新增 `/api/apps/magpie/*` 管理员 API 与控制台 `/apps/magpie` 页：
   - 服务实例（slug/name/baseUrl + AES-256-GCM 加密存储的 Magpie Web Key，只回掩码），支持连通性测试；
   - 分组（默认迁移内置 普通组 `$0 + 4 并发`、VIP `$10 + 6 并发`、SVIP `$100 + 10 并发`），
     修改并发时调用 Magpie `concurrency-key` 批量更新组内每个用户 Key；
   - 用户专属 Key 绑定查询/调整，以及按分组或一批账号批量分发余额（`limit-key` 修改 total cost 上限，
     `mode=add` 累加 / `mode=set` 设为目标额度；$0 映射 Magpie 最小正数上限以保持禁用消费）。
2. **chat 站点登录与专属 Key**：
   - 新增 `POST /api/chat/auth/login|logout`、`GET /api/chat/auth/me`、`GET /api/chat/config`、
     `POST /api/chat/key/ensure`；chat Bearer 会话独立于 Hive 控制台 cookie 会话（只作用 `/api/chat/*`）。
   - 登录者首次使用 Magpie 时，使用 Hive 默认 Magpie 实例（迁移后配置 `fde2e.aiweb.xin`）创建专属
     gateway key（加密保存），按普通组默认并发与额度应用并返回该登录者本人的 Key 明文；幂等且按账号串行。
   - 匿名 `/api/chat/public-config` 与管理员 `/api/apps/chat/config` 不再包含或下发共享 API Key；
     chat 前端（fde2e-chat-client）增加 Hive 登录、专属 Key 绑定、余额/错误态提示。
3. **OpenAPI / CLI / 文档**：新增 Magpie 管理 CLI 命令与操作投影（`hive magpie ...`），chat 站点面为
   browser-only 投影；spec/CLI 生成表与契约一致。

## Non-goals

- 不开放 Hive 自助注册（本轮仍只支持既有 Hive 账号登录）。
- 不修改 Magpie 自身网关协议、计费或 OpenSpec 中未涉及的 Token API 模板语义。
- 不把余额上限当作产品定价（价格永不入 schema 的原则不变）。
