## Why

PR #12 复核发现了 4 个影响并发可靠性、传输安全租约校验与密钥轮换恢复的 P1 缺陷，以及若干 P2 问题：

1. 提供端事件循环在任意单个任务 worker 返回错误时直接取消 `providerCtx` 并断开连接，连坐中断同机并发运行的长任务（例如 Apple 公证）和其他 `command` 任务，并因防重放策略导致被打断的 `command` 任务永久失败。
2. 服务端 `openTransfer` 在 `joinTransfer` 关闭 `pair.ready` 之后才写入 `pair.leaseTokenHash`，当调用端先连入并被唤醒时，会以空租约哈希启动中继/信令，绕过上传执行租约校验。
3. 签名密钥轮换一旦写入本地 `SigningKeyRotationPending = true` 后遇到断网或落盘失败，重试 `hive service key rotate` 会被 `readLocalServiceDefinition` 拦截而无法进入对账恢复路径，导致本地服务永久卡死。
4. `serviceHub` 仅按 `transferID` 聚合传输对且在配对前清空数据库 `failure`，在 P2P→WS 回退切换窗口期内可能把 `p2p` 与 `ws` 连接错配到同一传输对；同时下载路径的可恢复 P2P 失败判定未覆盖 `direction='download'`，且 `relayServiceP2PSignals` 读协程退出、多实例下载补投间隔、`pair.mu` 锁保护、WS 文本帧处理与 CLI 文档/参数声明仍存在小缺口。

## What Changes

- **提供端任务失败隔离**：单任务失败（普通命令失败、输入/签名校验失败、Apple 公证暂挂等）不再取消 `providerCtx` 或断开监听连接，仅记日志并清理该任务调度占位；仅控制面断连、事件队列溢出或租约/连接不可恢复异常时才触发重连。
- **传输配对与租约竞态修复**：
  - `serviceHub.joinTransfer` 强制按 `(transferID, transport)` 隔离传输对，并在持 `pair.mu` 且关闭 `pair.ready` 之前原子写入 `leaseTokenHash` 与 `transport`，避免空租约哈希与 `p2p`/`ws` 跨协议混配。
  - `openTransfer` 将清除可恢复 `failure` 的写库动作延后到双端同模式配对就绪后（并在回退路径保留并发安全）；在释放/关闭对端连接时持 `pair.mu` 复制快照。
  - `serviceTransferHasRecoverableP2PFailure` 同时支持 `upload`（`uploading`）与 `download`（`succeeded`）方向。
  - `relayServiceP2PSignals` 为双端读协程绑定独立 `relayCtx` 并在退出时立即取消，避免协程残留；`relayTransfer` 拒绝发送端非预期 `MessageText` 帧，与 CLI 接收端行为对齐。
  - 缩短跨实例 pending download 轮询间隔使其严格小于 `servicePairTimeout`，且避免对正在活跃传输中的下载过早重发。
- **签名密钥轮换 pending 态自愈**：`hive service key rotate` 支持加载处于 `SigningKeyRotationPending` 状态的服务定义，并与 Hive 远端服务绑定状态自动对账（若远端已匹配目标绑定则解除 pending；若远端已不同且匹配旧配置或需重新提交则按安全前置条件继续或给出明确指引）。
- **CLI 帮助与文档对齐**：在 `hive service use` 命令 flags 上注册 `--idempotency-key`；在 `cli/README.md` 补全 `hive device rotate-credential` 摘要。

## Scope Decisions

- 本 change 聚焦于修复 PR #12 复核中发现的代码缺陷与边界问题；Issue #11 的 `callback-url` 范围与证书零托管口径仍待 Owner 在 Issue 中书面确认，不在本 change 中擅自引入新回调架构。
- 工作区原有的未提交 `pnpm-lock.yaml` 变更保持不动，不混入本 change。

## Capabilities

### Modified Capabilities

- `private-device-services`：补充单任务失败隔离、传输模式与租约配对一致性、下载 P2P 回退、P2P 信令协程清理、轮换 pending 态自愈对账等要求。

## Impact

涉及 `server/internal/httpapi/services_transport.go`、`cli/internal/cmd/private_services_runtime.go`、`cli/internal/cmd/private_service_keys.go`、`cli/README.md` 及对应的服务端/CLI 单元测试与集成回归测试，不涉及数据库 schema 变更或 OpenAPI 契约破坏。
