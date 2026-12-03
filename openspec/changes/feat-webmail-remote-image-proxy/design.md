# Design: Webmail 远程图片代理

## 数据流

1. `GET /api/mail/webmail/emails/{id}?remoteImages=1` → BFF 解析当前账号唯一 mailbox。
2. sanitizer 对绝对 `http(s)` 图片调用 `RemoteImageProxy`，输出
   `/api/mail/webmail/images?url=<urlencoded>`。
3. 浏览器 iframe（`sandbox="allow-same-origin"`）以 `'self'` 请求代理；BFF 再抓取远端。

## SSRF 防护

- URL：仅 http/https，禁止 userinfo；端口仅 80/443；host 必须含 `.` 或为公网 IP。
- DNS：`LookupIPAddr` 后逐个校验；任一候选为私网/环回/链路本地/组播/保留段则拒绝。
- 拨号：把已校验 IP 固定进 `DialContext`，TLS `ServerName` 用原 hostname，避免二次 DNS 解析。
- 重定向：手动循环最多 3 跳；每跳重新做完整校验；跨 scheme 只允许 http→https。
- 限制：10s 总超时、8 MiB 上限、`Content-Type` 仅 jpeg/png/gif/webp/avif/bmp/x-icon。
- 响应头：`private, max-age=300`、`nosniff`、`no-referrer`、CSP sandbox；不转发任何请求头。

## 限流

- 复用 `oidcRateLimiter`，按账号 120/min、burst 30；超额 429 + Retry-After。
- 失败统一 502/400，不泄露解析细节。

## 兼容

- `AllowRemoteImages=false` 行为不变：`data-blocked-src` + 计数。
- `AllowRemoteImages=true` 但代理不可用：图片 src 指向同源代理，由浏览器展示失败占位，不直连外域。
