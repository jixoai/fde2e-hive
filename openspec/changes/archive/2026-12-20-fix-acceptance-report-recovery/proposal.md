## Why

Review 发现一个 P2 运行时缺陷：

`service serve` 上报 `accepted` 时遇到临时网络/5xx 错误，命令尚未启动，但
 reconciliation 把原事件改为 `resume_running`。恢复路径对自定义命令按“无可靠完成证明、禁止重放”直接上报失败，导致命令一次都没执行就终结任务。

另外，即使服务端已成功将任务置为 `running`，响应丢失后的 `accepted` 重试当前会被 `409` 拒绝，CLI 无法区分“已受理”与“未受理”。

## What Changes

- CLI 新增 `errServiceAcceptancePending` 错误分类，统一由 `reportServiceJobAccepted` 上报；临时失败打上该标记。
- `serviceJobReconciler.Schedule` 接收失败原因：受理待重试恢复为 `input_ready`（校验已持久化输入、重新受理后再首次执行），其余临时失败仍为 `resume_running`。
- 服务端 `accepted` 在同一有效租约、同一输入且任务已 `running` 时幂等返回成功，不重复增加 `attempts`、不重复写受理审计、不重复发布状态通知。
- 保留“命令已启动但无可靠完成证明不得重放”的现有保护。
- 新增真实 `servePrivateServices` 事件循环的上传/无输入受理重试测试，以及服务端幂等受理与旧租约拒绝测试。

## Capabilities

### Modified Capabilities

- `private-device-services`：明确受理上报临时失败的恢复语义与 `accepted` 重试幂等性。

## Impact

- 修改 `cli/internal/cmd/private_services_runtime.go`、`cli/internal/cmd/private_services_test.go`、`server/internal/httpapi/services_jobs.go`、`server/internal/httpapi/services_test.go`。
- 不新增迁移；对外 API 行为向后兼容。
