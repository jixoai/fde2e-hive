## Why

PR #12 复核补丁落地后，审查发现一个 P1 运行时缺陷：

旧 transfer worker 的 lease 过期、新 worker 已重新领取同一任
务后，旧 worker 的迟到失败仍会先把共享 `service_transfers`
 行标为失败，再无条件把 `service_jobs` 标为 failed，从而终
结新 worker 正在执行的任务。

## What Changes

- 给 `service_transfers` 增加 `attempt_generation`，每次
成功配对激活时在同一事务内递增，并回写到该次尝试的访问上
下文。
- progress、P2P 回退、配对超时、失败、完成与周期授权复核的
写操作都以 `attempt_generation` 做 compare-and-set；旧尝试的
迟到写入影响 0 行。
- `failTransfer` 改为事务：锁定 transfer 与 job，仅当尝试代
次匹配且上传任务仍由同一未过期执行 lease 持有时，才在同一
事务写入 transfer 失败与 job 失败；事务提交后才触发
 callback 通知。任何条件不满足均整体 no-op。
- 过期或已被替换 lease 的旧 worker 不再把上传 transfer 标为
终态失败，保持可被新提供端重新领取恢复。
- 新增上传/下载旧尝试迟到写入的回归测试，更新过期 lease
 测试断言。

## Capabilities

### Modified Capabilities

- `private-device-services`：明确传输尝试代次隔离与上传失
败写入的租约 CAS 原子性。

## Impact

- 新增迁移 `server/db/migrations/0035_service_transfer_attempt_generation.sql`。
- 修改 `server/internal/httpapi/services_transport.go` 及对
应集成测试；对外 API 不变。
