## 1. Callback ownership and custody startup

- [x] 1.1 Callback claim 不得超过五次；耗尽项在事务中失败并审计，加入崩溃前第五次 claim 的 DB 测试。
- [x] 1.2 Callback worker 使用 bounded queue/lease；结果 CAS 匹配 attempt，审计只记录成功 CAS 的终态。
- [x] 1.3 添加重叠 worker 集成测试，确保 lease 冲突不会产生重复或过期状态覆盖。
- [x] 1.4 Compose 传递 custody key，启动时校验 key；文档给出安全轮换/保留旧 key 的运维步骤并测试 key mismatch fail-closed。
- [x] 1.5 Down migration 对 removed service 同样清除跨 provider key refs，测试含已移除 service 的降级。

## 2. Authorization and P2P

- [x] 2.1 provider listen 续租与任务发布重新校验 account、session/PAT、scope 和设备凭据。
- [x] 2.2 transfer 每次重新授权和提交时核验两端 Hive auth identity 与设备 credential，覆盖 revoked/expired PAT、logout、account ban、credential overlap expiry。
- [x] 2.3 P2P ready timer 只在双方首次 ready 时开始，重复 ready 不重置，补回归测试。

## 3. CLI recovery and signing keys

- [x] 3.1 服务轮换接受同组有效托管 key，加入跨 provider `rotate` 测试。
- [x] 3.2 lineage 历史 key 允许过期和有效托管来源，仍校验信任与 key chain，加入过期/托管历史测试。
- [x] 3.3 `serve` reconnect 前重载设备凭据，测试设备轮换过渡期结束后的恢复。
- [x] 3.4 `exec.Cmd.WaitDelay` 限制 pipe drain；测试后台子进程继承 stdout/stderr 的无输入命令。
- [x] 3.5 临时 worker 错误安排 bounded same-job reconciliation，证明可恢复 Apple 公证/结果报告能完成 callback 且不重跑 command。

## 4. Acceptance

- [x] 4.1 运行受影响包测试、fresh PostgreSQL `go test -race ./...`、CLI race suite、go vet、OpenAPI/CLI parity、六平台构建和 OpenSpec strict validation。
- [x] 4.2 记录真实外部依赖验证边界，完成后归档 change。
