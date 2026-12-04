# hive-cli Specification

## MODIFIED Requirements

### Requirement: 命令路径与文档一致

CLI 文档（README 迁移表/覆盖矩阵）中出现的命令路径 MUST 与实际可执行路径一致；
集成级测试 SHALL 对每个文档化路径做一次「命令可解析 + 端点在覆盖表」的冒烟断言。
`set-turn` SHALL 位于 `hive tunnels set-turn`（与 `PUT /api/tunnels/bandwidth` 的覆盖映射一致）；
隧道命令组 SHALL 使用 `hive tunnels ...`，与 `/api/tunnels` 同名（Alpha 零兼容，不保留
`hive endpoints` 别名）。

#### Scenario: 文档化路径可执行

- **WHEN** 按 README 执行 `hive tunnels set-turn --kbps <n> --yes`
- **THEN** 命令被解析并发出 `PUT /api/tunnels/bandwidth`（不再出现 unknown flag）

#### Scenario: 旧命令不存在

- **WHEN** 执行 `hive endpoints list`
- **THEN** 命令被拒绝为 unknown command（不提供兼容别名），并在提示中指向 `hive tunnels list`

## ADDED Requirements

### Requirement: 隧道直连命令

CLI SHALL 提供 `hive tunnels connect <id>`，在**进程内**启动与生产 frps 同版本的官方 frp
客户端完成端口转发；MUST NOT `exec` 外部 frpc 二进制，MUST NOT 把令牌写入 argv、stdout、
stderr 或临时文件。命令 SHALL 支持 `--local-host` / `--local-port` 覆盖本机目标，运行到
Ctrl-C 为止；断线 SHALL 自动重连并提示状态变化；令牌轮换、隧道停用/过期、账号停用、
目标不可达 MUST 映射为人话错误与下一步命令。`--config-out`（frpc 配置落盘 0600）SHALL
作为备用路径保留在 `credentials` / `rotate-token` 命令上。

#### Scenario: 一条命令连通

- **WHEN** 用户运行 `hive tunnels connect <id>`
- **THEN** 终端打印公网地址与连接状态，公网可访问本机目标；Ctrl-C 后退出码 0

#### Scenario: 本机目标覆盖

- **WHEN** 用户以 `--local-port 9090` 运行 `connect`，而隧道登记目标是 8788
- **THEN** 转发指向 9090，且提示覆盖生效；不改动服务端登记值

#### Scenario: 令牌不入日志

- **WHEN** 以 `--debug` 运行 `connect` 并检查 stdout/stderr
- **THEN** 只出现请求元数据与状态，不出现隧道令牌或 frpc `channelToken` 值

#### Scenario: frpc 备用仍然可用

- **WHEN** 用户执行 `hive tunnels credentials <id> --config-out <path>`
- **THEN** 生成可被官方 frpc 直接使用的配置（0600，内容不打印），README 说明其与 `connect` 的区别
