# 出站中继配置（Resend / 任意 SMTP relay）

> 归属：change `feat-hive-mail-hardening` 3.4。脚本：`configure-stalwart.py`
> （由 `bootstrap-stalwart.sh` 调用）。本文只描述 relay 配置；网络拓扑见
> `README.md`。

## 1. 环境变量

| 键 | 说明 |
|---|---|
| `MAIL_RELAY_HOST` | 中继主机，默认 `smtp.resend.com` |
| `MAIL_RELAY_PORT` | 中继端口，默认 `465` |
| `MAIL_RELAY_USER` | SMTP 用户名，默认 `resend` |
| `MAIL_RELAY_PASSWORD` | SMTP 密码；脚本只写入 `EnvironmentVariable` 引用，不读取/不打印 |
| `MAIL_RELAY_SECURITY` | `implicit`（默认）或 `starttls`，大小写不敏感 |

`MAIL_RELAY_SECURITY=implicit` 时写入 Stalwart `implicitTls=true`（465 隐式 TLS）；
`starttls` 时写入 `implicitTls=false`（如 587 STARTTLS）。空值回落 `implicit`。
非法值会让 Go API 启动失败，也会让 `configure-stalwart.py` 打印可读错误并以
非零退出；不会静默回退。

## 2. 幂等 upsert

`ensure_relay()` 按路由名 `resend` 查找现有 `x:MtaRoute`：

- 不存在：创建路由，日志 `relay: created`。
- 存在：比较 `host` / `port` / `username` / 密码引用 / `implicitTls`
  （以及 `protocol`、`allowInvalidCerts`），只更新漂移字段，日志
  `relay: updated (...)`；无漂移时 `relay: unchanged`。
- 不创建重复路由；同名的多余路由只告警并更新第一条，不删除。
- 其它非 `resend` 路由不读取、不修改、不删除。
- 日志只打印字段名，不打印密码或任何 secret。

密码比较说明：Stalwart 运行时从环境变量 `MAIL_RELAY_PASSWORD` 解析密码，脚本
不知道明文，因此比较的是 `auth.secret` 是否为
`{"@type":"EnvironmentVariable","variableName":"MAIL_RELAY_PASSWORD"}`。
密码值本身轮换只需更新 `.env` 并重建/重启 Stalwart，不需要改脚本。

## 3. 只读自检

```bash
python3 configure-stalwart.py --check
```

打印解析后的主域/附加域、relay host/port/user/security/implicitTls，不连接
Stalwart、不读取 `MAIL_RELAY_PASSWORD`。适合部署前核对 `.env` 与脚本理解一致。

## 4. MAIL_DOMAIN 多域边界

`MAIL_DOMAIN` 可写成逗号分隔列表，第一个是主域：

```dotenv
MAIL_DOMAIN=fde2e.com,example.org
```

- Go 启动时校验每个域名（归一化为小写；无 scheme/斜杠/空格，标签长度合法），
  拒绝空项、重复项和非法值；主域用于地址生成（`Address()`）、健康检查
  （MX/SPF/DMARC）、Stalwart 域与 `MAIL_HOSTNAME` 默认值。
- 附加域会登记进 `mail_domains`，插入时 `active=false`；主域保持 `active=true`。
  `active` 的既有语义只是「可作为 username@domain 默认域/身份回填的候选」
  （migration 0016 一次性回填使用），不是投递开关；本 change 没有任何运行时按
  `active` 选择投递域的代码。因此附加域登记为 inactive，避免它们被默认域选择
  命中，同时不影响外键。已存在的行一律 `ON CONFLICT DO NOTHING`，不删除、不
  改写 active；若主域被运维设为 inactive 会记录告警。
- **未实现**：附加域的投递路由、Stalwart `x:Domain` 开通/DKIM、地址生成与
  Webmail 身份校验仍只用主域。写入附加域地址前需要另立 change 扩展数据模型。

## 5. 部署后核对

```bash
sudo bash /opt/fde2e/hive/src/deploy/hive/mail/bootstrap-stalwart.sh
# bootstrap 先执行 configure-stalwart.py --check；非法 MAIL_DOMAIN/
# MAIL_RELAY_SECURITY 会在触碰 Stalwart 之前以非零退出。
# 关注 relay: created / updated / unchanged 与 invalid MAIL_RELAY_SECURITY
```

需要重启 Stalwart 的只有 `MtaStageData` 的 `from-header` 脚本；relay 路由更新
本身经 JMAP 立即生效。
