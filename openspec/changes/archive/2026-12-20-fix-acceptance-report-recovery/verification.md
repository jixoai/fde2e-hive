# 验收记录

## 通过

- `gofmt -l .` 无输出；CLI 与 Server `go vet ./...` 通过。
- CLI `go test -race ./... -count=1` 全部包通过。
- Server 在 fresh PostgreSQL 18.7 测试库（`hive_test_accept`）上 `go test -race ./... -count=1`；除下方已知基线失败外全部包通过。
- CLI 六平台（darwin/linux/windows × amd64/arm64）交叉编译通过。
- 新增/调整回归测试：
  - `TestServiceServeTransientAcceptanceReportRunsCommandOnce`：真实 `servePrivateServices` 事件循环，首次 `accepted` 返回 503 后上报序列为 `accepted → accepted → succeeded`，命令只执行一次。
  - `TestServiceServeTransientAcceptanceReusesLocalInput`：有输入文件时首次 `accepted` 503、首次 `succeeded` 503，上报序列为 `accepted → accepted → succeeded → succeeded`；输入仅建立 1 次传输（复用本地文件），命令仅执行 1 次且输出摘要与输入一致。
  - `TestServiceJobReconcilerResumesAcceptanceFailuresAtInputReady`：`errServiceAcceptancePending` 触发 `input_ready`，其它临时错误仍为 `resume_running`。
  - `TestPrivateServiceAcceptedReportIsIdempotentForSameLease`：同一租约重复 `accepted` 返回 200 且 `attempts` 保持 1、`service.job.report` 审计只有 1 条；替换 lease 的旧租约 `accepted` 返回 409。
  - 既有 `TestRecoverRunningCustomCommandDoesNotRepeatWithoutDurableResult` 与 `TestServiceServeTransientResultReportCanCompleteWithoutRerunningCommand` 继续通过，证明无完成证明不重放、结果上报临时失败不重跑命令。
- `openspec validate --strict fix-acceptance-report-recovery` 与 `hive spec check` 通过。

## 已知无关失败

- `internal/httpapi/TestOIDCPromptLoginAndMaxAge/max_age=0_forces_reauthentication` 仍在未修改 `HEAD` 基线复现（与本 change 无关）。

## 实现要点与边界

- CLI 新增 `errServiceAcceptancePending` 标记与 `reportServiceJobAccepted` 统一上报入口；`Schedule` 根据失败原因选择 `input_ready` 或 `resume_running`。
- `input_ready` 复用现有 `recoverPrivateServiceJob`：校验、复用本地输入后重新受理，再首次执行。
- 服务端 `accepted` 对同一租约、同一输入的 `running` 任务幂等返回，不重复增加 `attempts`、不重复审计与状态通知。
- CLI 测试使用 fake HTTP/WebSocket 服务模拟 503；服务端幂等测试使用真实 PostgreSQL 事务；未启动真实公网传输。
