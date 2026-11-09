# webrtc-turn-deploy Specification

## Purpose
TBD - created by archiving change webrtc-worker-service. Update Purpose after archive.

## Requirements

### Requirement: 公共 TURN 独立栈

`deploy/webrtc-worker/` SHALL 提供可独立部署的公共 TURN 栈：coturn 使用
`--use-auth-secret --lt-cred-mech`、监听 `3479/udp+tcp`、relay 段 `49310-49350/udp`，
SHALL 与一期 `webrtc-stun`（3478）及 omni 内部 `coturn`（3480、49210-49250）
在栈、端口、secret、配额与故障域上完全隔离。

#### Scenario: 栈配置可校验

- **WHEN** 在 `deploy/webrtc-worker/` 执行 `docker compose config`
- **THEN** 配置通过，端口映射与命令参数符合上述约定

#### Scenario: 三栈并行不冲突

- **WHEN** 公共 TURN 栈与一期 STUN、omni 内部 TURN 同时运行
- **THEN** 各自端口/secret/健康检查互不影响

### Requirement: 端口登记清单

新增媒体端口 SHALL 在 change 文档中列出 PORT.md 待登记清单（先登记后占用）；
本期 SHALL 列出 `3479/TCP+UDP` 与 `49310-49350/UDP`，SHALL NOT 直接修改主仓 PORT.md。

#### Scenario: 待登记清单完备

- **WHEN** 审阅本 change 交付物
- **THEN** design §7.3 包含两行待登记记录（端口/协议/认领方/用途/状态/日期）

### Requirement: 健康探针

TURN 栈 SHALL 复用 `fde2e/omni-coturn` 镜像内置的 `turn-healthcheck`，以 TURN 模式
（401 挑战 + HMAC Allocate + Refresh 释放）作为容器 healthcheck；
README SHALL 给出 `STUN_ONLY=1` 与 TURN 两档本地/线上验证命令。

#### Scenario: 容器健康

- **WHEN** 栈启动后检查容器健康
- **THEN** 健康检查以真实凭证完成 Allocate 并释放，状态为 healthy

#### Scenario: 两档探针

- **WHEN** 对本地 TURN 栈分别运行 `STUN_ONLY=1` 与 TURN 模式探针
- **THEN** 两者各自 PASS

### Requirement: 上线与回滚资产

README SHALL 覆盖：DNS（`webrtc.worker`）、两级子域证书前提、SWAS 防火墙
（3479/udp+tcp、49310-49350/udp）、镜像构建/传送、worker 环境文件与 systemd 模板、
OpenResty 部署、健康断言、回滚步骤（摘 vhost → 停 worker/栈 → 删防火墙 → PORT.md
销账），并明确不影响 3478/3480 既有服务。

#### Scenario: 回滚不扩大影响面

- **WHEN** 按 README 回滚公共 TURN
- **THEN** 停用/摘除仅涉及 3479、49310-49350、worker 与相关 vhost，
  3478/3480 及既有业务保持运行
