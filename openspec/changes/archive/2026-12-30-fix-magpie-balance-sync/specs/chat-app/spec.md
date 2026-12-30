# chat-app Specification (delta: fix-magpie-balance-sync)

## MODIFIED Requirements

### Requirement: Chat 运行时配置与专属 Magpie Key 绑定

Hive SHALL 提供 `GET /api/chat/config` 与 `POST /api/chat/key/ensure`。前者 MUST 返回运行时
配置（绑定服务派生 `baseUrl`、`showModelSelector`、按登录者分组解析的 `model`/`models`/
`groupKey`，不含 Key 明文）与当前登录者专属 Key 的掩码状态；`key.groupKey` MUST 始终出现在
响应 JSON（未绑定默认 `normal`）；`balanceCents`/`concurrency` MUST 始终出现（$0 返回 0）。首次绑定与改绑创建 Magpie Key 时 MUST 调 `quotas-key` 开启「可看额度」，失败按孤儿清理/回滚处理；`balanceCents` 为上限非余额。

#### Scenario: 不同用户互相隔离
- GIVEN 两个 Hive 用户分别登录
- WHEN 各自调用 `/api/chat/key/ensure`
- THEN 两人得到不同的 Magpie Key，数据库只存密文，`/api/chat/config` 只回掩码。

#### Scenario: $0 余额显式返回
- GIVEN 用户已绑定普通组（余额上限 0 分、并发 4）
- WHEN 调用 `GET /api/chat/config` 与 `POST /api/chat/key/ensure`
- THEN 响应 JSON 包含 `"balanceCents":0` 与 `"concurrency":4`，且 Magpie Key 被置为 off。
