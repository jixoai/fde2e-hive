# webrtc-omni-integration Specification

## Purpose
TBD - created by archiving change webrtc-worker-service. Update Purpose after archive.

## Requirements

### Requirement: 向导官方 TURN 选项

omni 安装向导 WebRTC 段 SHALL 提供三选一模式：`FDE2E 官方 TURN（自动凭证）` /
`自建 TURN（URL + 共享密钥）` / `仅 STUN`；新装默认 SHALL 为官方 TURN；
官方 TURN 模式 SHALL NOT 要求用户填写 `turnSecret`。契约与精确 diff 建议见本 change
design §8（实现由 omni 后续 change 合并）。

#### Scenario: 新装默认官方 TURN

- **WHEN** 新安装进入 WebRTC 段
- **THEN** 默认选中官方 TURN，显示 `turn:webrtc.fde2e.com:3479` 与「凭证由 Hive 账号
  自动签发」，不出现共享密钥输入

#### Scenario: 自建模式保留原字段

- **WHEN** 用户选择自建 TURN
- **THEN** 仍要求填写 `turnUrl` 与 `turnSecret`，校验规则与现状一致

### Requirement: 服务端凭证获取契约

官方 TURN 模式下，omni 服务端 SHALL 以 HMAC 服务令牌调用 worker
`POST /v1/turn-credentials`（`account`＝绑定的 Hive 账号/稳定部署 id，`sub`＝
`omni-<profileId>`），SHALL 按 profile 缓存到 TTL 的 80% 并单飞合并并发请求；
`SERVICE_SECRET` MUST 只存在于服务端环境，MUST NOT 下发浏览器或写日志。

#### Scenario: 正常取凭证

- **WHEN** viewer 请求 WebRTC 配置且官方 TURN 模式启用
- **THEN** 服务端返回 worker 签发的 `iceServers`，浏览器只看到短期 username/credential

#### Scenario: worker 不可用降级

- **WHEN** worker 返回 5xx/网络错误且缓存已过期
- **THEN** 该 profile 降级 STUN-only 并提示官方 TURN 暂不可用；
  MUST NOT 回退本地 `TURN_SECRET` 或阻塞其它功能

### Requirement: 存量配置迁移

omni 读取存量配置时 SHALL 按「有 `turnUrl` 且 `turnSecret` → `custom`；否则 `none`」
推导 `turnMode`，SHALL NOT 将存量部署静默切到官方 TURN；`fde2e` 模式 SHALL NOT 写入
`TURN_SECRET` 环境变量。

#### Scenario: 存量自建配置不被改写

- **WHEN** 读取缺少 `turnMode` 且已有自建 `turnUrl`/`turnSecret` 的旧配置
- **THEN** 生效模式为 `custom`，原有 URL/密钥保持

#### Scenario: 官方模式不落 secret

- **WHEN** 以官方 TURN 模式保存配置
- **THEN** 配置文件与进程环境均无 TURN 共享密钥（仅服务端 `SERVICE_SECRET` 用于签名）
