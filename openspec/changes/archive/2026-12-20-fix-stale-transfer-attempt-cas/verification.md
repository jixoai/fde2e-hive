# 验收记录

## 通过

- `gofmt -l .` 无输出；`go vet ./...` 通过。
- 新建 fresh PostgreSQL 18.7 测试库（`hive_test_stale2`）后执行 `go test -race ./... -count=1`；除下方已知基线失败外全部包通过（`internal/httpapi` 已含新迁移与回归测试）。
- `internal/db` 全量测试通过（含迁移幂等与 schema guards）。
- 新增/调整回归测试：
  - `TestPrivateServiceStaleUploadAttemptCannotFailNewerLease`：上传 transfer 激活后模拟新 worker 替换执行 lease；旧尝试收到非法帧后写入的失败为 no-op，job 仍由新 lease 持有且为 `uploading`，transfer 保持未完成且可重试。
  - `TestPrivateServiceStaleDownloadAttemptCannotOverwriteNewAttempt`：下载 transfer 先后以 WebSocket 和 P2P 激活，断言 `attempt_generation` 从 1 递增到 2；旧尝试随后带着完整制品正常关闭，其提交与失败写入均被拒绝，新尝试的 transport/failure/完成状态不被改写。
  - `TestPrivateServiceUploadCallerFirstEnforcesLeaseAndRejectsTextFrames`：过期 lease 的旧尝试不再把上传 transfer 标为终态失败，保持可恢复状态。
- `openspec validate --strict fix-stale-transfer-attempt-cas` 通过；`hive spec check` 与 `spec lint-cli` 通过。

## 已知无关失败

- `internal/httpapi/TestOIDCPromptLoginAndMaxAge/max_age=0_forces_reauthentication` 仍在未修改 `HEAD` 基线复现（与本 change 无关）。

## 实现要点与边界

- 迁移 `0035_service_transfer_attempt_generation.sql` 增加非负 `attempt_generation` 列。
- `activatePairedTransfer` 在激活事务内递增代次并回写本次尝试访问上下文；progress、P2P 回退、配对超时、完成、双端授权复核与 `failTransfer` 均以代次做 compare-and-set。
- 上传 `failTransfer` 在单一事务内锁定 transfer 与 job，以 lease hash、lease 未过期和代次 CAS 同时写 transfer 失败与 job 失败，提交后才触发 callback 通知；条件不满足整体 no-op。
- 下载路径无 job lease，完全由代次隔离旧尝试。
- 未真实触发公网 P2P WebRTC 数据面；P2P 测试仅验证信令配对与激活代次。
