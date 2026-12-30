// deploy/hive/nginx/nginx-config.test.mjs — nginx vhost 静态断言（hive-account-domains 部署切片）
//
// 运行：node --test deploy/hive/nginx/nginx-config.test.mjs
//
// 本机若没有 nginx，仍以纯文本断言 location/路由规则（不依赖系统 nginx -t）：
//   - account.fde2e.com.conf：SPA/API/OIDC/CLI 路由、/api/admin/* 404、host-only cookie 无改写；
//   - accounts.fde2e.com.conf：旧域纯 302 重定向到 account.fde2e.com（无 proxy_pass/Set-Cookie）；
//   - hive.fde2e.com.conf：旧 OIDC 端点移除（410）、未登录页面 302 account ?redirectTo=、
//     不再 302 /api/*、保留 WS/SSE 特殊 location、旧管理台路径 308 收敛。
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const HERE = path.dirname(fileURLToPath(import.meta.url));
const HIVE_CONF = path.join(HERE, "hive.fde2e.com.conf");
const ACCOUNTS_CONF = path.join(HERE, "account.fde2e.com.conf");
const ACCOUNTS_LEGACY_CONF = path.join(HERE, "accounts.fde2e.com.conf");

const read = (file) => fs.readFileSync(file, "utf8");
/** 去掉注释行（# 开头）后用于反向断言，避免把解释性注释误当配置。 */
const active = (conf) =>
  conf
    .split("\n")
    .filter((line) => !line.trimStart().startsWith("#"))
    .join("\n");

/** 取出一个 location 块（支持嵌套；用于确认块内到底是 return 还是 proxy_pass）。 */
function locationBlock(conf, header) {
  const start = conf.indexOf(header);
  if (start === -1) return null;
  const open = conf.indexOf("{", start);
  if (open === -1) return null;
  let depth = 0;
  for (let i = open; i < conf.length; i += 1) {
    if (conf[i] === "{") depth += 1;
    else if (conf[i] === "}") {
      depth -= 1;
      if (depth === 0) return conf.slice(start, i + 1);
    }
  }
  return null;
}

test("account conf: 存在且 host/证书/SPA 根与既有 conf 约定一致", () => {
  const conf = read(ACCOUNTS_CONF);
  const ac = active(conf);
  // 80 与 443 两个 server 块都声明新主域 server_name
  const serverNames = [...ac.matchAll(/server_name\s+account\.fde2e\.com;/g)];
  assert.equal(serverNames.length, 2, "account conf 应在 80/443 两个 server 块声明 account.fde2e.com");
  assert.match(ac, /listen 80;[\s\S]*?server_name\s+account\.fde2e\.com;/);
  assert.match(ac, /listen 443 ssl http2;[\s\S]*?server_name\s+account\.fde2e\.com;/);
  // 新主域 conf 不得残留旧域 server_name（旧域只允许由 accounts.fde2e.com.conf 做 302）
  assert.doesNotMatch(ac, /server_name\s+accounts\.fde2e\.com/);
  assert.match(conf, /ssl_certificate\s+\/www\/alpha\/_ssl\/fullchain\.pem;/);
  assert.match(conf, /ssl_certificate_key\s+\/www\/alpha\/_ssl\/privkey\.pem;/);
  assert.match(conf, /root\s+\/www\/hive\/web;/);
  // http → https 301
  assert.match(conf, /listen 80;[\s\S]*?return 301 https:\/\/\$host\$request_uri;/);
});

test("account conf: /api/admin 不代理（404），/api/ 与 /healthz 反代到同一 API 进程", () => {
  const conf = read(ACCOUNTS_CONF);
  const adminExact = locationBlock(conf, "location = /api/admin");
  const adminPrefix = locationBlock(conf, "location ^~ /api/admin/");
  assert.ok(adminExact, "缺少 location = /api/admin");
  assert.ok(adminPrefix, "缺少 location ^~ /api/admin/");
  assert.match(adminExact, /return 404;/);
  assert.match(adminPrefix, /return 404;/);
  assert.doesNotMatch(adminExact, /proxy_pass/);
  assert.doesNotMatch(adminPrefix, /proxy_pass/);

  const apiPrefix = locationBlock(conf, "location /api/");
  assert.ok(apiPrefix, "缺少 location /api/");
  assert.match(apiPrefix, /proxy_pass http:\/\/127\.0\.0\.1:8804;/);
  const health = locationBlock(conf, "location = /healthz");
  assert.ok(health, "缺少 location = /healthz");
  assert.match(health, /proxy_pass http:\/\/127\.0\.0\.1:8804\/healthz;/);
});

test("account conf: OIDC 协议端点直达 API，consent 页与 /cli/authorize 走 SPA，/api/cli/token 反代", () => {
  const conf = read(ACCOUNTS_CONF);
  const discovery = locationBlock(conf, "location = /.well-known/openid-configuration");
  const jwks = locationBlock(conf, "location = /.well-known/jwks.json");
  assert.ok(discovery, "缺少 discovery location");
  assert.ok(jwks, "缺少 jwks location");
  assert.match(discovery, /proxy_pass http:\/\/127\.0\.0\.1:8804\/\.well-known\/openid-configuration;/);
  assert.match(jwks, /proxy_pass http:\/\/127\.0\.0\.1:8804\/\.well-known\/jwks\.json;/);
  // 未知 /.well-known/* 不落 SPA
  const wellKnownRest = locationBlock(conf, "location ^~ /.well-known/");
  assert.ok(wellKnownRest, "缺少其它 /.well-known/* 规则");
  assert.match(wellKnownRest, /return 404;/);

  const consent = locationBlock(conf, "location = /oauth/authorize/consent");
  assert.ok(consent, "缺少 /oauth/authorize/consent SPA location");
  assert.match(consent, /try_files \$uri \/index\.html;/);
  assert.doesNotMatch(consent, /proxy_pass/);

  const oauthPrefix = locationBlock(conf, "location ^~ /oauth/");
  assert.ok(oauthPrefix, "缺少 /oauth/ 协议端点 location");
  assert.match(oauthPrefix, /proxy_pass http:\/\/127\.0\.0\.1:8804;/);

  const cliAuthorize = locationBlock(conf, "location = /cli/authorize");
  assert.ok(cliAuthorize, "缺少 /cli/authorize SPA location");
  assert.match(cliAuthorize, /try_files \$uri \/index\.html;/);
  assert.doesNotMatch(cliAuthorize, /proxy_pass/);

  const cliToken = locationBlock(conf, "location = /api/cli/token");
  assert.ok(cliToken, "缺少 /api/cli/token location");
  assert.match(cliToken, /proxy_pass http:\/\/127\.0\.0\.1:8804;/);
  assert.match(cliToken, /add_header Cache-Control "no-store"/);
});

test("account conf: SPA 回退、WS/SSE 透传、CORS 由 API 处理、host-only cookie 无改写", () => {
  const conf = read(ACCOUNTS_CONF);
  const spa = locationBlock(conf, "location / {");
  assert.ok(spa, "缺少 SPA location /");
  assert.match(spa, /try_files \$uri \$uri\/ \/index\.html;/);

  const ws = locationBlock(conf, "location = /api/token-api/ws");
  assert.ok(ws, "缺少 WS location");
  assert.match(ws, /proxy_set_header Upgrade \$http_upgrade;/);
  assert.match(ws, /proxy_set_header Connection \$accounts_connection_upgrade;/);

  const sse = locationBlock(conf, "location /api/mail/webmail/events");
  assert.ok(sse, "缺少 SSE location");
  assert.match(sse, /proxy_buffering off;/);

  const paySse = locationBlock(conf, "location = /api/pay/events/stream");
  assert.ok(paySse, "缺少交易 SSE location");
  assert.match(paySse, /proxy_buffering off;/);
  assert.match(paySse, /proxy_read_timeout 3600s;/);

  // CORS 放行按 API 的 chat origins 逻辑（chatCORSMiddleware/originGuard）：nginx 不覆盖
  // Access-Control-* 头，也不写死 Origin。
  const ac = active(conf);
  assert.doesNotMatch(ac, /add_header\s+Access-Control-/i);
  assert.doesNotMatch(ac, /proxy_set_header\s+Origin\b/i);

  // host-only cookie：不设 Domain，不做 cookie 重写
  assert.doesNotMatch(ac, /proxy_cookie_domain/);
  assert.doesNotMatch(ac, /Domain=\.fde2e\.com/i);
});

test("hive conf: 旧 OIDC 协议端点已移除（410），不再直达 API", () => {
  const conf = read(HIVE_CONF);
  const hc = active(conf);
  assert.doesNotMatch(hc, /proxy_pass[^;]*well-known/);
  assert.doesNotMatch(hc, /\/oauth\/authorize\/consent/);
  const wellKnown = locationBlock(conf, "location ^~ /.well-known/");
  assert.ok(wellKnown, "缺少 /.well-known/ 移除规则");
  assert.match(wellKnown, /return 410;/);
  assert.doesNotMatch(wellKnown, /proxy_pass/);
  const oauth = locationBlock(conf, "location ^~ /oauth/");
  assert.ok(oauth, "缺少 /oauth/ 移除规则");
  assert.match(oauth, /return 410;/);
  assert.doesNotMatch(oauth, /proxy_pass/);
  const cliAuthorize = locationBlock(conf, "location = /cli/authorize");
  assert.ok(cliAuthorize, "缺少 /cli/authorize 移除规则");
  assert.match(cliAuthorize, /return 410;/);
  // 旧 loginType/密码直登/注册/Passkey 登录端点不再由 hive 域提供
  for (const p of [
    "/api/auth/login",
    "/api/auth/register/open",
    "/api/auth/register/invite",
    "/api/auth/webauthn/login/begin",
    "/api/auth/webauthn/login/finish",
  ]) {
    const block = locationBlock(conf, `location = ${p}`);
    assert.ok(block, `缺少 hive 域 ${p} 404 规则`);
    assert.match(block, /return 404;/);
  }
});

test("hive conf: 未登录页面 302 到 account ?redirectTo=，且仅页面请求（API 不 302）", () => {
  const conf = read(HIVE_CONF);
  // 未登录探针 + 401 重定向
  const probe = locationBlock(conf, "location = /_hive_auth_probe");
  assert.ok(probe, "缺少 auth_request 探针 location");
  assert.match(probe, /internal;/);
  assert.match(probe, /proxy_pass http:\/\/127\.0\.0\.1:8804\/api\/auth\/me;/);

  const spa = locationBlock(conf, "location / {");
  assert.ok(spa, "缺少 SPA location /");
  assert.match(spa, /auth_request \/_hive_auth_probe;/);
  assert.match(spa, /error_page 401 = @hive_login_redirect;/);
  // redirectTo 用 scheme://host+request_uri 并做 URL 编码
  const redirect = locationBlock(conf, "location @hive_login_redirect");
  assert.ok(redirect, "缺少 @hive_login_redirect");
  assert.match(redirect, /https:\/\/account\.fde2e\.com\/\?redirectTo=/);
  assert.match(redirect, /ngx\.var\.scheme/);
  assert.match(redirect, /ngx\.var\.host/);
  assert.match(redirect, /ngx\.var\.request_uri/);
  assert.match(redirect, /ngx\.escape_uri\(/);
  assert.match(redirect, /return 302 \$hive_login_target;/);
  // 回跳携带 sso_code 时放行到 SPA 完成换票，不能无限 302 回 accounts
  assert.match(redirect, /if \(\$arg_sso_code != ""\) \{[\s\S]*?rewrite \^ \/_hive_sso_index last;/);
  const ssoIndex = locationBlock(conf, "location = /_hive_sso_index");
  assert.ok(ssoIndex, "缺少 sso_code 的 SPA 入口 location");
  assert.match(ssoIndex, /internal;/);
  assert.match(ssoIndex, /try_files \/index\.html =404;/);

  // API location 保持 401，不触发 302
  const api = locationBlock(conf, "location /api/");
  assert.ok(api, "缺少 location /api/");
  assert.match(api, /proxy_pass http:\/\/127\.0\.0\.1:8804;/);
  assert.doesNotMatch(api, /return 302/);
  assert.doesNotMatch(api, /error_page 401/);
  assert.doesNotMatch(api, /auth_request/);
});

test("hive conf: 保留 WS/SSE 特殊 location 与 host-only cookie（无 Domain 改写）", () => {
  const conf = read(HIVE_CONF);
  const ws = locationBlock(conf, "location = /api/token-api/ws");
  assert.ok(ws, "缺少 WS location");
  assert.match(ws, /proxy_set_header Upgrade \$http_upgrade;/);
  assert.match(ws, /proxy_set_header Connection \$hive_connection_upgrade;/);
  for (const p of ["/api/admin/contact/events", "/api/mail/webmail/events"]) {
    const sse = locationBlock(conf, `location ${p}`);
    assert.ok(sse, `缺少 SSE location ${p}`);
    assert.match(sse, /proxy_buffering off;/);
    assert.match(sse, /proxy_set_header Connection "";/);
  }
  const ha = active(conf);
  assert.doesNotMatch(ha, /proxy_cookie_domain/);
  assert.doesNotMatch(ha, /Domain=\.fde2e\.com/i);
});

test("hive conf: 旧管理台路径 308 收敛到 console-ux canonical 路径", () => {
  const conf = read(HIVE_CONF);
  const rules = [
    ["/admin", "/users"],
    ["/admin/", "/users"],
    ["/admin/accounts", "/users"],
    ["/admin/capabilities", "/capabilities"],
    ["/admin/subaccounts", "/orgs"],
    ["/subaccounts", "/orgs"],
    ["/admin/settings", "/settings"],
    ["/admin/mailboxes", "/mailboxes"],
    ["/admin/domains", "/domains"],
    ["/admin/oauth-clients", "/oauth-clients"],
    ["/admin/tunnels", "/tunnels?mode=tunnel"],
  ];
  for (const [from, to] of rules) {
    const block = locationBlock(conf, `location = ${from} {`);
    assert.ok(block, `缺少 308 规则 ${from}`);
    const escaped = to.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
    assert.match(block, new RegExp(`return 308 ${escaped};`), `${from} 应 308 到 ${to}`);
  }
  // spec invite-registrations：/admin/invites 与 /invites 不保留重定向别名
  const hac = active(conf);
  assert.doesNotMatch(hac, /location\s+=\s+\/admin\/invites/);
  assert.doesNotMatch(hac, /location\s+=\s+\/invites/);
  // 旧 /admin/subaccounts 不再指向已收敛的 /subaccounts
  const sub = locationBlock(conf, "location = /admin/subaccounts {");
  assert.ok(sub && !/return 308 \/subaccounts;/.test(sub));
});

test("legacy accounts conf: 旧域纯 302 到 account，保留 path+query，无 proxy_pass/Set-Cookie", () => {
  assert.ok(fs.existsSync(ACCOUNTS_LEGACY_CONF), "缺少旧域重定向 conf");
  const conf = read(ACCOUNTS_LEGACY_CONF);
  const lc = active(conf);
  // 80 与 443 两个 server 块都声明旧域 server_name
  const serverNames = [...conf.matchAll(/server_name\s+accounts\.fde2e\.com;/g)];
  assert.equal(serverNames.length, 2, "旧域 conf 应在 80/443 两个 server 块声明 accounts.fde2e.com");
  // 两个 server 块都在 server 级 return 302 到新域并保留 $request_uri
  const returns = [...lc.matchAll(/return 302 https:\/\/account\.fde2e\.com\$request_uri;/g)];
  assert.equal(returns.length, 2, "旧域 conf 80/443 都应 return 302 https://account.fde2e.com$request_uri;");
  // 不代理、不写 cookie、没有 location 块
  assert.doesNotMatch(lc, /proxy_pass/);
  assert.doesNotMatch(lc, /Set-Cookie/i);
  assert.doesNotMatch(lc, /location\s/);
  // 证书复用泛证书
  assert.match(conf, /ssl_certificate\s+\/www\/alpha\/_ssl\/fullchain\.pem;/);
  assert.match(conf, /ssl_certificate_key\s+\/www\/alpha\/_ssl\/privkey\.pem;/);
});

test("pay conf: 白名单协议面反代 8810，控制面与 /admin 兜底 404，无 alpha-pay vhost", () => {
  const PAY_CONF = path.join(HERE, "pay.fde2e.com.conf");
  assert.ok(fs.existsSync(PAY_CONF), "缺少 pay.fde2e.com.conf");
  assert.ok(!fs.existsSync(path.join(HERE, "alpha-pay.fde2e.com.conf")), "alpha-pay 预交付 vhost 应已清理");
  const conf = read(PAY_CONF);
  const pc = active(conf);
  // 80/443 双块声明 pay.fde2e.com；复用泛证书
  const serverNames = [...pc.matchAll(/server_name\s+pay\.fde2e\.com;/g)];
  assert.equal(serverNames.length, 2, "pay conf 应在 80/443 两个 server 块声明 pay.fde2e.com");
  assert.match(pc, /listen 80;[\s\S]*?return 301 https:\/\/\$host\$request_uri;/);
  assert.match(conf, /ssl_certificate\s+\/www\/alpha\/_ssl\/fullchain\.pem;/);
  assert.match(conf, /ssl_certificate_key\s+\/www\/alpha\/_ssl\/privkey\.pem;/);
  // 健康探针 + 白名单精确/前缀 location 反代 127.0.0.1:8810
  for (const header of [
    "location = /healthz",
    "location = /readyz",
    "location /api/v1/",
    "location = /submit.php",
    "location = /mapi.php",
    "location = /api.php",
    "location = /api/pay/submit",
    "location = /api/pay/create",
    "location = /api/pay/query",
    "location = /api/pay/close",
    "location /api/merchant/",
    "location /checkout/",
    "location /api/public/v1/",
  ]) {
    const block = locationBlock(conf, header);
    assert.ok(block, `缺少 pay location ${header}`);
    assert.match(block, /proxy_pass http:\/\/127\.0\.0\.1:8810/, `${header} 应反代 8810`);
  }
  // 禁止 /api/pay/ 前缀（只有四条精确 V2 location，控制面 /api/pay/apps* 不得被转发）
  assert.doesNotMatch(pc, /location\s+\/api\/pay\//);
  // 兜底 404（/admin、/api/admin/*、控制面一律落此）
  const fallback = locationBlock(conf, "location / {");
  assert.ok(fallback, "缺少兜底 location /");
  assert.match(fallback, /return 404;/);
  assert.doesNotMatch(fallback, /proxy_pass/);
});
