## 设计

### 尝试代次（attempt_generation）

- `service_transfers.attempt_generation` 初始为 0，每次
`activatePairedTransfer` 成功时在同一事务递增并返回新值，
写入本次尝试的 `serviceTransferAccess`。
- 请求进入时捕获当前代次，用于配对超时写；激活后的
 relay、P2P 信令循环使用激活返回的代次。
- progress、P2P 可恢复失败回退、配对超时、`failTransfer`、
`completeServiceTransfer` 与周期授权复核 SQL 均附加
`attempt_generation=当前代次`。旧尝试影响 0 行，不得改写新
尝试状态。
- 预先配对阶段的单边授权检查不校验代次，避免双方连接建
立与激活竞态误杀刚配对的连接；双端复核（周期检查与提交）
才校验代次。

### 上传失败写入的租约 CAS

- `failTransfer` 开事务，用单条 `SELECT ... FOR UPDATE OF
t,j` 锁定 transfer 与 job（与激活/提交保持一致的锁顺序）。
- 仅当 transfer 未完成、`attempt_generation` 匹配、job 仍为
`uploading` 且未结束、`execution_lease_hash` 匹配且 lease 未
过期时，才在同一事务内写 transfer 失败并失败 job、清除 lease。
- 任一条件不满足直接 no-op；callback 通知只在事务提交后触发。
- 过期或被替换 lease 的旧 worker 不写终态失败，transfer 保持
可重试，由新提供端领取 job 后重新激活。

### 下载尝试

- 下载没有 job execution lease，完全以 `attempt_generation`
区分新旧尝试：新尝试激活后旧尝试的进展、回退、失败与完成写
入均为 0 行。
