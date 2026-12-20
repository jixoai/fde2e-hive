## 1. Lineage 历史 key 校验

- [x] 1.1 `installAndroidSigningLineage` 历史项匹配接受同组 `hive_encrypted` 托管 key。
- [x] 1.2 历史项允许已过期证书，使用允许过期历史证书的本地验证函数；新目标 key 仍要求未过期。
- [x] 1.3 新增 `hive service key rotate --lineage` 回归测试：过期托管历史根 + 托管新目标 key。

## 2. 验收

- [x] 2.1 运行 CLI 受影响测试、`go test -race ./...`、`go vet`、`gofmt` 与 OpenSpec strict validation。
- [x] 2.2 记录验证结果并归档 change。
