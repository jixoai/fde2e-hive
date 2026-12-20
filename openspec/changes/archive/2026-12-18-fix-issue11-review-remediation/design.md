## 提供端并发任务失败隔离

`servePrivateServices` 的 worker 池用于并发执行多个异步服务任务（如同时跑长时间 Apple 公证和其他本地命令）。任意单个任务返回错误（包括已上报 `failed`、本地校验失败、Apple 公证暂挂等待下次续跑等）属于单任务级别结果，不应取消 `providerCtx` 或拆除主 WebSocket 监听连接。

- 主循环收到任务 worker 的 `result.err != nil` 时：移除 `scheduledJobs[result.jobID]`、输出警告日志，不调用 `providerCancel()`，保持监听连接及其他并发 worker 继续运行。
- 仅在监听 WebSocket 读错误、事件队列满或外层 `ctx` 取消时取消 `providerCtx` 并进入重连退避。
- 针对 Apple 公证暂挂（本地已落盘 `.notary-state.json` 但尚未获得最终票据）等可续跑场景：当前 worker 结束后不立即重连，但因任务仍在 `running` 且本地保留状态，下一次服务重连或提供端租约续期后仍可恢复；为避免同一连接下暂挂任务不再被重新拉起，仅当明确遇到不可恢复本地/任务失败时由任务自身上报终态，而暂挂类可重试错误可记录日志并由定时器/下次调度安全续跑（或在单任务内保持轮询，不拆除同机其它并发任务）。

## 传输配对协议隔离与执行租约原子发布

1. `serviceHub.transfers` 使用 `serviceTransferKey{id, transport}` 作为键，确保 `p2p` 信令对与 `ws` 中继对严格隔离，不会在回退切换窗口期把一端 `p2p` 与另一端 `ws` 配成同一对。
2. `joinTransfer` 接收 `leaseTokenHash` 参数（仅 `side == "provider" && direction == "upload"` 携带非空值），在持有 `pair.mu` 且调用 `close(pair.ready)` **之前**写入 `pair.leaseTokenHash`；先连入的 `caller` 在 `<-pair.ready` 解除阻塞后读取到的必定是已发布的 `pair.leaseTokenHash`。
3. `openTransfer` 不在 `joinTransfer` 前无条件清空数据库 `service_transfers.failure`：
   - 仅当配对双端都已连入同一 `(transferID, transport)` 对后，再在 `pair.relayOnce.Do` 之前（或由单次启动方执行）原子重置可恢复失败状态并设置 `transport`、`started_at`，防止一端切到 `ws` 提前清空 `failure` 而把迟到的 `p2p` 连接放行进数据库门禁。
   - 在 `openTransfer` 检查授权失败关闭连接时，持有 `pair.mu` 复制对端连接切片后再关闭，消除 map 并发读写竞态。
4. `serviceTransferHasRecoverableP2PFailure` 同时兼容 `upload`（校验 `j.caller_id` 与 `j.state='uploading'`）与 `download`（校验 `t.requester_id`、服务白名单与 `j.state='succeeded'`）。
5. `relayServiceP2PSignals` 基于父 `ctx` 派生独立的 `relayCtx, relayCancel := context.WithCancel(ctx)` 并 `defer relayCancel()`，双端读协程监听 `relayCtx`；任意分支退出（超时、对端断连、回退、完成）均立刻取消 `relayCtx` 并关闭连接，避免读协程滞留。
6. `relayTransfer` 仅接受发送端的 `websocket.MessageBinary` 帧，拒绝非预期 `MessageText` 帧（标记 `invalid_frame`），与 CLI `receiveTransfer` 的接收契约一致。
7. 跨实例下载补投使用较短的独立 ticker（例如 `5s`，严格小于 `servicePairTimeout=30s`），并在 `publishPendingDownloads` 中跳过当前本机 hub 已存在活跃配对的传输，减少跨实例等待超时与活跃大文件重复投递。

## 签名密钥轮换 pending 态自愈

1. 拆分 `readLocalServiceDefinitionAllowPending`（或内部选项 `allowPending bool`），保留 `readLocalServiceDefinition` 在执行路径默认拒绝 `SigningKeyRotationPending == true` 的保护，同时允许 `hive service key rotate` 读取处于 pending 状态的本地服务定义。
2. 当 `rotate` 读到 `definition.SigningKeyRotationPending == true` 时：
   - 先调用 `readRemoteServiceBinding` 拉取 Hive 当前权威服务绑定状态。
   - 若远端状态与本地 pending 定义（`signingKeyId`、`lineageRootId`、`lineageKeyIds`、`androidPackageId`）一致，直接将 `SigningKeyRotationPending = false` 落盘并返回成功（幂等核销）。
   - 若远端状态已与用户本次请求的目标新密钥一致（例如上一次本地写新定义失败后重试相同 `rotate` 命令），则按目标参数验证并构建新定义、核对远端一致后解除 pending 并安全落盘。
   - 若远端仍停留在旧密钥，则利用远端权威绑定（`signingKeyId`、`lineageRootId`、`lineageKeyIds`、`androidPackageId`）同步修复本地基准定义并继续执行本次轮换流程（或当远端与本地均不一致且无法安全推断时给出明确诊断，保持 pending 停用）。

## CLI 帮助与文档对齐

- 在 `newServiceUseCommand` 中通过 `command.Flags().StringVar` 注册 `--idempotency-key`（与 `parsePrivateServiceUseArgsWithKey` 保持同一参数名与校验语义），让 `hive service use --help` 展示完整参数。
- 更新 `cli/README.md` 顶部命令速览，将 `hive device bind|list|revoke` 补齐为 `hive device bind|list|rotate-credential|revoke`。
