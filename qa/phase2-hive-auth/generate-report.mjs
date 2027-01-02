#!/usr/bin/env node
// Phase 2 (dual-mode auth / Passkey / chat runtime + model config) acceptance
// report. Facts are copied from the commands recorded in the change and the
// screenshots captured by qa/phase2-hive-auth/shoot.mjs + passkey-e2e.mjs
// (local) and prod-capture.mjs (production). The HTML is generated, never
// hand-edited.
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const shots = (name) => join(here, "shots", name);
const img = (name, caption) =>
  existsSync(shots(name))
    ? `<figure><img src="shots/${name}" alt="${caption}" loading="lazy"/><figcaption>${caption}</figcaption></figure>`
    : `<p class="missing">缺少截图：${name}</p>`;

const facts = JSON.parse(readFileSync(join(here, "facts.json"), "utf8"));
const esc = (v) => String(v ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
const rows = (items, tag = "td") => items.map((cells) => `<tr>${cells.map((c) => `<${tag}>${c}</${tag}>`).join("")}</tr>`).join("\n");

const html = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>Hive · Phase 2 认证 / Passkey / Chat 模型配置验收</title>
<style>
  :root { color-scheme: light; --ink:#16181d; --muted:#5b6472; --line:#e3e7ee; --bg:#f6f8fb; --card:#fff; --ok:#0f7b4f; --warn:#9a6700; --bad:#a12b2b; }
  * { box-sizing:border-box; }
  body { margin:0; background:var(--bg); color:var(--ink); font:15px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"PingFang SC","Hiragino Sans GB",sans-serif; }
  main { max-width:1080px; margin:0 auto; padding:40px 24px 80px; }
  h1 { font-size:30px; line-height:1.2; margin:0 0 8px; letter-spacing:-.02em; }
  h2 { font-size:20px; margin:40px 0 12px; }
  p.lead { color:var(--muted); margin:0 0 24px; }
  .meta { display:flex; flex-wrap:wrap; gap:8px 20px; color:var(--muted); font-size:13px; margin-bottom:28px; }
  .card { background:var(--card); border:1px solid var(--line); border-radius:14px; padding:20px; overflow-x:auto; }
  table { width:100%; border-collapse:collapse; font-size:14px; }
  th,td { text-align:left; vertical-align:top; padding:10px 12px; border-bottom:1px solid var(--line); }
  tr:last-child td { border-bottom:0; }
  .facts { display:grid; grid-template-columns:repeat(auto-fit,minmax(180px,1fr)); gap:12px; }
  .fact { background:var(--card); border:1px solid var(--line); border-radius:12px; padding:14px 16px; }
  .fact b { display:block; font-size:20px; letter-spacing:-.01em; }
  .fact span { color:var(--muted); font-size:13px; }
  figure { margin:0 0 24px; background:var(--card); border:1px solid var(--line); border-radius:14px; overflow:hidden; }
  figure img { display:block; width:100%; height:auto; }
  figcaption { padding:12px 16px; color:var(--muted); font-size:13px; }
  .missing { padding:20px; background:#fff4f4; border:1px solid #f3c2c2; border-radius:12px; color:var(--bad); }
  code { font:13px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace; background:#eef1f6; padding:1px 5px; border-radius:5px; overflow-wrap:anywhere; }
  .note { border-left:3px solid #d0d7e2; padding:2px 0 2px 14px; color:var(--muted); }
  .pass { color:var(--ok); font-weight:600; }
  .fail { color:var(--bad); font-weight:600; }
</style>
</head>
<body>
<main>
  <p style="color:#5b6472;font-size:13px;letter-spacing:.08em;text-transform:uppercase">FDE2E Hive · 验收报告</p>
  <h1>${esc(facts.title)}</h1>
  <p class="lead">${esc(facts.lead)}</p>
  <div class="meta">${facts.meta.map((m) => `<span>${esc(m)}</span>`).join("")}</div>

  <div class="facts">${facts.highlights.map(([b, s]) => `<div class="fact"><b>${esc(b)}</b><span>${esc(s)}</span></div>`).join("")}</div>

  <h2>契约核对</h2>
  <div class="card">
    <table>
      <thead><tr><th>契约项</th><th>验证方式</th><th>结果</th><th>状态</th></tr></thead>
      <tbody>${rows(facts.contract.map(([a, b, c, d]) => [esc(a), `<code>${esc(b)}</code>`, esc(c), `<span class="${d.startsWith("PASS") ? "pass" : "fail"}">${esc(d)}</span>`]))}</tbody>
    </table>
  </div>

  <h2>命令与门禁</h2>
  <div class="card">
    <table>
      <thead><tr><th>项目</th><th>命令</th><th>结果</th></tr></thead>
      <tbody>${rows(facts.commands.map(([a, b, c]) => [esc(a), `<code>${esc(b)}</code>`, esc(c)]))}</tbody>
    </table>
  </div>

  <h2>截图证据</h2>
  ${facts.images.map(([name, caption]) => img(name, caption)).join("\n  ")}

  <h2>结论与残留</h2>
  <p class="note">${esc(facts.conclusion)}</p>
  ${facts.residuals && facts.residuals.length ? `<ul>${facts.residuals.map((r) => `<li>${esc(r)}</li>`).join("")}</ul>` : ""}
</main>
</body>
</html>
`;

writeFileSync(join(here, "report.html"), html);
console.log(`report written: ${join(here, "report.html")}`);
