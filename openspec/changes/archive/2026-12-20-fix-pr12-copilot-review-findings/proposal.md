## Why

PR #12 的 Copilot 复核指出 13 个生命周期、授权和恢复边界缺陷。它们集中在 callback worker 租约、服务端会话授权重验、P2P 生命周期、密钥托管跨设备轮换/lineage、CLI worker 恢复、凭据轮换，以及数据库降级一致性。

## What Changes

- 使 callback claim 有界且有可核对的尝试次数；每次发送拥有独立受控 lease，旧 lease 不得覆盖新结果或重复写终态审计。
- 在标准 Compose 部署中安全传递并启动时校验托管主密钥；支持从专用变量切换密钥时不丢失旧托管密文的明确迁移策略。
- 对提供端长连接、任务租约续期和传输重授权同时复核 Hive 账号/PAT/会话 scope 与设备凭据有效性。
- 固定 P2P ready 时限起点，修复可恢复 worker 错误调度、serve 重连时刷新设备凭据，以及无输入子进程继承管道时的退出边界。
- 支持托管密钥跨提供端轮换和已过期历史证书 lineage；修复 0034 downgrade 对已移除服务的旧引用清理。

## Capabilities

### Modified Capabilities

- `private-device-services`：加强回调 exactly-once state ownership、身份撤销即时生效、P2P 固定生命周期、托管 lineage/轮换和提供端恢复要求。
- `contact-hub`：维持已固定 `ReceivedAt` 的稳定测试夹具要求。

## Impact

涉及 PostgreSQL 迁移 0034、回调 dispatch、服务身份校验、WebSocket/P2P 生命周期、CLI 密钥轮换及 serve worker 调度。API 向后兼容，数据库新增约束和安全重验逻辑。
