## ADDED Requirements

### Requirement: 受理上报的临时失败必须可在执行前恢复

CLI MUST 将 `accepted` 上报的临时失败与命令执行后的不确定性区分开：受理待重试时 MUST 以 `input_ready` 恢复，校验并复用已持久化的本地输入，重新上报 `accepted` 成功后再首次执行；不得因 `accepted` 临时失败把尚未执行的命令判为失败。服务端 MUST 在同一有效租约、同一输入的重复 `accepted` 上报时幂等返回成功，不得重复增加 `attempts`、重复写受理审计或重复发布状态通知。已启动但无可靠完成证明的命令 MUST 继续禁止重放。

#### Scenario: 首次 accepted 遇到临时 503

- **GIVEN** 提供端已完成输入校验、尚未启动命令
- **WHEN** 首次 `accepted` 上报返回 503
- **THEN** CLI 以 `input_ready` 恢复，再次上报 `accepted` 成功后只执行一次命令并上报 `succeeded`

#### Scenario: accepted 已提交但响应丢失

- **GIVEN** 服务端已把任务置为 `running`，但响应未送达 CLI
- **WHEN** CLI 重试同一租约、同一输入的 `accepted`
- **THEN** 服务端幂等返回成功，`attempts` 不增加、审计与状态通知不重复

#### Scenario: 有输入文件时受理重试

- **GIVEN** 输入文件已安全下载到本地
- **WHEN** `accepted` 临时失败触发恢复
- **THEN** 恢复过程复用本地输入且不重新建立上传传输

#### Scenario: 重试期间租约被替换

- **GIVEN** 旧租约已过期并被新租约替换
- **WHEN** 旧 worker 重试 `accepted`
- **THEN** 服务端拒绝旧租约，不产生新的执行或状态变更
