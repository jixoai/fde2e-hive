# 邮件 DNS 与外部投递前置条件

> 状态（2026-12-02）：**外部收发未打通，属于 DNS/Resend Owner 闸门。**
> 站内投递已验证：`hiveowner@fde2e.com` → `gaubee@fde2e.com` 可送达；
> 外部投递被 Resend 拒绝：`550 The fde2e.com domain is not verified.`

## 现状

| 项 | 现状 | 影响 |
|---|---|---|
| Resend 域名验证 | `fde2e.com` 未验证 | 所有外部收件人（126/QQ/Gmail…）被中继拒绝 |
| `fde2e.com` MX | 不存在 | 外部无法投递到 `@fde2e.com` |
| Resend DKIM/SPF/DMARC | 未配置 | 即使验证通过也无法通过反垃圾检查 |
| 站内投递 | Stalwart 本地域 | `*@fde2e.com` 内部互发正常 |

## 必须由 Owner 完成的 DNS 变更

1. 登录 Resend Dashboard → **Domains** → 添加 `fde2e.com`。
2. 按 Resend 给出的记录逐条添加到 DNS（通常包含）：
   - DKIM：`resend._domainkey.fde2e.com` TXT
   - SPF：`send.fde2e.com` TXT/MX（以 Resend 当前控制台为准）
   - DMARC：`_dmarc.fde2e.com` TXT（建议 `v=DMARC1; p=none; rua=mailto:...`）
3. 在 Resend 点击 Verify，等待状态变成 **Verified**。
4. 入站邮件（可选但产品需要）：给 `fde2e.com` 添加 MX：
   - `MX 10 mail.fde2e.com.`
   - 并确保 `mail.fde2e.com` 的 25 端口可从公网访问、证书/主机名匹配。
5. 验证：
   ```bash
   dig +short TXT resend._domainkey.fde2e.com
   dig +short MX fde2e.com
   ```
6. 用 Webmail 向外部地址发送测试邮件；Resend Dashboard → Emails 应显示 Delivered。

## 代码侧已做的防护

- 发送结果区分 `queued` / `delivered=yes`：Webmail 不再把“中继已受理”误报成“已投递”。
- 附件上传限制与 BFF 对齐（50MB，nginx 流式转发）。
- 中继凭据只存在 `.env`，不写日志/审计；Resend API Key 当前无权读取 Domains（403），域名验证请在控制台完成。

## 验收

- [ ] Resend 域名 Verified
- [ ] `dig` 能看到 DKIM/SPF/DMARC
- [ ] 外部收件人真实收到（非垃圾箱）
- [ ] 外部回信能进入 `@fde2e.com` 邮箱（MX + 25 端口）
