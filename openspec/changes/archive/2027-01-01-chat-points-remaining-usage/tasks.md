# chat-points-remaining-usage — Tasks

- [x] 1.1 DTO 增 `usedCents`/`remainingCents`/`usageSyncedAt`；`chatPointsMe`、`chatRuntimeConfig`、`chatKeyEnsure` 填充
- [x] 1.2 `POST /api/chat/points/refresh`：本人 key → Magpie `/v1/magpie/me` → total limit `cost`/`costLeft` 换算分并写缓存；2s 节流；失败 502/503 不改缓存
- [x] 1.3 转账 confirm 按剩余校验、新上限 ≥ 已用；账本 `balance_after_cents` 用剩余；充值账本同样
- [x] 1.4 Go 单测（DTO/refresh 解析+节流+失败/转账剩余/账本）与 `go vet`、相关包 `go test`
- [x] 1.5 OpenAPI 重新生成并核对
- [x] 1.6 独立复核 + PR（不合并）— 独立复核 VERDICT: MERGE，PR #72 合入 a494c1c9，生产部署 go-202701012209
