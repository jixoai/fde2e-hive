## 设计

### 授权结果分类

- 定义明确的身份无效哨兵错误；只有 token/session 不存在、撤销、过期、账号封禁、scope 缺失或设备凭据无效时返回该错误。
- 数据库连接、超时、上下文取消等操作错误按原错误返回，不包装成身份无效。
- provider listen 的续租路径只在身份无效时 `failProviderJobs`；操作错误只断开连接并停止续租，让既有 lease 过期与恢复机制处理。

### Transfer 提交事务内授权

- 共享一个事务内授权函数：按 `FOR SHARE` 锁定两端 session/PAT 与账号记录并复核，再按设备 ID 排序锁定设备行并复核当前/previous 凭据及有效期。
- `completeServiceTransfer` 在同一事务内先执行该复核，再锁定 service/job/transfer 并写入 `completed_at`。撤销事务与提交事务通过行锁串行化。
- 周期复核仍可提前停止传输；最终是否提交只由事务内复核决定。
- 提交遇到身份无效：不提交，按既有路径失败 transfer；遇到操作错误：不提交且不写终态失败，关闭连接交给租约/重投恢复。
