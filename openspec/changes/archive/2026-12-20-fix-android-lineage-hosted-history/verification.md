# 验收记录

## 通过

- `gofmt -l` 无未格式化文件；`go vet ./...` 通过。
- CLI `go test -race ./... -count=1` 全部包通过。
- 新增 `TestServiceKeyRotateLineageAcceptsExpiredHostedHistoricalKey`：使用真实 `apksigner rotate` 构建 lineage，过期且托管（原 provider 不同）的历史根证书 + 同组托管的新目标 key，完整执行 `hive service key rotate --lineage` 并断言轮换请求包含完整历史 key ID。
- `openspec validate --strict` 与归档后 `openspec validate --archived` 通过。

## 验证边界

- 本机存在 JDK keytool 与 Android SDK apksigner，该测试未跳过，已实际执行通过。
- 服务端历史 key 校验（`validateHistoricalAndroidSigningKey`）与数据库触发器已允许过期及 `hive_encrypted`，本次无需修改。
