# Proposal: Webmail 远程图片代理

## Why

Webmail 读信默认阻止远程图片；用户点击「加载远程图片」后，后端当前仅保留原始
`http(s)` URL，而前端 sandbox iframe 的 CSP 只允许 `'self' data: blob: cid:`，
导致显式加载仍然看不到图片。更严重的是，若简单放开 CSP 到外域，会把用户 IP、
阅读时间和邮件标识直接泄露给发件人服务器。

## What Changes

- 新增同源图片代理 `GET /api/mail/webmail/images?url=...`，仅登录会话可用，绑定当前邮箱。
- 用户显式加载远程图片时，sanitizer 把远程 `img src` 重写为同源代理地址；iframe CSP 不变。
- 代理执行 SSRF 防护：只允许 http/https、80/443、公网 IP；拒绝环回/私网/链路本地/元数据地址；
  每次重定向重新校验；限制 10s、8 MiB、图片 MIME 白名单；不转发 Cookie/Authorization。
- 响应 `Cache-Control: private, max-age=300`、`X-Content-Type-Options: nosniff`、
  `Referrer-Policy: no-referrer`、`Content-Security-Policy: default-src 'none'; sandbox`。
- 新操作保持浏览器会话专属，不进入 CLI。

## Impact

- 后端：`server/internal/webmail` 增加代理抓取与 URL 校验；`httpapi` 增加 huma operation 与限流。
- 前端：无需改动（CSP 已允许 `'self'`）；测试断言代理 URL。
- 风险：SSRF/DNS rebinding/大文件/慢响应；通过 IP 校验、固定 IP 拨号、重定向复检、超时与大小上限控制。
