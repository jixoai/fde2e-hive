# Tasks

- [x] 1.1 迁移 `0034_nav_capabilities.sql`：dive/models/tokenapi 能力组与 7 项定义 + 现有非 admin 账号回填 plan 能力
- [x] 1.2 nav-items：隧道/WebRTC/Dive/模型管理/Token API 补 `capability`；新增 `sms:read` 短信服务条目
- [x] 1.3 router：tunnels/webrtc/dive/models/tokenapi/sms 路由加 `CapabilityGate` 权限态
- [x] 1.4 服务端：tunnels/webrtc/dive/models/tokenapi 能力校验（scope + capability 双门），新建账号自动授予 plan 默认能力
- [x] 1.5 Web 能力目录（36 项/14 组）/标签/令牌 scope 与测试同步
- [x] 1.6 服务端/Web 测试全绿，OpenSpec 归档与提交推送

## 审查门禁

- A 轴：能力目录（DB 与 Web 静态）一致，测试锁住项数与风险分布。
- B 轴：非 admin 无能力时导航隐藏且 API 403（前后端同源）；admin 直通不改。
- C 轴：命令面板与侧栏同源；页面权限态可读可归位。
