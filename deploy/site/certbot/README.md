# `*.site.fde2e.com` 证书与 DNS（DNS-01）

生产边缘的 `80/443` 受备案拦截约束（见主仓 `.zcode/skills/fde2e-ops`），**不得**用 HTTP-01；
本体系一律 DNS-01。通配符证书 `*.site.fde2e.com` 覆盖 `<service>-<username>.site.fde2e.com`
这一层（恰好一个标签），apex `site.fde2e.com` 需单独列入证书（如需）。

## 1. DNS 记录（先在 DNS 服务商完成）

| 记录 | 名称 | 值 | 说明 |
|---|---|---|---|
| A | `site` | `<边缘服务器 IPv4>` | apex（可选，证书/说明页） |
| A | `*`（在 `site` 子域下，即 `*.site`） | `<边缘服务器 IPv4>` | 所有租户站点；IPv6 视服务器支持加 AAAA |
| TXT | `_acme-challenge.site` | certbot 动态写入 | DNS-01 挑战；通配证书需要 |

> 若 DNS 服务商不支持 `*.site` 通配 A 记录，则需按租户逐条建 A/AAAA；本 change 的
> 域名注册表是权威清单（`GET /api/domains?all=true`），可由运维脚本派生 DNS 记录。

## 2. 签发（一次性）

```bash
# 通配证书 + apex（按需）：手动 DNS-01
certbot certonly --manual --preferred-challenges dns \
  -d '*.site.fde2e.com' -d 'site.fde2e.com' \
  --cert-name site.fde2e.com

# certbot 会提示在 _acme-challenge.site.fde2e.com 添加 TXT；TTL 建议 60，
# 添加后用 `dig +short TXT _acme-challenge.site.fde2e.com` 确认生效再继续。
```

产物（默认）：
`/etc/letsencrypt/live/site.fde2e.com/fullchain.pem` 与 `privkey.pem`。
按 OpenResty 实际路径拷贝/软链（私钥 600），然后 `openresty -t && openresty -s reload`。

## 3. 续期（自动）

通配证书的 DNS-01 需要 DNS 服务商 API。任选其一：

- **certbot DNS 插件**（推荐，示例为 aliyun）；
- 自建 hook 脚本：把 `_acme-challenge` TXT 写入 DNS → 等待传播 → 续期 → 清理 TXT。

```bash
# 示例：安装 aliyun 插件后（插件与凭据按服务商文档配置，凭据文件 600，不入库）
certbot certonly --dns-aliyun --dns-aliyun-credentials /root/.secrets/aliyun.ini \
  -d '*.site.fde2e.com' -d 'site.fde2e.com' --cert-name site.fde2e.com

# 续期钩子：证书更新后同步到 OpenResty 并 reload
cat >/etc/letsencrypt/renewal-hooks/deploy/reload-openresty.sh <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
install -m 644 /etc/letsencrypt/live/site.fde2e.com/fullchain.pem /etc/nginx/certs/site.fde2e.com/fullchain.pem
install -m 600 /etc/letsencrypt/live/site.fde2e.com/privkey.pem   /etc/nginx/certs/site.fde2e.com/privkey.pem
openresty -t && openresty -s reload
EOF
chmod 700 /etc/letsencrypt/renewal-hooks/deploy/reload-openresty.sh
systemctl enable --now certbot.timer   # 或发行版对应的 timer/cron
```

## 4. 校验

```bash
# 证书覆盖（SNI）
echo | openssl s_client -connect app-alice.site.fde2e.com:443 -servername app-alice.site.fde2e.com 2>/dev/null \
  | openssl x509 -noout -subject -dates

# 网关与路由
curl -fsS https://app-alice.site.fde2e.com/healthz
curl -fsS https://app-alice.site.fde2e.com/ | head -40
```

> 未注册域名返回 site-worker 品牌化 404；证书错误应先查 DNS 传播与证书路径权限，
> 不要把 404 误判为证书问题。
