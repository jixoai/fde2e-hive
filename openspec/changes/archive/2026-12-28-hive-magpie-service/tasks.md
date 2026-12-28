# Tasks

- [x] 1.1 后端：迁移 `0032_magpie_service.sql`（服务/分组/用户绑定/chat 会话）+ sqlc 查询
- [x] 1.2 后端：Magpie 客户端扩展（caller keys CRUD / concurrency-key / limit-key / copy-key）
- [x] 1.3 后端：`/api/apps/magpie/services|groups|bindings|accounts|balances/grant` 管理员 API（加密、掩码、审计脱敏）
- [x] 1.4 后端：`/api/chat/auth/*`、`/api/chat/config`、`/api/chat/key/ensure`（独立 Bearer 会话、CORS、origin guard）
- [x] 1.5 后端：移除 `/api/apps/chat/config` 与 `/api/chat/public-config` 的共享 API Key 字段
- [x] 1.6 Go 单测：fake Magpie 服务（并发批量、余额分发、首次绑定/幂等/双用户隔离/脱敏/CORS）
- [x] 1.7 OpenAPI + CLI：chat 投影调整、新增 magpie 操作投影与 CLI 命令/单测；spec emit/check、gen --check
- [x] 1.8 控制台：`/apps/magpie` 管理页（四标签）与 `/apps/chat` 适配 + 导航/路由/API/hooks/单测
- [x] 1.9 chat 客户端：Hive 登录弹窗、账号/余额弹窗、Welcome 登录引导、运行时配置改用登录者专属 Key
- [x] 1.10 部署 Hive 与 chat 静态站，生产配置默认 Magpie 实例（fde2e.aiweb.xin）并验证登录/首次绑定/网关调用
- [x] 1.11 OpenSpec 校验、归档与提交推送
