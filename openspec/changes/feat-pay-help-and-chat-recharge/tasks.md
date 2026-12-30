# Tasks: feat-pay-help-and-chat-recharge

- [x] 1. 后端：迁移 0054 `chat_recharge_orders` + `points_ledger` reason `recharge`（唯一索引）
- [x] 2. 后端：`GET/PUT /api/apps/chat/recharge-config`（校验应用/回调域/回跳域/渠道绑定）+ 审计
- [x] 3. 后端：`POST /api/chat/recharge/orders`（PAY 下单、幂等、checkoutUrl）+ `GET /api/chat/config` 下发 recharge
- [x] 4. 后端：`POST /api/chat/recharge/pay-webhook`（raw 路由、perpay:webhook:v1 验签、金额/状态校验、
      锁内入账一次、ACK）：`pay.Store.WebhookSigningSecret` 导出
- [x] 5. 后端：审计/事件/标签（`chat.recharge.*`）与审计 meta 白名单
- [x] 6. 网关：收银台页对配置 `return_url` 的订单显示「返回商户」链接（`/checkout/{token}/return`）
- [x] 7. CLI：`hive chat recharge get|set`、`operations_generated.go`、OpenAPI 重生成与 `spec check`
- [x] 8. Web：`PayHelpDialog` + `PayNav` 帮助入口 + 测试
- [x] 9. Web：`ChatRechargeCard`（/apps/chat）+ API/hooks + 测试
- [x] 10. chat 客户端：账号弹窗充值入口/积分包选择/跳转收银台/回跳刷新/SSE 刷新 + 探针
- [x] 11. 测试：Go 单测（配置校验、下单+回调入账+负例、迁移、网关返回链接）、Web 单测全部通过
- [ ] 12. 独立复核（子代理 VERDICT: MERGE）
- [ ] 13. 部署 Hive（migrate 0054）与 chat 静态包；生产配置 FDE2E-Chat 应用回调域/回跳域 + 启用充值
