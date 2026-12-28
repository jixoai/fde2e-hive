# 导航与权限系统一致（能力门补齐）

## Why

左侧导航只有部分条目挂了 `capability`（错误监控/技能库/联系线索/邮件），隧道、WebRTC、
Dive 远程配置、模型管理、Token API 等条目始终显示；同时这些模块缺少能力定义与后端能力校验，
导航可见性与真实权限不一致。Owner 反馈「左侧导航栏似乎不完全跟随权限系统去显示和隐藏」。

## What Changes

- 迁移 `0034_nav_capabilities.sql`：为 Dive/模型管理/Token API 补齐能力组与定义
  （`dive:read|write`、`models:read|write`、`tokenapi:read|write|reveal`）。
- 导航表全部模块条目挂 `capability`（隧道 `tunnels:read`、WebRTC `webrtc:read`、Dive
  `dive:read`、模型管理 `models:read`、Token API `tokenapi:read`）；保留 总览/账户/子账号 等
  面向所有登录者的条目与 admin 管理组。
- 路由为上述模块加 `CapabilityGate` 兜底（直接 URL 访问同样有权限态）。
- 服务端隧道/WebRTC/Dive/模型管理/Token API 在 scope 检查之外增加能力校验（admin 直通；
  `write` 蕴含 `read`），使导航与 API 同源。
- Web 能力目录/标签/令牌 scope 与测试同步。

## Non-goals

- 不改 admin 管理组与公开账户类页面（我的账户/已授权应用/子账号）。
- 不重构能力继承与过期语义。
