## 1. P1 修复

- [x] 1.1 修复 P2P fallback 后同 transfer ID 的 WebSocket 重连门禁。
- [x] 1.2 Android 服务注册时要求包名并由 Hive 持久保存；new-package 轮换对照持久包名并拒绝相同值。
- [x] 1.3 所有服务预设要求显式 allow-list，拒绝空列表的同组全开放语义。
- [x] 1.4 对 WebSocket 中继设置空闲和总时长上限、按时间间隔复核授权，并限制每账号及全局并发连接数。

## 2. 回归与契约

- [x] 2.1 增加服务端真实 P2P fallback 后 WS relay 集成测试。
- [x] 2.2 增加 Android 包名相同轮换拒绝测试。
- [x] 2.3 增加 Android 签名服务缺少包名注册拒绝测试和包名元数据迁移。
- [x] 2.4 增加 command 服务空授权列表拒绝和未授权设备访问测试。
- [x] 2.5 增加 WebSocket 中继超时、最小帧及并发上限测试。
- [x] 2.6 更新 OpenAPI、CLI 文档、服务 README 和 OpenSpec 规格增量；归档时将规格增量并入主规格。
- [x] 2.7 完成 Go、CLI、Web、OpenAPI、OpenSpec strict、actionlint 和 diff 验证。
