# Proposal: feat-hive-mail-hardening（邮件平台加固与残留 P2）

## Why

邮件服务已上线，但三轴审查留下的 P2 与运维风险仍在：出站无日限额、管理面只靠 admin 角色
（API Token scope 未校验）、Stalwart 明文 admin 与 SnappyMail 共享默认网络、健康检查缺内存
提示、备份含 admin secret 且依赖冷备、relay 配置部分不生效、登录 argon2 并发无全局闸门。
这些不阻塞基本收发，但会阻碍 Webmail / 邮箱登录 / 多身份扩展。

本 change 把邮件平台的“可运营/可审计/可防御”补到与 Hive 其它内核同级。

## What Changes

- **出站限额**：每邮箱默认 200 封/日（env 可调）；超额拒绝并审计；暴露剩余额度。
- **API scope**：邮件管理/BFF 增加 `mail:read` / `mail:admin` scope；API Token 必须显式授权；
  browser session 仍走 admin 能力门。
- **网络隔离**：Stalwart admin 仅 API 内网可达；SnappyMail 只连 IMAP/SMTP；drop NET_RAW；
  文档更新 compose 拓扑。
- **健康/告警**：`/api/admin/mail/health` 增加内存提示、failed job 告警；管理页可见。
- **备份/证书**：备份加密（age/gpg，密钥独立）或至少排除 admin secret 的分离包；
  专用 `mail.fde2e.com` 证书替代泛域名私钥复制；恢复演练记录。
- **配置一致性**：`MAIL_RELAY_SECURITY` 生效、relay 同名更新、`MAIL_DOMAIN` 多域、
  env 校验；`env.example` 与实现对齐。
- **认证并发**：登录 + 自助重置共享 argon2 并发闸门（1–2），防 OOM。
- **UI polish**：44px 触控、loading 骨架同形、权限态、375 工具栏、配额 0% 观感。

## Impact

- Go：rate limit/scope/health/argon2 semaphore/config；新增测试与 OpenAPI。
- 部署：compose 网络、证书、备份脚本、cron、README。
- 前端：管理页健康条/触控/骨架；不改变主流程。
- 不改变：Stalwart 数据面/邮件数据格式；所有限额可配置、可回滚。

## Non-goals

- 不做内容反垃圾/DLP/归档合规（已决定外置 AI）。
- 不做多租户自定义域名邮箱。
- 不在本 change 实现 Webmail/邮箱登录（各自 change）。
