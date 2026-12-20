## 1. 服务端传输配对、租约与回退修复

- [x] 1.1 在 `server/internal/httpapi/services_transport.go` 中按 `(transferID, transport)` 隔离 `serviceHub.transfers`，并将 `leaseTokenHash` 与 `transport` 在 `joinTransfer` 持有 `pair.mu` 且关闭 `pair.ready` 之前原子写入。
- [x] 1.2 调整 `openTransfer`：将清空 `failure` 延后至同模式双端配对就绪，修复 `pair.peers` 无锁遍历竞态；扩展 `serviceTransferHasRecoverableP2PFailure` 支持 `download` 方向。
- [x] 1.3 修复 `relayServiceP2PSignals` 使用独立 `relayCtx` 及时收敛双端读协程；收紧 `relayTransfer` 拒绝发送端非预期 `MessageText` 帧；优化 `listenProvider` 跨实例下载补投间隔（低于 `servicePairTimeout`）并避免重投当前活跃下载。

## 2. 提供端并发任务隔离与密钥轮换自愈

- [x] 2.1 修复 `cli/internal/cmd/private_services_runtime.go` 中 `servePrivateServices` 的任务 worker 错误处理，单任务失败不再调用 `providerCancel()` 拆除整个提供端连接。
- [x] 2.2 在 `cli/internal/cmd/private_services_runtime.go` 与 `cli/internal/cmd/private_service_keys.go` 中支持读取 `SigningKeyRotationPending` 定义并对账恢复，使中断后的 `hive service key rotate` 可自愈核销或基于远端权威状态安全继续。
- [x] 2.3 在 `hive service use` 的 `command.Flags()` 中注册 `--idempotency-key`；在 `cli/README.md` 顶部摘要补充 `rotate-credential`。

## 3. 回归测试与验收

- [x] 3.1 补充服务端单测与 PostgreSQL 集成测试：调用端先连入上传仍校验租约、`p2p`/`ws` 不跨协议混配、下载方向可恢复 P2P 回退、WS 中继拒绝发送端文本帧、P2P 信令退出不泄漏读协程。
- [x] 3.2 补充 CLI 回归测试：并发执行中单任务失败不中断另一任务、`SigningKeyRotationPending` 状态下重跑 `hive service key rotate` 自动对账核销、`hive service use --help` 包含 `--idempotency-key`。
- [x] 3.3 运行服务端全量测试（含 `-race`）、CLI 全量测试（含 `-race`）、`go vet`、OpenAPI/CLI parity 检查与 `openspec validate --strict`，全部通过后归档本 change。
