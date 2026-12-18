## Why

Issue #11 的发布流水线在等待 Apple 公证时长期占用 runner，多台构建设备还要分别保管签名材料。企业需要把受控的本地能力交给有权限的设备调用，并避免 APK、DMG 等大文件反复经过中心节点。

## What Changes

- 增加设备绑定、撤销、分组内服务注册与授权发现，提供 `hive device` 和 `hive service`。
- 将调用、结果领取与计量放在 Hive 控制面。设备优先协商 WebRTC DataChannel，连接失败自动回退有界 WebSocket 中继。
- 在提供方设备管理 Apple 钥匙串引用、Android 签名库及预设。支持持久受理后返回、后台签名公证、进度查询和产物领取。提供方可把本机 `gh` CLI 或其它工具登记为自定义服务。
- 跟进令牌权限、审计、OpenAPI、CLI 投影、集成测试及自托管运维说明。

## Capabilities

### New Capabilities

- `private-device-services`：设备间内部服务、异步任务、P2P/中继产物传输、签名公证与提供方本机命令调用。

### Modified Capabilities

无。

## Impact

变更 Go 服务端、PostgreSQL 迁移、Go CLI 与令牌权限说明。已有隧道仍由用户显式创建及连接。禁止把设备本地命令、私钥或发布凭证作为注册元数据上传，禁止通过调用方指定远端可执行程序。Hive 不负责提供方服务自己的回调或外部 CLI 业务；此类动作由提供方注册的本地服务实现。范围不含发布制品到商店、代申请 Apple 开发者身份或修改现有生产密钥。
