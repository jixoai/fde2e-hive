# 验收记录

- `go test ./internal/contact -count=1` 在全新 PostgreSQL 测试库通过。
- `go test ./... -count=1` 在全新 PostgreSQL 测试库通过，含 PR #12 CI 使用的 `TestInboundForwardsExternalMail`。
- OpenSpec strict validation 通过。
