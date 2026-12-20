# 验收记录

## 通过

- `gofmt -l` 检查所有修改的 Go 文件，无未格式化文件。
- Server `go vet ./...` 与 CLI `go vet ./...` 通过。
- CLI `go test -race -count=1 ./...` 通过；`go run . gen --check` 通过；六平台交叉编译通过（linux/darwin/windows × amd64/arm64）。
- 新建 fresh PostgreSQL 18.7 测试库后，`TEST_DATABASE_URL=… go test -race ./... -count=1` 完成；除下方已知无关失败外，其余包全部通过（`httpapi` 含新增回调、身份重验、托管轮换、P2P timer 与传输撤销测试）。
- 新增服务端测试：第五次 claim 崩溃后耗尽转 failed 且只写一次审计；重叠 worker 旧 attempt 的 CAS/审计均不生效；custody key 轮换/不匹配 503/重加密；已移除服务的 0034 downgrade 引用清理；P2P 重复 ready 不重置 timer；会话撤销后 transfer 提交被拒绝。
- 新增 CLI 测试：同组托管密钥跨 provider 验证；serve reconnect 前重载设备凭据；`exec.Cmd.WaitDelay` 对后台子进程继承 stdout 的边界与 `exec.ErrWaitDelay` 失败；临时结果报告失败后同一 job resume 恢复且不重跑 command；bounded reconciliation 调度上限与临时错误分类。
- `hive spec check`、`hive spec lint-cli` 与 `openspec validate --strict fix-pr12-copilot-review-findings` 均通过。
- 本次变更未新增/修改 HTTP API 路径或 CLI 子命令，OpenAPI 与 CLI parity 无漂移。

## 已知无关失败

- Server 全量 `-race` 测试中，`internal/httpapi/TestOIDCPromptLoginAndMaxAge/max_age=0_forces_reauthentication` 失败（`location` 为 `/oauth/authorize/consent?...`，测试期望 `/login`）。该失败在未修改的 `HEAD` 基线 worktree 上同样复现，与本次 PR #12 复核修复无关。
- 共享开发库 `hive_go_dev` 处于历史半迁移状态（`contact_mail_seen` 缺失导致 0027 迁移失败），因此验收使用新建的干净测试库 `hive_test_fresh`，未修改共享库。

## 真实外部依赖边界

- 未真实调用 GitHub `repository_dispatch`、真实公网 Webhook 或 Hive Tunnel 回调；回调投递用可控 HTTP fake client 与数据库集成测试覆盖。
- 未执行真实 Apple 公证/签名（`xcrun notarytool`、`codesign`）与 Android SDK 签名；CLI 恢复/重试路径使用本地持久状态与 fake HTTP server 覆盖，现有签名工具集成测试仍按环境跳过/执行。
- 未实际启动 Compose/容器验证环境变量注入；已更新 `deploy/hive/docker-compose.go.yml` 与 `env.example`，并通过配置解析/校验与请求级密文测试验证 key 行为。
