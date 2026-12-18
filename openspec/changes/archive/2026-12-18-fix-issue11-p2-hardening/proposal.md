## Why

PR #12 的补充复核列出若干 P2。它们涉及轮换结果与本地状态失配、Android 签名身份校验、过期任务仍被领取、任务/传输资源长期保留、设备撤销并发、单个下载阻塞任务处理，以及服务进程中不受信任的任务 ID 参与路径拼接。另有 OpenAPI 声明了尚未实现的 CLI 命令，且 GitHub Actions 没有持续运行服务端与 Web 测试。

PR 检查同时发现 main 前进后与服务私有迁移版本号重叠。本 change 会重新编号服务迁移，并保留两条分支的 OpenAPI 和生成 CLI 操作。

## What Changes

- 让签名与设备凭据轮换在请求结果不确定或本地写入失败时可安全重试：CLI 持久保存随机幂等键，Hive 对重复请求返回同一凭据或绑定状态；签名轮换先核实 Hive 的 key ID、包名和 lineage，再恢复或提示人工修复；补齐回滚所需 Android 包身份。
- 限制设备凭据生命周期，拒绝过期 job 的 fetch/transfer，规范 tar 输入，并用独立、可检查的过期清理回收服务端任务和提供端临时结果。
- 验证非 lineage Android APK 的输出签名指纹；lineage 历史密钥的有效期与活动签名密钥分开判断；避免重复密钥指纹造成歧义。
- 以持久服务工作目录运行相对路径命令；分离任务执行与下载事件处理；修复多实例下载事件补投及设备撤销与 listen/transfer 建立之间的竞态。
- 有界管理 hub、租约和任务状态；为 job/fetch 写路径增加账户级频率限制和幂等键；收紧 transfer requester 与 lineage 关联的数据库完整性约束。
- 增加 GitHub-hosted PostgreSQL 服务端测试与 Web 测试，修复 main 当前声明但 CLI 尚未实现的操作映射。

## Scope Decisions

- Issue #11 直接定义了 CLI 命令与 API 工作流，因此本 change 不新增独立服务/密钥管理 UI。
- GitHub webhook / Tunnel callback 沿用 Issue #11 现有 owner 评论中的范围决定，不实现回调代发服务。
- 全仓其他 OpenSpec change 的未完成任务不在本 change 中代勾；当前 change 与相关能力规格会通过 strict 校验。

## Capabilities

### Modified Capabilities

- `private-device-services`：加强轮换状态一致性、Android 签名验证、任务与传输生命周期、服务执行并发和资源边界。

## Impact

修改私有服务与签名密钥迁移、服务端 API、CLI 任务执行和签名路径、OpenAPI、README、CI workflow 与回归测试。当前 main 已占用 `0023`–`0028`，私有服务 migration 将顺延到 `0029`–`0032`。
