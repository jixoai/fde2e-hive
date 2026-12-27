# Tasks

- [x] 1.1 后端：settings 加密配置、管理员 GET/PUT/测试接口、审计脱敏
- [x] 1.2 后端：匿名 `/api/chat/public-config` + CORS 白名单 + `OPTIONS` 预检 + `no-store`
- [x] 1.3 Go 测试：掩码/加密/审计脱敏/启用校验/测试接口/公开下发与来源白名单
- [x] 1.4 OpenAPI 与 CLI 投影：`hive chat config get|set|test`（admin）实现 + 单测；`spec emit/check/lint-cli` 与生成表一致
- [x] 1.5 控制台 `/apps/chat` 管理员页 + 导航/路由/API/hooks/单测
- [x] 1.6 部署 Hive（`deploy-go.sh`）并验证生产 `/api/chat/public-config` CORS 与 `/apps/chat` 页面（测试连接返回 48 模型；未替 Owner 写入/公开其 API Key）
- [x] 1.7 OpenSpec 校验并归档
- [x] 1.8 复核修复：CLI chat 命令实现与测试；`/api/apps/chat/test` 外呼走 netguard（防 SSRF）；重新部署
