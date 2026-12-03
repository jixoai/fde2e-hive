# webmail Specification

## Purpose
让已登录账号通过同源 BFF 安全地读写自己的邮箱：列表、读信、写信、附件、实时事件，以及显式同意后的远程图片代理。

## Requirements

### Requirement: 远程图片同源代理

Webmail SHALL 在用户显式同意加载远程图片后，通过 Hive 同源代理
`GET /api/mail/webmail/images?url=...` 获取图片；MUST NOT 让浏览器直连发件人外域。
代理 MUST 只允许当前登录会话且绑定当前邮箱，MUST 拒绝非 http/https、非 80/443、
环回/私网/链路本地/云元数据地址与非法重定向，MUST 限制 10 秒、8 MiB 与图片 MIME 白名单，
且 MUST NOT 转发 Cookie/Authorization。默认未同意时 MUST 继续阻止远程图片并保留 `data-blocked-src`。

#### Scenario: 显式加载远程图片

- **WHEN** 用户点击「加载远程图片」，邮件含 `https://cdn.example/a.png`
- **THEN** HTML 中 `img src` 指向 `/api/mail/webmail/images?url=...`；图片由 BFF 抓取并返回，
  浏览器不直接请求 `cdn.example`

#### Scenario: 私网/元数据地址被拒绝

- **WHEN** 代理收到 `http://127.0.0.1/`、`http://10.0.0.1/` 或 `http://169.254.169.254/`
- **THEN** 返回 400，不发起连接；重定向到这些地址同样被拒绝

#### Scenario: 默认阻止远程图片

- **WHEN** 用户未点击加载
- **THEN** HTML 不含可请求的远程 `src`，只保留 `data-blocked-src` 与拦截计数
