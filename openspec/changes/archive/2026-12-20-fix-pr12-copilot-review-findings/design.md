## 设计

### Callback worker

- claim 阶段只认领少量即时可发送的 due rows，排除超过 5 次的行并在事务中标记失败、审计。
- lease 至少覆盖一次请求的总超时时间并按 item 独立领取，记录结果时使用 `id + callback_attempts` compare-and-set。只有 CAS 更新成功的 owner 可以写审计。
- 任一 worker 中断不会让重试次数超过配置上限。

### Signing custody key

- 新进程启动时预先 derive 并验证专用 custody key；Compose 明确将 `HIVE_SIGNING_CUSTODY_KEY` 传入 API。
- 为避免将已有 AES-GCM 密文误用新 key 解密，支持双 key 解密策略：当前 key 写新密文，旧 key 可解旧密文，成功读取后可在受控事务重加密。旧 key 的移除需由 operator 显式迁移确认。若项目配置层无法安全管理 keyring，则配置变更必须 fail-closed 并清晰声明需要保留旧 key，不能静默回退到另一个 key。

### Admission identity and revocation

- provider websocket admission 将 Hive session/PAT 身份和 scope 快照传入 provider runtime。周期续租与任务派发前重新校验账号 active、session/token 未撤销或过期、scope 仍含 `services:manage`，并检查 device credential hash 与 expiry。
- transfer pair 保存双方的 account/auth principal、token/session ID 和设备凭据摘要。每个授权间隔与提交点统一重验。

### P2P timer and local provider

- P2P duration timer 在第二个 peer 首次 ready 时只启动一次，重复 ready 不延长总时长。
- reconnect 前重新从安全本地存储读取设备凭据并校验 origin/group/device，连接和该连接内 worker 使用同一快照。
- worker 临时错误仍需对同一 job 进行 bounded reconciliation，不重放任意 command。公证使用已保存 submission ID，结果报告失败依靠可验证 manifest 重试。到上限后转终态并触发服务端 callback。
- 无输入命令的 `exec.Cmd.WaitDelay` 有界，保留 `exec.ErrWaitDelay` 作为失败。

### Custody rotation, lineage and downgrade

- 轮换目标 key 可以由当前 provider 本地拥有，也可以是在本组有效 `hive_encrypted` 拉取的 key。
- lineage 历史项用允许过期证书的本地检查，但仍核验 provider 或 active custody 资格、账户/组、指纹和密钥类型。活动 key 仍必须未过期。
- migration Down 在恢复 provider-bound FK 前，清理所有跨 provider 引用，包括已移除的 service；保留 `removed_at`。
