# Tasks: feat-webmail-remote-image-proxy

## 1. 实现

- [x] 1.1 `webmail.RemoteImageProxy`：URL/端口/公网 IP 校验、固定 IP 拨号、重定向复检
- [x] 1.2 代理抓取：10s/8 MiB/MIME 白名单；不转发 Cookie/Authorization
- [x] 1.3 sanitizer：显式加载时把远程图片重写为同源代理 URL
- [x] 1.4 huma `webmail-image-proxy` + 按账号限流；浏览器会话专属

## 2. 测试

- [x] 2.1 单测：私网/环回/元数据/非图片/超大/重定向到私网均拒绝
- [x] 2.2 单测：公网 httptest 图片成功；sanitizer 输出代理 URL
- [x] 2.3 集成：未登录 401、机器凭据 403、正常会话 200 图片

## 3. 验收

- [x] 3.1 Go/web/typecheck/lint/spec/CLI 平价全绿
- [ ] 3.2 生产：读带远程图片邮件 → 加载 → 图片经同源代理显示；直连外域为 0
- [ ] 3.3 部署、截图/日志证据、archive
