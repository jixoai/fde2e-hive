# 验收记录

## 通过

- `gofmt -l` 检查所有修改的 Go 文件，无未格式化文件；`git diff --check` 通过。
- CLI `go vet ./...` 与 `go test -race -count=1 ./...` 通过。
- Server `go vet ./...` 通过；PostgreSQL 下 `internal/db` 与 `internal/httpapi` 的 `-race` 全量包测试通过。
- 新增迁移 0034 的升级、回滚与跨提供端服务约束测试通过，回滚会安全停用依赖跨设备托管密钥的服务。
- 回调测试覆盖 GitHub dispatch、HMAC、私网拦截、重定向、退避、Tunnel 类型/归属/变更校验、脱敏与审计。
- 密钥测试覆盖 Android/Apple 托管、口令与密文检查、同组授权拉取、跨组/跨账号拒绝、指纹与有效期核验、撤销清除和跨提供端服务注册。
- Apple PKCS#12 测试拒绝私钥与证书不匹配的载荷，并验证钥匙串导入时口令仅经标准输入传递，不出现在进程参数中。
- CLI 在创建密钥元数据前拒绝超过 512 KiB 的托管文件及格式无效的解锁口令。
- 六平台 CLI 交叉编译通过，目标为 `linux/amd64`、`linux/arm64`、`darwin/amd64`、`darwin/arm64`、`windows/amd64`、`windows/arm64`。
- `hive spec emit`、`hive spec check`、`hive spec lint-cli`、`cli gen --check` 通过；两个 OpenSpec strict validation 均通过。

## 已知无关失败

- Server `go test -race -count=1 ./...` 中，`server/internal/contact/TestInboundForwardsExternalMail` 仍因固定断言期望日期 `2026-12-17`、实际邮件时间为 `2026-12-18` 而失败。该测试与 Issue #11 实现无关，相关实现范围内的 `internal/db` 和 `internal/httpapi` 包测试均通过。
