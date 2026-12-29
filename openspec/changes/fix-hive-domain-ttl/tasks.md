# Tasks

- [x] 1.1 `domains.go` 创建/更新 ttl 校验改为 600–86400，错误信息「ttl 须在 600–86400 秒」；OpenAPI doc 描述同步。
- [x] 1.2 `alidns.go` 错误映射增加 `QuotaExceeded.TTL` / `InvalidTTL` → 「TTL 取值不合法（600–86400 秒）」。
- [x] 1.3 CLI `domains records create|update --ttl` 校验 600–86400 并更新 help 文案。
- [x] 1.4 测试：合法边界、非法 599/86401、上游 QuotaExceeded.TTL 固定文案；更新既有 ttl 300 夹具为合法值；`go test` 相关包通过。
- [x] 1.5 文档与规格：README、docs/cli-parity、domain-management spec delta；`hive spec emit` / `spec check` / CLI 覆盖测试通过。
