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
- [x] 1.3 创建/别名/重置管理端限流（按 admin + IP）；429 可读
  - 2026-12-04 已上线（`78fe757`）：有界令牌桶；创建+别名共享 30/60s burst30，重置
    10/60s burst10；鉴权/scope 先于扣额度；429 `E_RATE_LIMITED` + `Retry-After`。
  - 生产 E2E：同一管理员对不存在邮箱连续 11 次重置，前 10 次 404、第 11 次 429
    `Retry-After: 5`；无业务写入。Go 全量 + race 测试通过；spec strict 通过。

## 2. 网络与运行时

- [x] 2.1 Compose 网络隔离：API↔Stalwart admin 内网；SnappyMail 仅数据面；
  `cap_drop: NET_RAW`（如兼容）
  - 2026-12-04 已上线（`7c215e3`）：新增 `mail-net` bridge；stalwart 仅 mail-net，
    api/admin-sync 双网；dataplane/frps 仅 default；四服务 `cap_drop: NET_RAW`。
  - 生产验证：api→`http://stalwart:8080/healthz/live` rc=0；dataplane/frps DNS
    `no such host`/`bad address`；8809 仅 127.0.0.1；邮件端口 25/465/587/993 正常。
- [x] 2.2 Stalwart admin 不暴露给 SnappyMail；文档/健康验证
  - 2026-12-04：SnappyMail 已永久移除；8080 仅发布 127.0.0.1:8809；除 api/admin-sync
    外无容器在 mail-net。README 已更新验证命令；生产网络/端口已取证。
- [x] 2.3 登录 + 自助重置共享 argon2 并发闸门（1–2）；并发测试不 OOM
  - 2026-12-04 已上线（`b3ab736`/`4519000`）：容量 1 的 `passwordVerify` 覆盖登录、
    未知账号 dummy 校验与邮件自助重置；等待 10s+ctx 有界；自助重置槽位只覆盖
    argon2，`sync.Once`+defer 防泄漏；busy 429 带 Retry-After。
  - 测试：16 并发 waiter、重置/登录争用、慢引擎释放槽位、`-race` 全绿。

## 3. 健康/备份/证书

- [x] 3.1 health 增加内存提示、failed job 告警、relay TCP；管理页展示
  - 2026-12-04 已上线（`4d19966` + 前端 `00d75a7`）：健康接口新增
    `memoryAllocBytes`/`memoryUsedBytes`/`memorySysBytes`/`memoryLimitBytes`/
    `memoryWarning`；`memoryUsed = Sys - HeapReleased`，85% 阈值；failedJobs/relay TCP
    沿用并展示；管理页显示「内存 x/y MiB（接近上限）」。
  - 生产：`memoryUsed=24.7MB / limit=25.2MB`，`memoryWarning=true`，`relayOk=true`，
    `failedJobs=0`；API 容器仍 healthy。
- [x] 3.2 备份加密/分离 admin secret；恢复演练记录（冷备 + 临时容器）
  - 2026-12-05 已上线：加密 zip（AES-256，`MAIL_BACKUP_ZIP_PASSWORD` 只存 `.env` 0600）；
    `backup.sh` 冷备 Stalwart + PG dump，归档内 `.env` 剔除备份密码；`restore-drill.sh`
    在 `--network none` 临时容器恢复，优先 `/healthz/ready`，不碰生产。
  - 生产证据：`hive-mail-20261205-034746.zip`（1,427,173B，0600；3 成员），
    `mode=aes`；`--extract-only` PASS；完整演练 `network=none ready=200` PASS，
    无临时容器/目录残留；Stalwart 备份后 healthy。
- [x] 3.3 专用 `mail.fde2e.com` 证书（DNS-01）替代泛域名私钥复制；续期 hook
  - 2026-12-05 已上线（`1c938b5`）：HTTP-01 被境外到 80 的拦截阻断（403 Beaver），
    改用服务器已有 acme.sh `dns_ali` DNS-01；staging→生产签发 `CN=mail.fde2e.com`
    （SAN 仅该域），安装到 nginx `_ssl`（644/600）与 Stalwart `mail/tls`（640 2000），
    `mail-cert-reload.sh` 续期 reload + `tls-sync.sh` 同步；旧泛域名证书未改。
  - 生产验证：443/993/465/587/25 SAN=`mail.fde2e.com`、verify 0；`hive.fde2e.com`
    仍为 `*.fde2e.com`；acme 记录含 `mail.fde2e.com`（dns_ali）与 `*.fde2e.com`；
    回滚目录 `/opt/fde2e/hive/backup/cert-dns-20261205-013309`。
- [x] 3.4 `MAIL_RELAY_SECURITY` 生效；relay 同名更新；`MAIL_DOMAIN` 多域/`mail_domains` 校验
  - 2026-12-04 已上线（`65eb68b`/`2d90123`）：Go 严格校验 implicit|starttls；
    configure-stalwart.py 写入 `implicitTls`，relay 按名 upsert（只更新漂移字段，
    非 Relay 同名报错）；`MAIL_DOMAIN` CSV 主域+附加域校验，附加域登记为 inactive。
  - 生产：`x:MtaRoute/get` 仅 Mx/Local/Resend，Resend host=smtp.resend.com:465
    implicitTls=true，secret=MAIL_RELAY_PASSWORD；`--check` 通过。
  - 残余 P2：`--check` 未校验 MAIL_RELAY_PORT 范围；既有 active=true 附加域不会被
    自动纠正（需上线审计）。

## 4. UI polish

- [x] 4.1 44px 触控目标（移动端关键操作）
  - 2026-12-04 已上线（`00d75a7`/`78fe757`）：375 生产实测同步/新建/两个筛选/
    刷新均 44px；错误态重试/技术详情、加载远程图片、移除附件、密码对话框、
    清除搜索、复选框命中区均 ≥44；桌面密度不变；无横向溢出。
- [x] 4.2 loading 骨架与成功态同形；错误/权限态不泄露内部 slug
  - 2026-12-04：列表/阅读器/设置骨架补齐并与成功态对齐；`humanizeErrorMessage`
    统一 webmail/admin 错误，非 JSON 5xx 走人话，技术详情仅错误码；错误码映射与
    `apierr.go` 实际码对齐；Web 全量 60 files/576 tests 绿。
- [x] 4.3 375 筛选工具栏换行；配额 0% 可见；别名空态引导
  - 2026-12-04：375 筛选工具栏换行无溢出，刷新收进筛选行；0% 进度条 `min-w-2`
    可见；别名空态按角色给出「去邮箱管理→管理别名」或「联系管理员开通」。

## 5. 验证

- [x] 5.1 Go/Web/spec/OpenSpec 全绿；安全复核 P0/P1=0
  - Go 全量 `go test ./...` + `go vet ./...` 绿；Web 60 files/576 tests、typecheck、
    lint 0/0、build 绿；OpenAPI spec check、OpenSpec strict 绿。
  - 四路独立 reviewer 均 PASS/PASS WITH P2；无未修复 P0/P1。
- [x] 5.2 限额/scope/并发/网络隔离/备份恢复 E2E
  - 已完成：1.1 限额、1.2 scope、1.3 限流、2.1/2.2 网络隔离、3.1 健康、3.3 专用证书、
    3.4 relay 生产取证；2.3 并发由 unit/race 覆盖；3.2 加密备份 + 断网恢复演练 PASS。
- [x] 5.3 子仓提交推送；主仓指针；archive
  - 子仓 main `f8e7ca9` 已推送；主仓指针 `97ce4c89f` 已推送。
  - 3.2/3.3 均已完成，执行 archive。
