## ADDED Requirements

### Requirement: 传输尝试必须按代次隔离迟到写入

Hive MUST 为每个 `service_transfers` 记录尝试代次，并在每次
配对成功激活时递增。旧尝试的进展、P2P 回退、配对超时、失
败与完成写入 MUST 以当前尝试代次做 compare-and-set；代次
不匹配时 MUST 影响 0 行，不得覆盖新尝试的传输状态。上传
`failTransfer` MUST 在单一事务内同时完成 transfer 失败与 job
失败写入，并以当前未过期执行 lease 的 hash 与尝试代次做 CAS；
条件不满足 MUST 整体 no-op，且 callback 通知 MUST 在事务
提交后触发。

#### Scenario: 上传旧 worker 迟到失败

- **GIVEN** 上传 transfer 已激活，旧 worker 持有过执行 lease
- **WHEN** lease 过期并被新 worker 重新领取后，旧 worker 仍调用
失败路径
- **THEN** 新 worker 的 job 状态、lease、callback 状态与共享
transfer 行均不被改写

#### Scenario: 过期 lease 的旧尝试不得终结可恢复上传

- **GIVEN** 上传 transfer 的提交因执行 lease 过期被拒绝
- **WHEN** 旧尝试随后写入失败
- **THEN** transfer 不写入终态失败且 job 保持可被重新领取

#### Scenario: 下载新尝试已激活

- **GIVEN** 下载 transfer 的旧尝试仍在运行
- **WHEN** 另一传输通道的新尝试成功激活并递增代次后，旧尝试
写入完成或失败
- **THEN** transfer 保持新尝试的 transport、failure 与未完成
状态
