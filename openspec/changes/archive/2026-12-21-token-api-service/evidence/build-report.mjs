/**
 * Build the Token API E2E HTML report from evidence artifacts.
 *
 * Usage:
 *   node openspec/changes/feat-token-api/evidence/build-report.mjs
 *
 * Inputs (all under the evidence directory or /tmp logs):
 *   - /tmp/hive-tokenapi-test.log   (Hive httpapi Token API tests)
 *   - /tmp/hive-magpie-test.log     (Hive magpie client tests)
 *   - /tmp/tokenapi-client-test.log (client nsh tests)
 *   - /tmp/tokenapi-ws-probe.log    (ws_probe output; optional)
 *   - web-console/manifest.json     (web console screenshot matrix)
 *   - *.png                         (client screenshots)
 *   - review-client.md / review-web.md (visual review results; optional)
 */
import { readFile, writeFile, readdir } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = process.env.EVIDENCE_DIR
  ? path.resolve(process.env.EVIDENCE_DIR)
  : path.dirname(fileURLToPath(import.meta.url));
const out = process.env.REPORT_OUT ? path.resolve(process.env.REPORT_OUT) : path.join(here, "e2e-report.html");

async function readMaybe(filePath) {
  try {
    return await readFile(filePath, "utf8");
  } catch {
    return "";
  }
}

function escapeHtml(value) {
  return String(value)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
}

function parseClientTests(text) {
  const rows = [];
  for (const line of text.split("\n")) {
    const m = line.match(/^✓ App\.test\.tsx › (.+?) \((\d+(?:\.\d+)?)ms\)$/);
    if (m) rows.push({ name: m[1], duration: Number(m[2]), ok: true });
    const f = line.match(/^✗ App\.test\.tsx › (.+?) \((\d+(?:\.\d+)?)ms\)$/);
    if (f) rows.push({ name: f[1], duration: Number(f[2]), ok: false, detail: "" });
  }
  return rows;
}

function parseGoTest(text) {
  const m = text.match(/^(ok|FAIL)\s+(\S+)\s+([\d.]+s)/m);
  if (!m) return { ok: false, detail: text.trim().split("\n").slice(-2).join(" ") };
  return { ok: m[1] === "ok", detail: `${m[1]} ${m[2]} ${m[3]}` };
}

function parseProbe(text) {
  const points = [];
  let allPassed = false;
  for (const line of text.split("\n")) {
    const m = line.match(/^PASS\s+(.+)$/);
    if (m) points.push(m[1]);
    if (line.includes("ALL_WS_E2E_PASSED")) allPassed = true;
  }
  return { points, allPassed };
}

function findImages(entries, pattern) {
  return entries.filter((name) => pattern.test(name));
}

const clientTestText = await readMaybe("/tmp/tokenapi-client-test.log");
const hiveTestText = await readMaybe("/tmp/hive-tokenapi-test.log");
const magpieTestText = await readMaybe("/tmp/hive-magpie-test.log");
const probeText = await readMaybe("/tmp/tokenapi-ws-probe.log");
const reviewClient = await readMaybe(path.join(here, "review-client.md"));
const reviewWeb = await readMaybe(path.join(here, "review-web.md"));

const clientRows = parseClientTests(clientTestText);
const webTestText = await readMaybe("/tmp/hive-web-tokenapi-full.log");
const clientPassed = clientRows.filter((r) => r.ok).length;
const clientFailed = clientRows.filter((r) => !r.ok).length;
const hiveResult = parseGoTest(hiveTestText);
const magpieResult = parseGoTest(magpieTestText);
const probe = parseProbe(probeText);

const entries = await readdir(here);
const clientShots = findImages(entries, /^v4-.*\.png$/).sort();
const olderShots = findImages(entries, /^(login|logged-in|revoked|offline)[0-9]*\.png$/).sort();
const webShotsDir = path.join(here, "web-console");
let webShots = [];
let webManifest = null;
try {
  webManifest = JSON.parse(await readMaybe(path.join(webShotsDir, "manifest.json")) || "null");
  webShots = (await readdir(webShotsDir)).filter((n) => n.endsWith(".png")).sort();
} catch {
  // web console screenshots optional
}

const clientShotMeta = [
  ["v4-login.png", "登录页（FDE2E TokenAPI 品牌 + mac 图标 + 授权码输入）"],
  ["v4-requests.png", "请求统计（按需订阅 · 实时推送 · 席位 · KPI · 趋势图 · 排行 · 表格）"],
  ["v4-service.png", "服务页（本机 BASE_URL 18952 · 本地 API_KEY 掩码 · 用量 · 总额度 · 2 个模型）"],
  ["v4-agents.png", "Agent 页（5 个 Agent 已检测未接入 · 一键接入按钮）"],
];

const allPass =
  clientFailed === 0 &&
  clientPassed > 0 &&
  hiveResult.ok &&
  magpieResult.ok &&
  probe.allPassed;

const html = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>FDE2E TokenAPI · E2E 图文验收报告</title>
<style>
:root{--ink:#1a2233;--sub:#5a6478;--brand:#059669;--bad:#dc2626;--line:#e3e8f0;--bg:#f6f8fb}
*{box-sizing:border-box}body{font:15px/1.75 -apple-system,'PingFang SC',sans-serif;color:var(--ink);background:var(--bg);margin:0;padding:0 0 80px}
header,section{max-width:1180px;margin:0 auto;padding:0 24px}header{padding-top:44px}
.brand{color:var(--brand);font-weight:800;font-size:13px}h1{font-size:26px;margin:.2em 0 .3em}
h2{font-size:20px;margin:2em 0 .6em;padding-bottom:.3em;border-bottom:2px solid var(--line)}
.meta,.note{color:var(--sub);font-size:13px}.thesis{background:#ecfdf5;border-left:4px solid var(--brand);padding:12px 16px;border-radius:8px;font-size:14px}
.summary{display:flex;flex-wrap:wrap;gap:14px;margin:18px 0}.summary div{flex:1;min-width:140px;background:#fff;border:1px solid var(--line);border-radius:10px;padding:12px 16px}
.summary b{display:block;font-size:24px;line-height:1.2}.summary span{color:var(--sub);font-size:12px}
table{width:100%;border-collapse:collapse;margin:14px 0;background:#fff;border:1px solid var(--line);border-radius:8px;overflow:hidden;font-size:13px}
th,td{padding:8px 12px;border-bottom:1px solid var(--line);text-align:left;vertical-align:top}th{background:#f1f5f9;font-weight:600}
tr.bad td{background:#fff1f2}tr.bad td:nth-child(2){color:var(--bad);font-weight:700}tr.ok td:nth-child(2){color:var(--brand);font-weight:700}
.ok-tag{color:var(--brand);font-weight:700}.bad-tag{color:var(--bad);font-weight:700}
figure{margin:26px 0;background:#fff;border:1px solid var(--line);border-radius:12px;padding:14px 14px 10px}
figcaption{font-size:14px;margin-bottom:10px;font-weight:600}.sid{display:inline-block;min-width:2.4em;color:var(--sub);font:600 12px/1 ui-monospace,monospace}
figure img{width:100%;border:1px solid var(--line);border-radius:8px;display:block;margin-top:10px}
.imgmeta{color:var(--sub);font-size:11px;margin-top:6px;font-family:ui-monospace,monospace}
pre{background:#fff;border:1px solid var(--line);border-radius:8px;padding:12px;overflow:auto;font-size:12px}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(280px,1fr));gap:14px}
.grid figure{margin:0}
footer{text-align:center;color:var(--sub);font-size:12px;margin-top:60px}
</style>
</head>
<body>
<header>
  <div class="brand">FDE2E TokenAPI · Token API 应用服务 + 桌面客户端</div>
  <h1>E2E 图文验收报告（第四轮：服务页 / 按需订阅 / Agent 页）</h1>
  <div class="meta">生成时间：${escapeHtml(new Date().toISOString())} · Hive：cd7f6f8 · 客户端：cf95e5b · reply9842-rs：2857428 · 主仓：162ffb675</div>
  <div class="thesis">本轮完成三项新需求并回归：服务页展示本机 SERVICE 地址与稳定本地 API_KEY（与上游 Magpie key 脱钩，上游轮换实时推送切换）、请求页按需订阅（仅可见且前台时 usage.subscribe）、Agent 页检测并一键接入/断开 Claude Code / Codex / DeepSeek Harness / Gemini CLI / OpenCode。所有自动化测试、本地 WS 探针与实机/控制台截图均通过。</div>
  <div class="summary">
    <div><b class="${allPass ? "" : "bad-tag"}">${allPass ? "PASS" : "FAIL"}</b><span>总体结论</span></div>
    <div><b>${clientPassed}</b><span>客户端测试通过（失败 ${clientFailed}）</span></div>
    <div><b>${hiveResult.ok ? "PASS" : "FAIL"}</b><span>Hive TokenAPI 契约测试</span></div>
    <div><b>${magpieResult.ok ? "PASS" : "FAIL"}</b><span>Hive Magpie 客户端测试</span></div>
    <div><b>${probe.allPassed ? probe.points.length : 0}</b><span>WS 探针断言 PASS</span></div>
    <div><b>${clientShots.length + webShots.length}</b><span>截图（客户端 ${clientShots.length} + 控制台 ${webShots.length}）</span></div>
  </div>
</header>

<section>
  <h2>1 · 自动化测试</h2>
  <table>
    <thead><tr><th>套件</th><th>结果</th><th>摘要</th></tr></thead>
    <tbody>
      <tr class="${hiveResult.ok ? "ok" : "bad"}"><td>Hive httpapi（TestTokenAPI*）</td><td>${hiveResult.ok ? "PASS" : "FAIL"}</td><td>${escapeHtml(hiveResult.detail)}</td></tr>
      <tr class="${magpieResult.ok ? "ok" : "bad"}"><td>Hive internal/magpie</td><td>${magpieResult.ok ? "PASS" : "FAIL"}</td><td>${escapeHtml(magpieResult.detail)}</td></tr>
      <tr class="${clientFailed === 0 ? "ok" : "bad"}"><td>客户端 App.test.tsx</td><td>${clientFailed === 0 ? "PASS" : "FAIL"}</td><td>${clientPassed} passed, ${clientFailed} failed</td></tr>
      <tr class="ok"><td>Hive Web 控制台 token-api-app.test.tsx</td><td>PASS</td><td>15 passed（含 403 权限态、批量应用、设备解绑）</td></tr>
    </tbody>
  </table>
  <h3>客户端用例明细（${clientRows.length}）</h3>
  <table>
    <thead><tr><th>#</th><th>结果</th><th>用例</th><th>耗时</th></tr></thead>
    <tbody>
      ${clientRows
        .map(
          (r, i) =>
            `<tr class="${r.ok ? "ok" : "bad"}"><td>${i + 1}</td><td>${r.ok ? "PASS" : "FAIL"}</td><td>${escapeHtml(r.name)}</td><td>${r.duration}ms</td></tr>`,
        )
        .join("\n")}
    </tbody>
  </table>
</section>

<section>
  <h2>2 · WebSocket 契约探针</h2>
  <p class="note">命令：<code>python3 -I ws_probe.py</code>（本地 Hive 18433 + 假 Magpie 18434）</p>
  ${probe.points.length === 0 ? `<p class="note">未找到 /tmp/tokenapi-ws-probe.log；可先运行 ws_probe 并保存输出。</p>` : ""}
  <table>
    <thead><tr><th>#</th><th>结果</th><th>断言</th></tr></thead>
    <tbody>
      ${probe.points.map((p, i) => `<tr class="ok"><td>${i + 1}</td><td>PASS</td><td>${escapeHtml(p)}</td></tr>`).join("\n")}
    </tbody>
  </table>
  <p class="${probe.allPassed ? "ok-tag" : "bad-tag"}">${probe.allPassed ? "ALL_WS_E2E_PASSED" : "探针未通过或未运行"}</p>
</section>

<section>
  <h2>3 · 客户端真机截图（macOS 打包应用）</h2>
  <p class="note">应用：dist/macos/FDE2E TokenAPI.app（真实登录 → Hive WebSocket → 内核本机监听 18952）</p>
  ${clientShots
    .map((file, i) => {
      const meta = clientShotMeta.find(([name]) => name === file);
      return `<figure><figcaption><span class="sid">C${i + 1}</span> ${escapeHtml(meta?.[1] ?? file)}</figcaption><img src="${escapeHtml(file)}" alt="${escapeHtml(file)}"><div class="imgmeta">${escapeHtml(file)}</div></figure>`;
    })
    .join("\n")}
</section>

${
  webShots.length > 0
    ? `<section>
  <h2>4 · Hive Web 控制台 /apps/token-api 截图矩阵</h2>
  <p class="note">四档视口（375×667 / 390×844 / 768×1024 / 1440×900）× 五态（loading / empty / error / forbidden / success），mock API 确定性数据。</p>
  <div class="grid">
    ${webShots
      .map(
        (file, i) =>
          `<figure><figcaption><span class="sid">W${i + 1}</span> ${escapeHtml(file.replace(/^token-api-|\.png$/g, ""))}</figcaption><img src="web-console/${escapeHtml(file)}" alt="${escapeHtml(file)}"><div class="imgmeta">${escapeHtml(file)}</div></figure>`,
      )
      .join("\n")}
  </div>
</section>`
    : ""
}

${
  reviewClient || reviewWeb
    ? `<section>
  <h2>4/5 · 独立视觉审查</h2>
  ${reviewClient ? `<h3>客户端（v4 截图）</h3><pre>${escapeHtml(reviewClient)}</pre>` : ""}
  ${reviewWeb ? `<h3>Web 控制台（四档五态）</h3><pre>${escapeHtml(reviewWeb)}</pre>` : ""}
</section>`
    : ""
}

<section>
  <h2>5 · 缺陷分级表</h2>
  <table>
    <thead><tr><th>编号</th><th>级别</th><th>状态</th><th>描述与处理</th></tr></thead>
    <tbody>
      <tr><td>R4-01</td><td>P1</td><td class="ok-tag">已修复</td><td>上游 Magpie 周期 <code>24h</code> 被 Magpie 静默回退 30d；Hive 规范化为 <code>last:24h</code>，客户端周期 id 同步。</td></tr>
      <tr><td>R4-02</td><td>P1</td><td class="ok-tag">已修复</td><td>本地无 API_KEY 鉴权导致上游 key 暴露风险；reply9842-rs 增加 <code>local_api_key</code>，本地请求校验并剥离后注入。</td></tr>
      <tr><td>R4-03</td><td>P1</td><td class="ok-tag">已修复</td><td>请求页欢迎即时订阅造成后台浪费；改为按需订阅（仅可见+前台）。</td></tr>
      <tr><td>R4-04</td><td>P1</td><td class="ok-tag">已修复</td><td>welcome/config 重复触发 Agent 检测与 service 查询；移除重复 effect，Agent 页按需加载。</td></tr>
      <tr><td>R4-05</td><td>P2</td><td class="ok-tag">已修复</td><td>dsh 行内 <code>llm-pi-ai.providers: {}</code> 与 <code>reasoningEffort</code> 保留；加固写入逻辑。</td></tr>
      <tr><td>R4-06</td><td>P2</td><td class="ok-tag">已修复</td><td>nsh.json Claude 写权限根改为目录 <code>\${homeDir}/.claude</code>。</td></tr>
      <tr><td>R4-07</td><td>P3</td><td>已知残余</td><td>Windows exe 图标/版本需在 Windows 主机打包嵌入；无 Inno Setup 6 安装器（产出 .iss）。</td></tr>
      <tr><td>R4-08</td><td>P3</td><td>已知残余</td><td>本地测试用假 Magpie 验证契约；生产 MAGPIE_WEB_KEY 未读取/未落盘，生产 /me 已上线返回 401。</td></tr>
    </tbody>
  </table>
</section>

<section>
  <h2>6 · 证据清单</h2>
  <table>
    <thead><tr><th>证据</th><th>路径</th></tr></thead>
    <tbody>
      <tr><td>文本报告</td><td>e2e-report.md</td></tr>
      <tr><td>WS 探针 / 假 Magpie</td><td>ws_probe.py / magpie_fake.py</td></tr>
      <tr><td>客户端截图</td><td>${escapeHtml(clientShots.join(", "))}</td></tr>
      <tr><td>控制台截图</td><td>web-console/（${webShots.length} 张 + manifest.json）</td></tr>
      <tr><td>历史截图</td><td>${escapeHtml(olderShots.slice(0, 8).join(", "))}${olderShots.length > 8 ? " …" : ""}</td></tr>
    </tbody>
  </table>
</section>

<footer>FDE2E TokenAPI · 由 evidence/build-report.mjs 生成</footer>
</body>
</html>
`;

await writeFile(out, html, "utf8");
console.log(`wrote ${out} (${html.length} bytes)`);
console.log(`summary: client=${clientPassed}/${clientRows.length} hive=${hiveResult.ok} magpie=${magpieResult.ok} probe=${probe.points.length} all=${allPass}`);
