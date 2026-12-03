#!/usr/bin/env node
// Generate the OIDC Back-Channel Logout verification report. Facts below are
// copied from the commands recorded in the change; screenshots are captured
// from production by qa/backchannel-e2e/capture.mjs. The HTML is generated,
// never hand-edited.
import { existsSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const shots = (name) => join(here, "shots", name);
const img = (name, caption) =>
  existsSync(shots(name))
    ? `<figure><img src="shots/${name}" alt="${caption}" loading="lazy"/><figcaption>${caption}</figcaption></figure>`
    : `<p class="missing">缺少截图：${name}</p>`;

const contract = [
  ["discovery 声明", "GET https://hive.fde2e.com/.well-known/openid-configuration", "backchannel_logout_supported=true；backchannel_logout_session_supported=true", "PASS"],
  ["client 配置", "PATCH /api/admin/oauth/clients/echo-web", "https://echo.fde2e.com/v1/auth/oidc/hive/backchannel-logout", "PASS"],
  ["停用账号通知", "集成测试 TestBackchannelLogoutOnAdminBan", "mock RP 收到 aud=echo-web、sub=账号、无 sid、含 events 的 logout_token", "PASS"],
  ["登出携带 sid", "集成测试 TestBackchannelLogoutCarriesSessionID", "ID token 的 sid 与 logout_token 的 sid 完全一致", "PASS"],
  ["签名与 claims", "单测 TestSignLogoutTokenClaims", "kid 非空、typ=logout+jwt、iss/aud/iat/jti/sub/sid/events、无 nonce", "PASS"],
  ["重试与 4xx", "单测 TestBackchannelDeliveryRetriesServerErrors / StopsOn4xx / ExhaustsAttempts", "5xx 重试至 3 次、4xx 单次即停、总尝试 4 次", "PASS"],
  ["非法 URI", "单测 TestValidateBackchannelLogoutURI + DB CHECK", "非 HTTPS、userinfo、fragment 均拒绝", "PASS"],
  ["私网保护", "netguard 单测 + 出站 DialControl", "回环/私网/CGNAT/文档网段拒绝", "PASS"],
  ["审计", "oauth.backchannel_logout", "仅 clientId/status/attempts/httpStatus，无 token/URI", "PASS"],
  ["Echo 真实端点（登出）", "Echo 会话 /v1/auth/me 200 → Hive /api/auth/logout → Echo /v1/auth/me 401", "仅绑定该 sid 的 Echo 会话被撤销；其它会话保持不变；审计 delivered/200/1 次", "PASS"],
  ["Echo 真实端点（sub-only）", "测试账号改密 / 撤销授权 / 停用 → Echo 端点", "3 次均 delivered/httpStatus=200（改密、撤销、停用各 1 次）", "PASS"],
];

const commands = [
  ["server 全量测试", "TEST_DATABASE_URL=…/hive_test_bc go test ./...", "全部包 ok；httpapi 17.5s"],
  ["go vet", "go vet ./...", "无输出"],
  ["契约漂移", "go run ./cmd/hive spec check", "spec check: OK"],
  ["CLI 测试", "cd cli && go test ./...", "全部包 ok"],
  ["前端类型/测试", "pnpm --filter @fde2e-hive/web typecheck && test", "543 tests passed"],
  ["生产部署", "HIVE_TAG=go-202612040300 deploy/hive/deploy-go.sh", "api=200 site=200 healthz=200；schema version 21"],
];

const rows = (items) =>
  items.map((cells) => `<tr>${cells.map((cell) => `<td>${cell}</td>`).join("")}</tr>`).join("\n");

const html = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>Hive · OIDC Back-Channel Logout 验收</title>
<style>
  :root { color-scheme: light; --ink:#16181d; --muted:#5b6472; --line:#e3e7ee; --bg:#f6f8fb; --card:#fff; --ok:#0f7b4f; --warn:#9a6700; }
  * { box-sizing:border-box; }
  body { margin:0; background:var(--bg); color:var(--ink); font:15px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"PingFang SC","Hiragino Sans GB",sans-serif; }
  main { max-width:1080px; margin:0 auto; padding:40px 24px 80px; }
  h1 { font-size:30px; line-height:1.2; margin:0 0 8px; letter-spacing:-.02em; }
  h2 { font-size:20px; margin:40px 0 12px; }
  p.lead { color:var(--muted); margin:0 0 24px; }
  .meta { display:flex; flex-wrap:wrap; gap:8px 20px; color:var(--muted); font-size:13px; margin-bottom:28px; }
  .card { background:var(--card); border:1px solid var(--line); border-radius:14px; padding:20px; }
  table { width:100%; border-collapse:collapse; font-size:14px; }
  th,td { text-align:left; vertical-align:top; padding:10px 12px; border-bottom:1px solid var(--line); }
  th { color:var(--muted); font-weight:600; font-size:12px; text-transform:uppercase; letter-spacing:.06em; }
  tr:last-child td { border-bottom:0; }
  .pass { color:var(--ok); font-weight:600; }
  .pending { color:var(--warn); font-weight:600; }
  .facts { display:grid; grid-template-columns:repeat(auto-fit,minmax(220px,1fr)); gap:12px; }
  .fact { background:var(--card); border:1px solid var(--line); border-radius:12px; padding:14px 16px; }
  .fact b { display:block; font-size:20px; letter-spacing:-.01em; }
  .fact span { color:var(--muted); font-size:13px; }
  figure { margin:0 0 24px; background:var(--card); border:1px solid var(--line); border-radius:14px; overflow:hidden; }
  figure img { display:block; width:100%; height:auto; }
  figcaption { padding:12px 16px; color:var(--muted); font-size:13px; }
  .missing { padding:20px; background:#fff4f4; border:1px solid #f3c2c2; border-radius:12px; color:#a12b2b; }
  code { font:13px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace; background:#eef1f6; padding:1px 5px; border-radius:5px; }
  .note { border-left:3px solid #d0d7e2; padding:2px 0 2px 14px; color:var(--muted); }
</style>
</head>
<body>
<main>
  <p style="color:#5b6472;font-size:13px;letter-spacing:.08em;text-transform:uppercase">FDE2E Hive · 验收报告</p>
  <h1>OIDC Back-Channel Logout</h1>
  <p class="lead">账号停用、改密、撤销授权与浏览器登出时，向已授权 RP 异步投递签名的 logout_token。</p>
  <div class="meta">
    <span>日期 2026-12-04</span>
    <span>子仓提交 <code>0730737</code></span>
    <span>生产 tag <code>go-202612040300</code></span>
    <span>OpenSpec <code>feat-hive-oidc-backchannel-logout</code></span>
  </div>

  <div class="facts">
    <div class="fact"><b>2</b><span>discovery 标志上线</span></div>
    <div class="fact"><b>5</b><span>触发点：登出/停用/改密/重置/撤销</span></div>
    <div class="fact"><b>4</b><span>总尝试次数（首次 + 3 次重试）</span></div>
    <div class="fact"><b>0</b><span>审计中的 token 明文</span></div>
  </div>

  <h2>契约核对</h2>
  <div class="card">
    <table>
      <thead><tr><th>契约项</th><th>验证方式</th><th>结果</th><th>状态</th></tr></thead>
      <tbody>${rows(contract.map(([a, b, c, d]) => [a, `<code>${b}</code>`, c, `<span class="${d === "PASS" ? "pass" : "pending"}">${d}</span>`]))}</tbody>
    </table>
  </div>

  <h2>测试与发布</h2>
  <div class="card">
    <table>
      <thead><tr><th>项目</th><th>命令</th><th>结果</th></tr></thead>
      <tbody>${rows(commands.map(([a, b, c]) => [a, `<code>${b}</code>`, c]))}</tbody>
    </table>
  </div>

  <h2>生产截图</h2>
  ${img("oidc-clients-list-1440.png", "OIDC 应用列表：echo-web 已配置后台登出通知")}
  ${img("oidc-wizard-backchannel-1440.png", "注册向导第二步：后台登出通知（仅 HTTPS）")}
  ${img("oidc-echo-web-detail-1440.png", "echo-web 详情：backchannel_logout_uri 精确指向 Echo 端点")}

  <h2>结论</h2>
  <p class="note">Echo 接收端已上线并完成真实 E2E：浏览器登出后 Echo <code>/v1/auth/me</code> 从 200 变为 401，且只撤销绑定该 <code>sid</code> 的会话；改密、撤销授权、停用三个 sub-only 触发均被 Echo 以 200 接受。Hive 侧 change 已归档，<code>jixoai/fde2e-hive#3</code> 关闭。</p>
</main>
</body>
</html>
`;

writeFileSync(join(here, "report.html"), html);
console.log(`report written: ${join(here, "report.html")}`);
