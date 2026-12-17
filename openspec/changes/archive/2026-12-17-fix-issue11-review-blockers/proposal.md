## Why

PR #12 的独立复核发现多个 P1 阻塞项：P2P 失败后同一 transfer ID 无法重新打开 WebSocket，中止了自动回退；Android 新包轮换没有确认包名确实变化；command 服务允许空 allow-list，实际变成同组设备全部可调用，与文档中的“已授权设备”语义不一致；WebSocket 中继没有空闲和总时长限制，且每帧重复查询授权，容易长期占用连接和数据库资源。

## What Changes

- 允许受控 P2P 回退原因的未完成 transfer 以同一 transfer ID 重新建立 WebSocket，并补真实服务端回退集成测试。
- Android 签名服务注册时显式绑定应用包名并由 Hive 持久保存。`new-package` 轮换请求携带旧包名和新包名，服务端与持久化值对照并拒绝相同包名。
- 所有服务预设都要求显式 `--allow-device`，移除空列表代表全组开放的默认行为，并补未授权设备负控测试和文档说明。
- WebSocket 中继设置空闲和总时长上限、最小数据帧大小、按时间间隔复核授权，以及每账号和全局并发连接上限。

## Capabilities

### Modified Capabilities

- `private-device-services`：加强传输回退、Android 包身份轮换、服务授权边界和中继资源上限。

## Impact

修改服务端迁移、传输与轮换 API、CLI 参数、OpenAPI、README 和相关测试。现有未指定允许设备的服务将停用，需重新注册并明确授权列表；未绑定 Android 包名的旧签名服务也需重新注册。
