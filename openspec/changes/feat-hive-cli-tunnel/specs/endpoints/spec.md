# endpoint Specification

## Purpose

（本 delta 由 feat-hive-cli-tunnel 归档时整体替换为 tunnels；此文件仅用于删除旧要求。）

## REMOVED Requirements

### Requirement: 统一接入点资源

**Reason**: 术语「接入点」与用户心智（把端口接到公网＝隧道）不一致，且 `/api/endpoints`、
`hive endpoints`、`/endpoints` 与「隧道 / tunnel」形成两套并行词汇。Hive 未正式发布，
按 Alpha 零兼容一次性改名到 `tunnels`，能力 `tunnels` 承接其全部行为。

**Migration**: 使用 `/api/tunnels`、`hive tunnels ...`、控制台 `/tunnels`；旧路径/命令不再提供。
数据表迁移到 `tunnel_endpoints`（迁移 0020）。行为契约见新能力 `tunnels`。

### Requirement: 代理模式支持 PATH 与自定义请求头

**Reason**: 同一行为在新能力中以「委托代理（HTTP 隧道）」重新表述，避免与「接入点」混词。

**Migration**: 见 `tunnels` 能力「委托代理（HTTP 隧道）的路径与请求头」。

### Requirement: 隧道模式与协议

**Reason**: 由 `tunnels` 能力「两种隧道形态的呈现区分」与「一条命令完成端口转发」取代；
客户端不再是唯一路径（CLI 直连为一等公民，frpc 为备用）。

**Migration**: 见 `tunnels` 能力「一条命令完成端口转发」。

### Requirement: 带宽额度与分配

**Reason**: 行为不变，术语与资源名改为隧道，迁入 `tunnels` 能力。

**Migration**: 见 `tunnels` 能力「带宽额度与分配」。

### Requirement: 过期默认永久且可改，吊销立即生效

**Reason**: 行为不变，术语与资源名改为隧道，迁入 `tunnels` 能力。

**Migration**: 见 `tunnels` 能力「过期默认永久且可改，吊销立即生效」。

### Requirement: TURN/ICE 默认长期有效并返回 STUN

**Reason**: TURN/ICE 自助能力已由 `webrtc-turn-selfservice` 能力单独承载；该要求与隧道资源
无关，留在 endpoint 能力中造成归属错误。

**Migration**: 见 `webrtc-turn-selfservice` 能力（行为不变）。

### Requirement: 地址自定义

**Reason**: 行为不变，术语与资源名改为隧道，迁入 `tunnels` 能力。

**Migration**: 见 `tunnels` 能力「地址自定义」。
