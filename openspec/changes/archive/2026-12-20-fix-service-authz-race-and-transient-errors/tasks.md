## 1. 授权错误分类

- [x] 1.1 区分确定身份无效与临时数据库错误，更新 `serviceAuthValid` / `providerStillAuthorized` / `renewServiceLeases` 与 listen 失败处理。
- [x] 1.2 增加临时数据库错误不触发 `failProviderJobs` 且不返回身份无效的回归测试。

## 2. Transfer 提交事务内授权

- [x] 2.1 在 `completeServiceTransfer` 事务内锁定并复核两端 session/PAT、账号状态、scope 与设备凭据，移除提交前分离的授权决定。
- [x] 2.2 周期复核区分身份无效（失败 transfer）与操作错误（不写终态失败，交租约/重投恢复）。
- [x] 2.3 增加确定性竞态测试：撤销事务持有 session 锁时提交事务等待，撤销提交后 transfer 不得完成。

## 3. 验收

- [x] 3.1 运行受影响包测试、fresh PostgreSQL `-race` 测试、go vet、gofmt 与 OpenSpec strict validation。
- [x] 3.2 记录验证结果并归档 change。
