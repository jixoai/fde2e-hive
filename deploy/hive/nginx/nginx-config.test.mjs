// deploy/hive/nginx/nginx-config.test.mjs — nginx vhost 静态断言（hive-account-domains 部署切片）
//
// 运行：node --test deploy/hive/nginx/nginx-config.test.mjs
//
// 本机若没有 nginx，仍以纯文本断言 location/路由规则（不依赖系统 nginx -t）：
//   - account.fde2e.com.conf：SPA/API/OIDC/CLI 路由、/api/admin/* 404、host-only cookie 无改写；
//   - accounts.fde2e.com.conf：旧域纯 302 重定向到 account.fde2e.com（无 proxy_pass/Set-Cookie）；
//   - hive.fde2e.com.conf：旧 OIDC 端点移除（410）、页面请求不做 302（含 /login 由 SPA 回退，
//     无 auth_request/error_page/302）、不再 302 /api/*、保留 WS/SSE 特殊 location、旧管理台路径 308 收敛。
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const HERE = path.dirname(fileURLToPath(import.meta.url));
const HIVE_CONF = path.join(HERE, "hive.fde2e.com.conf");
const ACCOUNTS_CONF = path.join(HERE, "account.fde2e.com.conf");
const ACCOUNTS_LEGACY_CONF = path.join(HERE, "accounts.fde2e.com.conf");

// 旧域 log_format 精确 pin（与 account/hive 同款）：整段两行，只允许 $uri，无 query/无 Referer。
// 在线断言与变异自证共用这一个字面量，避免重复定义漂移。
const LEGACY_SAFE_LOG_FORMAT_PIN =
  /log_format accounts_legacy_safe '\$remote_addr - \$remote_user \[\$time_local\] "\$request_method \$uri \$server_protocol" '\s+'\$status \$body_bytes_sent "-" "\$http_user_agent"';/;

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

  const rechargeWs = locationBlock(conf, "location = /api/chat/recharge/ws");
  assert.ok(rechargeWs, "缺少 Chat 充值队列 WS location");
  assert.match(rechargeWs, /proxy_set_header Upgrade \$http_upgrade;/);
  assert.match(rechargeWs, /proxy_set_header Connection \$accounts_connection_upgrade;/);
  assert.match(rechargeWs, /proxy_read_timeout 3600s;/);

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

test("hive conf: 页面请求不做 302（SPA 回退直接 200），且仅页面请求（API 不 302）", () => {
  const conf = read(HIVE_CONF);
  const hc = active(conf);
  // 旧的未登录探针 / sso 入口 / 302 重定向块全部移除
  for (const gone of ["_hive_auth_probe", "@hive_login_redirect", "_hive_sso_index", "account.fde2e.com/?redirectTo="]) {
    assert.ok(!conf.includes(gone), `hive conf 不应再包含 ${gone}`);
  }
  const spa = locationBlock(conf, "location / {");
  assert.ok(spa, "缺少 SPA location /");
  assert.match(spa, /try_files \$uri \$uri\/ \/index\.html;/);
  assert.doesNotMatch(spa, /auth_request/);
  assert.doesNotMatch(spa, /error_page 401/);
  assert.doesNotMatch(spa, /return 302/);
  // 整个有效配置不再对页面 302 到 account（只有 legacy 308 / 80→443 301 等保留）
  assert.doesNotMatch(hc, /return 302/);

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
  const rechargeWs = locationBlock(conf, "location = /api/chat/recharge/ws");
  assert.ok(rechargeWs, "缺少 Chat 充值队列 WS location");
  assert.match(rechargeWs, /proxy_set_header Upgrade \$http_upgrade;/);
  assert.match(rechargeWs, /proxy_set_header Connection \$hive_connection_upgrade;/);
  assert.match(rechargeWs, /proxy_read_timeout 3600s;/);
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

test("api.chat conf: 零存储通讯面 /api/chat/ 与 /channel/ 反代 8804（WS 升级/SSE 关缓冲）", () => {
  const conf = read(path.join(HERE, "api.chat.fde2e.com.conf"));
  const apiChat = locationBlock(conf, "location ^~ /api/chat/ {");
  assert.ok(apiChat, "缺少 location ^~ /api/chat/");
  assert.match(apiChat, /proxy_pass http:\/\/127\.0\.0\.1:8804;/);
  assert.match(apiChat, /proxy_set_header Connection\s+"";/);
  assert.match(apiChat, /proxy_buffering off;/);
  assert.match(apiChat, /proxy_read_timeout\s+60s;/);
  // 零存储通讯面边缘并发帽（P1-N1）：只对 WS/SSE 长连接 location 计数且每 IP 放宽到 32
  assert.match(active(conf), /limit_conn_zone \$binary_remote_addr zone=prod_api_chat_conn:10m;/);
  const wsBlock = locationBlock(conf, "location = /api/chat/ws");
  assert.ok(wsBlock, "缺少 location = /api/chat/ws");
  assert.match(wsBlock, /limit_conn prod_api_chat_conn 32;/);
  assert.match(wsBlock, /proxy_set_header Upgrade\s+\$http_upgrade;/);
  assert.match(wsBlock, /proxy_set_header Connection\s+\$api_chat_connection_upgrade;/);
  const chatChannel = locationBlock(conf, "location ^~ /api/chat/channel/");
  assert.ok(chatChannel, "缺少 location ^~ /api/chat/channel/");
  assert.match(chatChannel, /limit_conn prod_api_chat_conn 32;/);
  // 其余 /api/chat/ REST 不套 limit_conn（NAT/单页并发短请求不被误拒），
  // 且 server 级不得声明 limit_conn prod_api_conn（否则会被本 location 继承，P2-N9）
  assert.doesNotMatch(apiChat, /limit_conn/);
  assert.doesNotMatch(apiChat, /limit_req/);
  const activeConf = active(conf);
  const serverStart = activeConf.indexOf("server {");
  const serverBlock = activeConf.slice(serverStart, activeConf.indexOf("location ", serverStart));
  assert.doesNotMatch(serverBlock, /limit_conn\s+prod_api_conn/, "server 级 limit_conn 会被 /api/chat/ 继承");
  const ledger = locationBlock(conf, "location /ledger/");
  assert.match(ledger, /limit_conn prod_api_conn 10;/);
  const v1 = locationBlock(conf, "location /v1/");
  assert.match(v1, /limit_conn prod_api_conn 10;/);
  assert.match(chatChannel, /proxy_request_buffering off;/);

  const channel = locationBlock(conf, "location ^~ /channel/");
  assert.ok(channel, "缺少 location ^~ /channel/");
  assert.match(channel, /rewrite \^\/channel\/\(\.\*\)\$ \/api\/chat\/channel\/\$1 break;/);
  assert.match(channel, /proxy_pass http:\/\/127\.0\.0\.1:8804;/);
  assert.match(channel, /proxy_buffering off;/);
  assert.match(channel, /limit_conn prod_api_chat_conn 32;/);
  assert.match(channel, /proxy_request_buffering off;/);

  // 原有 /ledger/ /v1/ /healthz 保留；边缘仍只服务 API
  for (const header of ["location /ledger/", "location /v1/", "location = /healthz"]) {
    const block = locationBlock(conf, header);
    assert.ok(block, `api.chat 缺少 ${header}`);
    assert.match(block, /proxy_pass http:\/\/127\.0\.0\.1:(13661|13663)/, `${header} 应反代 13661/13663`);
  }
  const fallback = locationBlock(conf, "location / {");
  assert.ok(fallback, "缺少 api.chat 兜底 location /");
  assert.match(fallback, /return 404/);
  assert.doesNotMatch(fallback, /proxy_pass/);
});

test("user.chat conf: 用户子域泛 vhost 反代 8804 保 Host / 专用证书 / 不写 cookie", () => {
  const conf = read(path.join(HERE, "user.chat.fde2e.com.conf"));
  const uc = active(conf);
  // 80/443 两个 server 块都用单标签 username 正则 server_name
  const names = [...uc.matchAll(/server_name "~\^\[a-z0-9\]\{3,30\}\\\.user\\\.chat\\\.fde2e\\\.com\$";/g)];
  assert.equal(names.length, 2, "user.chat conf 应在 80/443 两个 server 块声明 username 正则 server_name");
  assert.match(uc, /listen 80;[\s\S]*?return 301 https:\/\/\$host\$request_uri;/);
  // 证书必须是专用的 *.user.chat.fde2e.com（/www/user-chat/_ssl）
  assert.match(uc, /ssl_certificate\s+\/www\/user-chat\/_ssl\/fullchain\.pem;/);
  assert.match(uc, /ssl_certificate_key\s+\/www\/user-chat\/_ssl\/privkey\.pem;/);
  // 反代 8804 且保留 Host（Hive 按 Host 后缀识别子域）；不读不发 cookie
  assert.match(uc, /proxy_pass http:\/\/127\.0\.0\.1:8804;/);
  assert.match(uc, /proxy_set_header Host\s+\$host;/);
  assert.doesNotMatch(uc, /proxy_cookie_domain/);
  assert.doesNotMatch(uc, /add_header\s+Set-Cookie/i);
  // CORS 交给 Hive 网关（按 chat 允许源回显/`*`），边缘不改写 Origin
  assert.doesNotMatch(uc, /proxy_set_header\s+Origin\b/i);
  assert.doesNotMatch(uc, /add_header\s+Access-Control-/i);
  // 边缘限流（P0-2）：公开数据面每 IP 请求/并发帽
  assert.match(uc, /limit_req_zone \$binary_remote_addr zone=user_chat_req:10m rate=120r\/m;/);
  assert.match(uc, /limit_conn_zone \$binary_remote_addr zone=user_chat_conn:10m;/);
  const root = locationBlock(conf, "location / {");
  assert.ok(root, "缺少 user.chat 兜底 location /");
  assert.match(root, /limit_req zone=user_chat_req burst=20 nodelay;/);
  assert.match(root, /limit_conn user_chat_conn 32;/);
});

test("hive conf: 零存储通讯 /api/chat/ws 与 /api/chat/channel/ 长连接 location", () => {
  const conf = read(HIVE_CONF);
  const ws = locationBlock(conf, "location = /api/chat/ws");
  assert.ok(ws, "缺少 /api/chat/ws location");
  assert.match(ws, /proxy_pass http:\/\/127\.0\.0\.1:8804;/);
  assert.match(ws, /proxy_set_header Upgrade \$http_upgrade;/);
  assert.match(ws, /proxy_set_header Connection \$hive_connection_upgrade;/);
  assert.match(ws, /limit_conn hive_chat_conn 32;/);
  assert.match(active(conf), /limit_conn_zone \$binary_remote_addr zone=hive_chat_conn:10m;/);
  const channel = locationBlock(conf, "location ^~ /api/chat/channel/");
  assert.ok(channel, "缺少 /api/chat/channel/ location");
  assert.match(channel, /proxy_buffering off;/);
  assert.match(channel, /proxy_read_timeout 3600s;/);
  assert.match(channel, /limit_conn hive_chat_conn 32;/);
  assert.match(channel, /proxy_request_buffering off;/);
});

test("令牌快速登录：account/hive 两域访问日志不记录查询串与 Referer（任意编码的 token 均不落盘）并设 Referrer-Policy: no-referrer", () => {
  for (const [label, file, prefix] of [
    ["account", ACCOUNTS_CONF, "account"],
    ["hive", HIVE_CONF, "hive"],
  ]) {
    const conf = read(file);
    const ac = active(conf);
    // log_format 只用 $uri（不含 query）——不得出现 $request_uri / $args / $query_string / args=，
    // 因此 toke%6e=、tok%65n=、%74oken、大小写变体等任何编码都不会写入日志。
    assert.match(
      ac,
      new RegExp(`log_format ${prefix}_safe '\\$remote_addr - \\$remote_user \\[\\$time_local\\] "\\$request_method \\$uri \\$server_protocol" '\\s+'\\$status \\$body_bytes_sent "-" "\\$http_user_agent"';`, "s"),
      `${label} conf 缺少只记 $uri 的 log_format`,
    );
    const logFormat = ac.match(new RegExp(`log_format ${prefix}_safe [^;]+;`, "s"))?.[0] ?? "";
    assert.ok(logFormat.length > 0, `${label} conf 缺少 ${prefix}_safe log_format`);
    assert.doesNotMatch(logFormat, /\$request_uri/, `${label} log_format 不得记录 $request_uri（含 query）`);
    assert.doesNotMatch(logFormat, /\$args(?!_)/, `${label} log_format 不得记录 $args`);
    assert.doesNotMatch(logFormat, /\$query_string/, `${label} log_format 不得记录 $query_string`);
    assert.doesNotMatch(logFormat, /args=/, `${label} log_format 不得以 args= 形式记录查询串`);
    assert.doesNotMatch(logFormat, /\$http_referer/, `${label} log_format 不得记录 Referer（首访 URL 可能带 token）`);
    assert.match(logFormat, /"\$request_method \$uri \$server_protocol"/, `${label} log_format 请求行须用 $uri（不含 query）`);
    // 不再需要按编码枚举的 map denylist
    assert.doesNotMatch(ac, new RegExp(`map \\$request_uri \\$${prefix}_log_args`), `${label} conf 不应保留按编码枚举的 args 脱敏 map`);
    // 全 vhost 只用无 query 的 log_format；SPA location 显式使用同一 log_format
    assert.match(ac, new RegExp(`access_log [^;]+ ${prefix}_safe;`), `${label} conf 未使用无 query log_format`);
    const spa = locationBlock(conf, "location / {");
    assert.ok(spa, `${label} conf 缺少 SPA location /`);
    assert.match(spa, new RegExp(`access_log [^;]+ ${prefix}_safe;`), `${label} SPA location 未使用无 query log_format`);
    assert.doesNotMatch(ac, new RegExp(`${prefix}_safe_spa`), `${label} conf 不应再保留单独的 SPA 日志格式`);
    // 页面响应 Referrer-Policy 收紧为 no-referrer（令牌不入 Referer）
    assert.match(ac, /add_header Referrer-Policy no-referrer always;/);
    assert.doesNotMatch(ac, /Referrer-Policy strict-origin-when-cross-origin/);
    // /api/auth/token/validate 走既有 /api/ 反代
    const api = locationBlock(conf, "location /api/");
    assert.ok(api && /proxy_pass http:\/\/127\.0\.0\.1:8804;/.test(api), `${label} conf /api/ 反代 8804`);
  }
});

test("令牌快速登录：反代统一携带可信 X-Forwarded-Host（$host），旧域 301 vhost 同口径无 query 日志", () => {
  for (const [label, file] of [
    ["account", ACCOUNTS_CONF],
    ["hive", HIVE_CONF],
  ]) {
    const conf = read(file);
    const ac = active(conf);
    // 每个 proxy_set_header Host $host 后都有 X-Forwarded-Host $host（防客户端伪造 XFH 影响受众判定）
    const hostHeaders = (ac.match(/proxy_set_header Host \$host;/g) ?? []).length;
    const forwardedHosts = (ac.match(/proxy_set_header X-Forwarded-Host \$host;/g) ?? []).length;
    assert.ok(hostHeaders > 0, `${label} conf 无 proxy_set_header Host`);
    assert.equal(forwardedHosts, hostHeaders, `${label} conf X-Forwarded-Host 数量须与 Host 一致`);
  }
  const legacy = active(read(ACCOUNTS_LEGACY_CONF));
  assert.doesNotMatch(legacy, /map \$request_uri \$accounts_legacy_log_args/, "旧域 vhost 不应保留按编码枚举的 map");
  // Exact whole-format pin (same shape as account/hive): the format is
  // literally these two lines and nothing else, so appending $arg_token /
  // $request / $args / $query_string / $http_referer fails the match.
  assert.match(legacy, LEGACY_SAFE_LOG_FORMAT_PIN, "旧域 log_format 须精确 pin 为无 query/无 referer 的两行格式");
  const legacyLogFormat = legacy.match(/log_format accounts_legacy_safe [^;]+;/s)?.[0] ?? "";
  assert.ok(legacyLogFormat.length > 0, "旧域 vhost 缺少 log_format");
  assert.match(legacy, /access_log [^;]+ accounts_legacy_safe;/, "旧域 443 未使用无 query log_format");
  // 变异自证：往格式里追加任意变量（$arg_token / $request / $args / $query_string /
  // $http_referer）都必须被同一条精确正则拒绝，证明断言不是枚举 denylist。
  for (const injected of ["$arg_token", "$request", "$args", "$query_string", "$http_referer", "$request_uri"]) {
    const mutated = legacyLogFormat.replace(
      '"\$http_user_agent"\';',
      `"\$http_user_agent" ${injected}';`,
    );
    assert.notEqual(mutated, legacyLogFormat, `变异构造失败：${injected}`);
    assert.doesNotMatch(mutated, LEGACY_SAFE_LOG_FORMAT_PIN, `精确正则必须拒绝追加 ${injected} 的 log_format`);
  }
});

// 每个 listen 80 server 块都必须显式声明 access_log（safe 格式），不得继承 http 级 main
// 格式（main 的 $request 含 query，会把 ?token= 写进 access.log / 容器 stdout）。
const LISTEN_80_ACCESS_LOG_PIN = {
  [ACCOUNTS_CONF]: /access_log \/var\/log\/nginx\/account\.fde2e\.com\.access\.log account_safe;/,
  [HIVE_CONF]: /access_log \/var\/log\/nginx\/hive\.fde2e\.com\.access\.log hive_safe;/,
  [ACCOUNTS_LEGACY_CONF]: /access_log \/var\/log\/nginx\/accounts\.fde2e\.com\.access\.log accounts_legacy_safe;/,
};

function serverBlockWith80(conf) {
  const blocks = [...conf.matchAll(/server\s*\{[\s\S]*?\n\}/g)].map((m) => m[0]);
  return blocks.filter((b) => /\blisten\s+80\b/.test(b));
}

test("nginx 80 口 server 块显式使用 safe 日志格式（不继承 http 级 main），且 443 与 80 使用同一格式", () => {
  for (const [file, pin] of Object.entries(LISTEN_80_ACCESS_LOG_PIN)) {
    const label = path.basename(file);
    const ac = active(read(file));
    const blocks80 = serverBlockWith80(ac);
    assert.equal(blocks80.length, 1, `${label} 应有且仅有一个 listen 80 server 块`);
    const block = blocks80[0];
    assert.match(block, pin, `${label} 的 listen 80 块必须显式声明 safe access_log`);
    assert.doesNotMatch(block, /access_log\s+off/, `${label} 的 listen 80 块不应关闭日志（保持与 443 同格式）`);
    assert.doesNotMatch(block, /\bmain\b/, `${label} 的 listen 80 块不得使用 main 格式`);
    // 变异自证：删掉 80 块的 access_log 行后，同一条 pin 必须不再命中。
    const mutated = block.replace(/\n\s*access_log\s+[^;]+;/, "");
    assert.notEqual(mutated, block, `${label} 变异构造失败：未找到 80 块 access_log`);
    assert.doesNotMatch(mutated, pin, `${label} 删除 80 块 access_log 后必须失败（变异自证）`);
  }
});
