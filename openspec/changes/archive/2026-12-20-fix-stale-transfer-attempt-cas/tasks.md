## 1. Transfer 尝试代次

- [x] 1.1 新增 `service_transfers.attempt_generation` 迁移，
激活时递增并回写访问上下文。
- [x] 1.2 progress、P2P 回退、配对超时、完成与双端授权复
核写入统一附加代次 CAS。

## 2. 失败写入租约 CAS

- [x] 2.1 `failTransfer` 改为事务内锁定 transfer+job，上传
路径以 lease hash、未过期与代次 CAS 同时写 transfer 失败
与 job 失败，提交后才通知 callback；下载路径以代次 CAS。
- [x] 2.2 更新过期 lease 断言，新增上传旧 worker 与下载旧
尝试迟到写入的回归测试。

## 3. 验收

- [x] 3.1 运行受影响包测试、fresh PostgreSQL `-race` 测试
、go vet、gofmt 与 OpenSpec strict validation。
- [x] 3.2 记录验证结果并归档 change。
