# webrtc-turn-selfservice Specification (delta: fix-hive-login-entry)

## MODIFIED Requirements

### Requirement: 「我的 WebRTC」页面

Web 控制台 SHALL 提供登录后可访问的 `/webrtc` 页面：一键「获取临时凭证」→ 展示可复制的
`iceServers` JSON、TTL 倒计时、今日配额（used/limit）；MUST 覆盖待领取（空）、加载、成功、
已过期与错误（429 配额、403 封禁、503 服务不可用、网络）状态；MUST 在 390/1280 宽度与亮暗
主题下可用。入口：hive 管理端「应用」组「WebRTC」条目（`webrtc:read`，admin 直通）与
accounts「我的应用」卡片（若可用）；accounts 用户端导航与顶栏账户菜单 MUST NOT 再有 WebRTC
入口。UI MUST 只组合 shadcn 官方底座件。

#### Scenario: 一键领取并复制

- **WHEN** 用户点击「获取临时凭证」
- **THEN** 页面展示 iceServers JSON、剩余有效时间与今日配额，复制按钮复制该 JSON

#### Scenario: 倒计时到期

- **WHEN** TTL 倒计时归零
- **THEN** 页面标记凭证已过期并提示重新获取，不继续展示为可用凭证

#### Scenario: 配额错误

- **WHEN** 领取返回 429
- **THEN** 页面显示配额耗尽说明与建议等待时间，提供重试入口
