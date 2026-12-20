## 设计

### CLI：按失败阶段选择恢复事件

- `reportServiceJobAccepted` 是所有 `accepted` 上报的统一入口；只有 `isTransientServiceWorkerError` 为真时包装 `errServiceAcceptancePending`。
- `serviceJobReconciler.Schedule(event, cause, now)` 在 `errors.Is(cause, errServiceAcceptancePending)` 时把恢复事件设为 `input_ready`，否则保持 `resume_running`。
- `input_ready` 复用现有 `recoverPrivateServiceJob`：检查本地输入文件（已下载的输入不重新上传）、重新上报 `accepted`、成功后首次执行。
- 命令已启动但无完成证明的 `resume_running` 路径不变，继续禁止重放非幂等命令。

### Server：accepted 幂等重试

- 保留租约、设备、任务有效期、上传完成与输入 SHA-256 校验。
- 若任务已是 `running` 且同一租约、同一输入，直接返回成功；`replayed` 标记使写事务跳过重复审计，外层跳过重复 `job_state` 通知。
- 仅 `uploading` 状态首次受理时执行 `state='running', attempts=attempts+1`。
- 租约已被替换、输入不匹配或其它终态返回 `409`/原有错误。

### 失败语义表

| 失败阶段 | 恢复事件 | 恢复行为 |
|---|---|---|
| `accepted` 上报暂时失败 | `input_ready` | 复用本地输入，重新受理，成功后首次执行 |
| 命令执行成功、结果上报失败 | `resume_running` | 校验 manifest，重新上报结果 |
| 命令已启动、无可靠完成证明 | `resume_running` | 禁止重放，上报失败 |
| 明确业务拒绝 | 不重试 | 保持原有失败处理 |
