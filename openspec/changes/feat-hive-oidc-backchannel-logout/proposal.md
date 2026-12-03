# Proposal: OIDC Back-Channel Logout

## Why

Hive 停用账号、改密、撤销授权或登出后，已接入的 RP（Echo 等）无法及时感知；public client
不能 introspect，长期保存 refresh token 又会扩大凭据面。需要 provider 主动通知。

## What Changes

- `oidc_clients` 增加可选 `backchannel_logout_uri`（精确 HTTPS URI）。
- discovery 增加 `backchannel_logout_supported` 与 `backchannel_logout_session_supported`。
- 在账号停用、密码修改、撤销授权、登出时，向已授权且配置了 URI 的 client 异步 POST
  `logout_token=<JWT>`；`sub` 必填、`sid` 有则带，含标准 `events`，短 TTL、唯一 `jti`。
- 投递失败重试 3 次（4xx 不重试），结果写审计；不记录 token 明文。
- `echo-web` 配置 `https://echo.fde2e.com/v1/auth/oidc/hive/backchannel-logout`。

## Impact

- 后端：迁移、sqlc、provider 签名/投递、触发点、admin API/CLI。
- 前端：OIDC 应用注册向导与详情展示 `backchannelLogoutUri`。
- 跨仓：Echo 新增接收端点；失败不阻塞 Hive 主流程。
- 安全：SSRF 风险由“仅 HTTPS、精确注册、由管理员配置”控制；token 不落库、不写日志。
