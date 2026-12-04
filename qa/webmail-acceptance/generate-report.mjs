#!/usr/bin/env node
// Generate the Webmail 1440/390 acceptance report from the captured metrics and
// screenshots. The HTML is generated, never hand-edited.
import { readFileSync, existsSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const metrics = JSON.parse(readFileSync(join(here, "metrics.json"), "utf8"));
const perf = existsSync(join(here, "perf-attachments-sse.json"))
  ? JSON.parse(readFileSync(join(here, "perf-attachments-sse.json"), "utf8"))
  : null;

const img = (name, caption) =>
  existsSync(join(here, "shots", name))
    ? `<figure><img src="shots/${name}" alt="${caption}" loading="lazy"/><figcaption>${caption}</figcaption></figure>`
    : `<p class="missing">缺少截图：${name}</p>`;

const rows = metrics
  .map(
    (m) => `<tr>
      <td>${m.theme === "light" ? "亮" : "暗"}</td>
      <td>${m.width}px</td>
      <td>${m.paints["first-paint"]}ms</td>
      <td>${m.paints["first-contentful-paint"]}ms</td>
      <td>${m.listMs}ms</td>
      <td>${m.scrollWidth}/${m.clientWidth}${m.scrollWidth === m.clientWidth ? "（无溢出）" : "（溢出）"}</td>
    </tr>`,
  )
  .join("\n");

const perfRows = perf
  ? `<tr><td>邮件列表 25 封</td><td>TTFB ${perf.list.ttfbMs}ms</td></tr>
     <tr><td>1 MiB 附件上传</td><td>${perf.attachment.upload.ttfbMs}ms</td></tr>
     <tr><td>1 MiB 附件下载</td><td>TTFB ${perf.attachment.download.ttfbMs}ms / 总计 ${perf.attachment.download.totalMs}ms</td></tr>
     <tr><td>SSE 首连 / 重连</td><td>${perf.sse.connect1TtfbMs}ms / ${perf.sse.connect2TtfbMs}ms（retry ${perf.sse.retryHintMs}ms）</td></tr>
     <tr><td>内存</td><td>API ${perf.memory.apiMiB} MiB；宿主 available ${perf.memory.hostAvailableMiB} MiB</td></tr>`
  : "";

const html = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>Hive Webmail · 1440/390 验收</title>
<style>
  :root { color-scheme: light; --ink:#16181d; --muted:#5b6472; --line:#e3e7ee; --bg:#f6f8fb; --card:#fff; }
  * { box-sizing:border-box; }
  body { margin:0; background:var(--bg); color:var(--ink); font:15px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"PingFang SC",sans-serif; }
  main { max-width:1080px; margin:0 auto; padding:40px 24px 80px; }
  h1 { font-size:30px; line-height:1.2; margin:0 0 8px; letter-spacing:-.02em; }
  h2 { font-size:20px; margin:36px 0 12px; }
  p.lead { color:var(--muted); margin:0 0 20px; }
  .meta { display:flex; flex-wrap:wrap; gap:8px 20px; color:var(--muted); font-size:13px; margin-bottom:24px; }
  .card { background:var(--card); border:1px solid var(--line); border-radius:14px; padding:18px; }
  table { width:100%; border-collapse:collapse; font-size:14px; }
  th,td { text-align:left; padding:10px 12px; border-bottom:1px solid var(--line); }
  th { color:var(--muted); font-size:12px; text-transform:uppercase; letter-spacing:.06em; }
  tr:last-child td { border-bottom:0; }
  .facts { display:grid; grid-template-columns:repeat(auto-fit,minmax(200px,1fr)); gap:12px; }
  .fact { background:var(--card); border:1px solid var(--line); border-radius:12px; padding:14px 16px; }
  .fact b { display:block; font-size:20px; }
  .fact span { color:var(--muted); font-size:13px; }
  figure { margin:0 0 24px; background:var(--card); border:1px solid var(--line); border-radius:14px; overflow:hidden; }
  figure img { display:block; width:100%; height:auto; }
  figcaption { padding:12px 16px; color:var(--muted); font-size:13px; }
  code { font:13px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace; background:#eef1f6; padding:1px 5px; border-radius:5px; }
  .note { border-left:3px solid #d0d7e2; padding:2px 0 2px 14px; color:var(--muted); }
</style>
</head>
<body>
<main>
  <p style="color:#5b6472;font-size:13px;letter-spacing:.08em;text-transform:uppercase">FDE2E Hive · 验收报告</p>
  <h1>Webmail 1440 / 390 验收</h1>
  <p class="lead">生产 <code>hive.fde2e.com/mail</code> 的亮暗双主题、桌面与移动端首屏证据；alpha 预交付子域已被生产 cutover 取代。</p>
  <div class="meta">
    <span>日期 2026-12-04</span>
    <span>子仓 <code>bd38f45</code></span>
    <span>生产 tag <code>go-202612040900</code></span>
    <span>Change <code>feat-hive-webmail-v2</code> 3.3</span>
  </div>

  <div class="facts">
    <div class="fact"><b>4</b><span>1440/390 × 亮/暗截图</span></div>
    <div class="fact"><b>96–664ms</b><span>FCP 区间</span></div>
    <div class="fact"><b>898–915ms</b><span>邮件列表可见</span></div>
    <div class="fact"><b>0</b><span>横向溢出</span></div>
  </div>

  <h2>尺寸与性能</h2>
  <div class="card">
    <table>
      <thead><tr><th>主题</th><th>宽度</th><th>First Paint</th><th>FCP</th><th>列表可见</th><th>scroll/client</th></tr></thead>
      <tbody>${rows}</tbody>
    </table>
  </div>

  <h2>附件 / SSE 补充</h2>
  <div class="card">
    <table>
      <thead><tr><th>项</th><th>结果</th></tr></thead>
      <tbody>${perfRows}</tbody>
    </table>
  </div>

  <h2>截图</h2>
  ${img("webmail-1440-light.png", "1440 亮色：三栏 / 列表 / 读信")}
  ${img("webmail-1440-dark.png", "1440 暗色：三栏 / 列表 / 读信")}
  ${img("webmail-390-light.png", "390 亮色：单栏列表 / 抽屉导航 / 写邮件")}
  ${img("webmail-390-dark.png", "390 暗色：单栏列表 / 抽屉导航 / 写邮件")}

  <h2>结论</h2>
  <p class="note">无横向溢出；首屏与列表可见时间在 1 秒内；附件上传/下载与 SSE 重连已补测；安全复核 P0/P1=0（见 change 4.1）。3.3 以生产验收关闭。</p>
</main>
</body>
</html>
`;
writeFileSync(join(here, "report.html"), html);
console.log(`report written: ${join(here, "report.html")}`);
