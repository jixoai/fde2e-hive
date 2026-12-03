# Design: OIDC Back-Channel Logout

## 数据

- `oidc_clients.backchannel_logout_uri text NULL`，CHECK 为 `https://` 前缀；管理员 API/CLI/管理页可读写。
- `oidc_authorization_codes.session_id` 与 `oidc_refresh_tokens.session_id` 保存浏览器会话
  `sessions.id`（uuid 文本），使 ID token、刷新后的 ID token 与 logout token 使用同一个 `sid`。
- 目标 client：该账号存在 active consent、client 未停用、URI 非空；撤销单个授权时只通知该 client。

## logout_token

- 使用现有 active signing key（含 `kid`），RS256/ES256。
- claims：`iss`、`aud=client_id`、`iat`、`exp=iat+120s`、唯一 `jti`、`sub`、可选 `sid`、
  `events={"http://schemas.openid.net/event/backchannel-logout":{}}`；无 `nonce`。
- POST `application/x-www-form-urlencoded`，body 仅 `logout_token`；5s 超时。

## 投递

- 触发后异步执行，不阻塞登录/改密/登出事务；首次 + 最多 3 次重试（250ms/1s/2s）。
- 2xx 成功；3xx/4xx 立即失败；5xx/网络错误重试。结果写 `oauth.backchannel_logout` 审计，
  只含 client_id/status/attempts/httpStatus，不含 token 与 URI。
- 出站连接拒绝私网/回环地址（netguard），避免管理员配置错误或恶意 URI 触发 SSRF。
- 目标查询与签名同步完成后再投递；进程重启丢失未完成投递（首版接受，后续可加 outbox）。

## 触发点

- 浏览器登出：`sub + sid`，通知该账号全部有 consent 的 client。
- 账号停用/管理员重置密码/用户改密：`sub`，通知全部 client。
- 用户撤销单个 OIDC 授权：只通知该 client，`sub`（不带 `sid`，终止该 subject 的全部 RP 会话）。
