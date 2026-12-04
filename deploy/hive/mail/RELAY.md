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

- Go 启动时校验每个域名（小写 DNS 名、无 scheme/斜杠/空格、标签长度合法），
  拒绝空项、重复项和非法值；主域用于地址生成（`Address()`）、健康检查
  （MX/SPF/DMARC）、Stalwart 域与 `MAIL_HOSTNAME` 默认值。
- 附加域会登记进 `mail_domains`（幂等 upsert，不删除/不停用其它行），供后续
  多域数据模型使用。
- **未实现**：附加域的投递路由、Stalwart `x:Domain` 开通/DKIM、地址生成与
  Webmail 身份校验仍只用主域。写入附加域地址前需要另立 change 扩展数据模型。

## 5. 部署后核对

```bash
sudo bash /opt/fde2e/hive/src/deploy/hive/mail/bootstrap-stalwart.sh
# 关注 relay: created / updated / unchanged 与 invalid MAIL_RELAY_SECURITY
```

需要重启 Stalwart 的只有 `MtaStageData` 的 `from-header` 脚本；relay 路由更新
本身经 JMAP 立即生效。
