# Tasks: feat-hive-mail-hardening

## 1. 限额与授权

- [x] 1.1 出站日限额：每邮箱默认 200/日（`MAIL_DAILY_SEND_LIMIT` 可调），超额拒绝 + 审计 +
  健康/自助页显示剩余
  - 2026-12-04 已上线：migration 0022 `mail_daily_send`（address+UTC day 主键）；
    发送前原子预占、提交失败释放；429 `E_WEBMAIL_SEND_LIMIT` + 审计 reason `daily_limit`；
    `session.sendQuota` 返回 limit/used/remaining/resetsAt；/mail/settings 显示今日额度；
    管理端健康卡显示部署级出站限额。
  - 生产 E2E：额度 200 → 预置 200 后发送被 429 拒绝并显示「今日发送额度已用完」→
    恢复后 remaining=200；设置页显示 0/200；审计行 reason=daily_limit 已落库。
    提交失败释放额度由 Go 测试覆盖；Web 通知类型/文案测试补充。
- [x] 1.2 API Token scope：`mail:read` / `mail:admin`；管理/BFF 操作 `requireScope`；
  admin session 不被 scope 误伤
  - 2026-12-04 已上线：token 白名单加入 `mail:read` / `mail:admin`；12 个
    `/api/admin/mail*` 操作在 `requireAdmin` 后分别要求读/管理 scope；browser
    session 由 `HasScope` 直接放行。令牌创建 UI/人话字典同步 9 项。
  - 生产 E2E：mail:read 令牌 list=200、create=403；mail:read+mail:admin list=200、
    create 进入参数校验（404，非 403）；仅 mail:admin list=403；browser session
    list=200；3 个测试令牌已撤销。Go `TestAdminMailTokenScopes` + Web 559 全绿。
- [ ] 1.3 创建/别名/重置管理端限流（按 admin + IP）；429 可读

## 2. 网络与运行时

- [ ] 2.1 Compose 网络隔离：API↔Stalwart admin 内网；SnappyMail 仅数据面；
  `cap_drop: NET_RAW`（如兼容）
- [ ] 2.2 Stalwart admin 不暴露给 SnappyMail；文档/健康验证
- [ ] 2.3 登录 + 自助重置共享 argon2 并发闸门（1–2）；并发测试不 OOM

## 3. 健康/备份/证书

- [ ] 3.1 health 增加内存提示、failed job 告警、relay TCP；管理页展示
- [ ] 3.2 备份加密/分离 admin secret；恢复演练记录（冷备 + 临时容器）
- [ ] 3.3 专用 `mail.fde2e.com` 证书（DNS-01）替代泛域名私钥复制；续期 hook
- [ ] 3.4 `MAIL_RELAY_SECURITY` 生效；relay 同名更新；`MAIL_DOMAIN` 多域/`mail_domains` 校验

## 4. UI polish

- [ ] 4.1 44px 触控目标（移动端关键操作）
- [ ] 4.2 loading 骨架与成功态同形；错误/权限态不泄露内部 slug
- [ ] 4.3 375 筛选工具栏换行；配额 0% 可见；别名空态引导

## 5. 验证

- [ ] 5.1 Go/Web/spec/OpenSpec 全绿；安全复核 P0/P1=0
- [ ] 5.2 限额/scope/并发/网络隔离/备份恢复 E2E
- [ ] 5.3 子仓提交推送；主仓指针；archive
