/**
 * report.html 生成器（change feat-account-corporate-logo · 复核修复轮）
 *
 * 读取 shot harness 产出的 report.json + 资产 sha256 + git 元数据，脚本生成图文报告
 * （禁手写 HTML）。覆盖表按「状态 × 视口 × 主题」逐格列出 before/after 截图与 DOM 实测，
 * UNCOVERED 按缺失格/缺测项计算。默认输出到 SHOT_OUT_DIR（默认 /private/tmp/hive-account-logo/shots）。
 *
 * 用法（在 worktree 根）：
 *   SHOT_OUT_DIR=/private/tmp/hive-account-logo/shots node tools/account-corporate-logo-report.mjs
 */
import { readdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { execSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const worktreeRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const OUT = process.env.SHOT_OUT_DIR ?? "/private/tmp/hive-account-logo/shots";
const REPORT = JSON.parse(await readFile(path.join(OUT, "report.json"), "utf-8"));
const head = execSync("git rev-parse HEAD", { cwd: worktreeRoot }).toString().trim();
const previousHead = REPORT.head ?? "";
if (!/^[0-9a-f]{40}$/.test(head)) {
  throw new Error(`git rev-parse HEAD returned a non-sha value: ${JSON.stringify(head)}`);
}
/* report.json 的 head MUST 绑定真实 git HEAD（历史上曾出现 HEAD_PLACEHOLDER / unknown 占位）。 */
REPORT.head = head;
REPORT.headSource = "git rev-parse HEAD";
await writeFile(path.join(OUT, "report.json"), `${JSON.stringify(REPORT, null, 2)}\n`);
console.log(`report.json head: ${previousHead || "(missing)"} → ${head}`);
const shortHead = head.slice(0, 8);
const baseSha = execSync("git rev-parse origin/main", { cwd: worktreeRoot }).toString().trim();
/* before 截图实际捕获 commit 必须来自证据工件（report.json 的 beforeCommit 或 before-commit.txt），
   绝不以当前 base/head 冒充；缺失/非法时标 unknown 并在报告显式提示。 */
let beforeCommitRaw = "";
let beforeCommitSource = "";
try {
  beforeCommitRaw = (await readFile(path.join(OUT, "before-commit.txt"), "utf-8")).trim();
  beforeCommitSource = "before-commit.txt";
} catch {
  /* 证据目录内无 before-commit.txt：退回 report.json 的 beforeCommit 字段。 */
}
if (!beforeCommitRaw && typeof REPORT.beforeCommit === "string") {
  beforeCommitRaw = REPORT.beforeCommit.trim();
  beforeCommitSource = "report.json beforeCommit";
}
const beforeCommit = /^[0-9a-f]{7,40}$/.test(beforeCommitRaw) ? beforeCommitRaw : "unknown";
const beforeCommitSourceFinal = beforeCommit === "unknown" ? "证据缺失（未记录 before 捕获 commit）" : beforeCommitSource;
const shortBefore = beforeCommit === "unknown" ? "unknown" : beforeCommit.slice(0, 8);
REPORT.beforeCommit = beforeCommit;
REPORT.beforeCommitSource = beforeCommitSourceFinal;
await writeFile(path.join(OUT, "report.json"), `${JSON.stringify(REPORT, null, 2)}\n`);
const esc = (s) => String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
const beforeCommitNote = beforeCommit === "unknown"
  ? `<div class="card note"><b>before 基线 commit 未知：</b>证据目录（<span class="mono">before-commit.txt</span> / <span class="mono">report.json.beforeCommit</span>）未记录 before 截图实际捕获 commit；报告不以当前 base（<span class="mono">${esc(baseSha.slice(0, 8))}</span>）冒充，请用捕获 before 的 harness 重新记录。</div>`
  : "";
console.log(`report.json beforeCommit: ${beforeCommit} (${beforeCommitSourceFinal})`);
const assetFiles = [
  ["icon-256.png", "256×256 RGBA（macos-squircle 透明角）"],
  ["icon-64.png", "64×64 RGBA（macos-squircle 透明角）"],
  ["icon-32.png", "32×32 RGBA（favicon，macos-squircle 透明角）"],
  ["apple-touch-icon.png", "180×180 RGB（满幅墨底方形，无烘焙圆角）"],
  ["account-logo.svg", "1024 画布内容源（白标 + 青角）"],
];
const assetSha = [];
for (const [file, shape] of assetFiles) {
  const sha = execSync(`shasum -a 256 ${JSON.stringify(path.join(worktreeRoot, "apps/web/public/account-icon", file))}`).toString().trim().split(" ")[0];
  assetSha.push({ file, shape, sha });
}

const STATES = [
  ["accounts-home", "accounts 首页（hero AccountBrandMark size-9 + 侧栏品牌位 + 快捷卡 AppIcon）", "accounts"],
  ["accounts-home-sidebar-collapsed", "accounts 首页 · 侧栏收起态（data-collapsible=icon）", "accounts"],
  ["login", "accounts /login", "accounts"],
  ["register", "accounts /register", "accounts"],
  ["forgot-password", "accounts /forgot-password", "accounts"],
  ["change-password", "accounts /change-password", "accounts"],
  ["authorize", "accounts /authorize（SSO 授权确认）", "accounts"],
  ["cli-authorize", "accounts /cli/authorize（CLI 授权）", "accounts"],
  ["oauth-consent", "accounts /oauth/authorize/consent?request=req-1（第三方 OIDC 授权页，mock）", "accounts"],
  ["my-apps", "accounts /apps（我的应用：chat + tokenapi 实图）", "accounts"],
  ["hive-apps-center-apps", "hive /apps/center 应用目录 tab（自绘 iconSource 瓦片）", "hive"],
  ["hive-apps-center-icons", "hive /apps/center 图标库 tab（自绘 iconLibrarySource 瓦片）", "hive"],
  ["hive-apps-catalog", "hive /apps 应用目录（AppIcon 12 卡，含 tokenapi 全出血方形母图）", "hive"],
];
const VIEWPORTS = ["1280", "390"];
const THEMES = ["light", "dark"];
function cellsFor(state) {
  const out = [];
  for (const vp of VIEWPORTS) for (const th of THEMES) {
    if (state === "accounts-home-sidebar-collapsed" && vp === "390") continue;
    out.push(`${state}__${vp}__${th}`);
  }
  return out;
}
const ALL_CELLS = STATES.flatMap(([s]) => cellsFor(s));

const rows = [];
let coveredCells = 0;
for (const set of ["before", "after"]) {
  for (const cell of ALL_CELLS) {
    const v = REPORT[set]?.[cell];
    if (v) coveredCells += 1;
    rows.push({ set, cell, v });
  }
}
const totalCellShots = ALL_CELLS.length * 2;
const missingCells = rows.filter((r) => !r.v).map((r) => `${r.set}/${r.cell}`);
const uncovered = missingCells.length;

/** DOM 实测断言语义（与单测一致）：Card 等布局容器不计；img 到直接图标壳层/品牌位之间无 overflow-hidden。 */
const domChecks = [];
for (const { set, cell, v } of rows) {
  if (!v) continue;
  const add = (name, pass, actual) => domChecks.push({ set, cell, name, pass, actual });
  const isHive = cell.startsWith("hive-");
  if (!isHive && v.brandImgs.length > 0) {
    add("品牌 img border-radius=0px", v.brandImgs.every((b) => b.borderRadius === "0px"), v.brandImgs.map((b) => b.borderRadius).join(","));
    add("品牌 img→直接壳层无 overflow-hidden", v.brandDirect.every((b) => b.chain.every((ch) => !ch.overflowHidden)), v.brandDirect.map((b) => `chainHidden=${b.chain.filter((c) => c.overflowHidden).length}`).join(";"));
    add("品牌 img 加载完成 naturalWidth>0", v.brandImgs.every((b) => b.complete && b.naturalWidth > 0), v.brandImgs.map((b) => b.naturalWidth).join(","));
  }
  if (cell.includes("accounts-home-sidebar-collapsed")) {
    const sb = v.brandDirect.find((b) => b.inSidebar);
    add("收起态侧栏品牌按钮 overflow=visible", sb?.directOverflow === "visible", sb?.directOverflow ?? "n/a");
    add("收起态侧栏 brand img→按钮链无 overflow-hidden", v.brandDirect.every((b) => b.chain.every((ch) => !ch.overflowHidden)), v.brandDirect.map((b) => `chainHidden=${b.chain.filter((c) => c.overflowHidden).length}`).join(";"));
  }
  if (v.appTiles.length > 0) {
    const imageTiles = v.appTileOverlay.filter((t) => t.dataImage === "true");
    const glyphTiles = v.appTileOverlay.filter((t) => t.dataImage === "false");
    add("有图 AppIcon img border-radius=0px", v.appImgs.every((i) => i.borderRadius === "0px"), v.appImgs.map((i) => i.borderRadius).join(",") || "(无 img)");
    add("有图 AppIcon img object-fit=contain", v.appImgs.every((i) => i.objectFit === "contain"), v.appImgs.map((i) => i.objectFit).join(",") || "(无 img)");
    add("有图 AppIcon img→tile 无 overflow-hidden", v.appImgs.every((i) => i.chain.every((ch) => !ch.overflowHidden)), v.appImgs.map((i) => `chainHidden=${i.chain.filter((c) => c.overflowHidden).length}`).join(";") || "(无 img)");
    add("有图 AppIcon tile 无 rounded-/overflow-hidden", imageTiles.length === v.appImgs.length && imageTiles.every((t) => t.borderRadius === "0px" && t.overflow === "visible"), `${imageTiles.length}/${v.appImgs.length} tiles; ` + imageTiles.map((t) => `${t.borderRadius}/${t.overflow}`).join(","));
    add("字形回退 tile 保留圆角与玻璃底（有图路径之外）", glyphTiles.every((t) => t.borderRadius !== "0px" && (t.classList ?? "").includes("glass-control")), `${glyphTiles.length} glyph tiles; ` + [...new Set(glyphTiles.map((t) => `${t.borderRadius}/${(t.classList ?? "").includes("glass-control") ? "glass-control" : "no-glass"}`))].join(","));
  }
  if (v.customImgs?.length) {
    add("自绘图标瓦片（center）host overflow=visible / img radius=0px", v.customImgs.every((c) => c.hostOverflow === "visible" && c.borderRadius === "0px" && c.hostRadius === "0px"), v.customImgs.map((c) => `${c.borderRadius}/host:${c.hostOverflow}`).join(","));
  }
}
const domFailures = domChecks.filter((c) => !c.pass && c.set === "after");
const beforeFailures = domChecks.filter((c) => !c.pass && c.set === "before");
const imgTag = (rel, alt) => (rel ? `<img src="${esc(rel)}" alt="${esc(alt)}" loading="lazy" />` : `<div class="missing">缺图</div>`);

const stateCoverage = STATES.map(([state, label, entry]) => {
  const cells = cellsFor(state);
  const beforeN = cells.filter((c) => REPORT.before?.[c]).length;
  const afterN = cells.filter((c) => REPORT.after?.[c]).length;
  return `<tr><td>${esc(label)}</td><td>${entry}</td><td>${cells.length}</td><td>${beforeN}/${cells.length}</td><td>${afterN}/${cells.length}</td><td>${beforeN === cells.length && afterN === cells.length ? "COVERED" : "UNCOVERED"}</td></tr>`;
}).join("\n");

const gallery = STATES.map(([state, label, entry]) => {
  const cells = cellsFor(state);
  const cellRows = cells.map((cell) => {
    const b = REPORT.before?.[cell];
    const a = REPORT.after?.[cell];
    return `<tr>
      <td class="cell-name">${esc(cell)}</td>
      <td>${imgTag(b ? `before/${cell}.png` : null, `before ${cell}`)}${b ? `<div class="meta">brand radius=${esc(b.brandImgs.map((x) => x.borderRadius).join(",") || "—")} · appImg=${esc(b.appImgs.map((x) => `${x.borderRadius}/${x.objectFit}`).join(",") || "—")}</div>` : ""}</td>
      <td>${imgTag(a ? `after/${cell}.png` : null, `after ${cell}`)}${a ? `<div class="meta">brand radius=${esc(a.brandImgs.map((x) => x.borderRadius).join(",") || "—")} · appImg=${esc(a.appImgs.map((x) => `${x.borderRadius}/${x.objectFit}`).join(",") || "—")}</div>` : ""}</td>
    </tr>`;
  }).join("\n");
  return `<section class="state"><h3>${esc(label)} <span class="pill">${esc(entry)}</span></h3>
    <table class="gal"><thead><tr><th>格</th><th>before（捕获 commit ${esc(shortBefore)}）</th><th>after（head ${shortHead}）</th></tr></thead><tbody>${cellRows}</tbody></table></section>`;
}).join("\n");

const domRows = domChecks.map((c) => `<tr class="${c.pass ? "pass" : "fail"}"><td>${c.set}</td><td>${esc(c.cell)}</td><td>${esc(c.name)}</td><td>${c.pass ? "PASS" : "FAIL"}</td><td class="mono">${esc(c.actual)}</td></tr>`).join("\n");
const assetRows = assetSha.map((a) => `<tr><td class="mono">apps/web/public/account-icon/${esc(a.file)}</td><td>${esc(a.shape)}</td><td class="mono">${esc(a.sha)}</td></tr>`).join("\n");

/* 局部放大裁片（crop-*.png）实际清点：5 对 before/after + 1 张 before 单张＝11 张（不写死文案，
   以 SHOT_OUT_DIR 里真实存在的文件为准；数量与文件名一一对应）。 */
const cropFiles = (await readdir(OUT)).filter((f) => /^crop-(before|after)-.+\.png$/.test(f)).sort();
const cropBySlug = new Map();
for (const file of cropFiles) {
  const m = file.match(/^crop-(before|after)-(.+)\.png$/);
  if (!m) continue;
  const [, set, slug] = m;
  if (!cropBySlug.has(slug)) cropBySlug.set(slug, {});
  cropBySlug.get(slug)[set] = file;
}
const cropPairs = [...cropBySlug.entries()].filter(([, v]) => v.before && v.after);
const cropSingles = [...cropBySlug.entries()]
  .filter(([, v]) => !(v.before && v.after))
  .flatMap(([slug, v]) => [v.before ?? v.after].filter(Boolean).map((file) => ({ slug, file })));
const cropCountText = `${cropFiles.length} 张（${cropPairs.length} 对 + ${cropSingles.length} 单张${cropSingles.length ? "：" + cropSingles.map((s) => s.file.replace(/^crop-/, "").replace(/\.png$/, "")).join("、") : ""}）`;
const cropRows = [
  ...cropPairs.map(([slug, v]) => `<tr><td class="cell-name">${esc(slug)}</td><td>${imgTag(v.before, `before ${slug}`)}</td><td>${imgTag(v.after, `after ${slug}`)}</td></tr>`),
  ...cropSingles.map(({ slug, file }) => `<tr><td class="cell-name">${esc(slug)}</td><td>${imgTag(file, file)}</td><td>—</td></tr>`),
].join("\n");
const cropHtml = cropRows
  ? `<h2>局部放大裁片（实际 ${esc(cropCountText)}；文件名即来源）</h2>
<div class="card">
<table><thead><tr><th>slug</th><th>before</th><th>after</th></tr></thead><tbody>
${cropRows}
</tbody></table>
</div>`
  : `<h2>局部放大裁片（实际 0 张）</h2>
<div class="card"><div class="meta">SHOT_OUT_DIR 中不存在 crop-before-*.png / crop-after-*.png。</div></div>`;

const html = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>feat-account-corporate-logo · before/after 图文报告 · ${shortHead}</title>
<style>
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; margin: 0; padding: 24px; background: #f6f8fb; color: #101828; line-height: 1.5; }
  h1 { font-size: 24px; margin: 0 0 4px; } h2 { font-size: 18px; margin: 28px 0 8px; } h3 { font-size: 15px; margin: 0 0 8px; }
  .sub { color: #475467; font-size: 13px; margin-bottom: 16px; }
  .card { background: #fff; border: 1px solid #e4e7ec; border-radius: 12px; padding: 16px; margin-bottom: 16px; }
  .pill { display: inline-block; background: #eef4ff; color: #3538cd; border-radius: 999px; padding: 1px 8px; font-size: 11px; font-weight: 600; margin-left: 6px; }
  .pass { color: #067647; } .fail { color: #b42318; font-weight: 600; }
  table { border-collapse: collapse; width: 100%; font-size: 12px; }
  th, td { border: 1px solid #e4e7ec; padding: 6px 8px; vertical-align: top; text-align: left; }
  th { background: #f9fafb; position: sticky; top: 0; }
  td img { max-width: 100%; max-height: 220px; border: 1px solid #d0d5dd; border-radius: 4px; display: block; }
  .meta { color: #667085; font-size: 11px; margin-top: 4px; font-family: ui-monospace, Menlo, monospace; }
  .mono { font-family: ui-monospace, Menlo, monospace; font-size: 11px; word-break: break-all; }
  .missing { background: #fee4e2; color: #b42318; padding: 24px; text-align: center; border-radius: 4px; font-weight: 600; }
  .cell-name { white-space: nowrap; font-family: ui-monospace, Menlo, monospace; font-size: 11px; }
  .note { background: #fffaeb; border: 1px solid #fedf89; border-radius: 8px; padding: 12px; font-size: 12px; color: #93370d; }
  .kpi { display: flex; gap: 12px; flex-wrap: wrap; }
  .kpi div { background: #fff; border: 1px solid #e4e7ec; border-radius: 10px; padding: 10px 14px; min-width: 130px; }
  .kpi b { display: block; font-size: 20px; }
</style>
</head>
<body>
<h1>feat-account-corporate-logo · account 企业 LOGO 超椭圆 + 取消预成型图标圆角裁剪</h1>
<div class="sub">head：<span class="mono">${esc(head)}</span>（${shortHead}）· before 捕获 commit：<span class="mono">${esc(beforeCommit)}</span>（${esc(shortBefore)}，来源：${esc(beforeCommitSourceFinal)}）· 当前 origin/main base：<span class="mono">${esc(baseSha)}</span> · 生成时间：${esc(REPORT.generatedAt ?? "")} · 脚本：<span class="mono">tools/screenshot-account-corporate-logo.mjs</span> + <span class="mono">tools/account-corporate-logo-report.mjs</span></div>

<div class="kpi">
  <div><b>${uncovered === 0 ? "0" : uncovered}</b>UNCOVERED（缺格）</div>
  <div><b>${coveredCells}/${totalCellShots}</b>截图格数</div>
  <div><b>${domChecks.filter((c) => c.set === "after" && c.pass).length}/${domChecks.filter((c) => c.set === "after").length}</b>after DOM 断言 PASS</div>
  <div><b>${beforeFailures.length}</b>before DOM 断言 FAIL（负向证明）</div>
</div>
${domFailures.length ? `<div class="card note"><b>after DOM 断言失败项：</b>${esc(domFailures.map((c) => `${c.cell} · ${c.name} · ${c.actual}`).join(" | "))}</div>` : ""}
${beforeCommitNote}

<div class="card note">
  <b>边界（明示）：</b>① 授权页 <span class="mono">/oauth/authorize/consent?request=req-1</span> 为 Playwright mock
  <span class="mono">GET /api/oauth/consent/req-1</span>（未跑真实 OAuth 后端签发流）；② 本机仅起 <span class="mono">apps/web</span> Vite dev server（端口 13785~13788，已按 pid 回收），
  API 与 <span class="mono">center.fde2e.com/icons/*</span> 全走 mock，产品母图取自 live 抓取的 chat/dive/tokenapi/account/center 档位；
  ③ <span class="mono">hive /apps/center</span> 的 account 预览图 before 用 live 旧五节点 <span class="mono">account/64.png</span>，after 用本分支新企业 LOGO 预览图（mock）；④ 主仓 <span class="mono">apps-catalog/icons/account/master.png</span> 与 live <span class="mono">center.fde2e.com/icons/account/*</span> 仍为旧五节点（out of scope，README/proposal 已记录）。
</div>

<h2>覆盖表（状态 × 视口 1280/390 × light/dark）</h2>
<div class="card">
<table>
<thead><tr><th>状态</th><th>入口</th><th>格数</th><th>before 截图</th><th>after 截图</th><th>判定</th></tr></thead>
<tbody>
${stateCoverage}
</tbody></table>
<div class="meta">UNCOVERED=${uncovered}${missingCells.length ? `：${esc(missingCells.join(", "))}` : ""}</div>
</div>

<h2>DOM 实测断言（每格逐项；语义＝img 到直接图标壳层/品牌位之间无 overflow-hidden，Card 等布局容器不计）</h2>
<div class="card">
<table>
<thead><tr><th>set</th><th>格</th><th>断言</th><th>结果</th><th>实测值</th></tr></thead>
<tbody>
${domRows}
</tbody></table>
</div>

<h2>资产与 sha256</h2>
<div class="card">
<table><thead><tr><th>文件</th><th>形制</th><th>sha256</th></tr></thead><tbody>${assetRows}</tbody></table>
</div>

<h2>before / after 截图（每格成对；点击可读原图）</h2>
${gallery}

${cropHtml}

<h2>门禁与证据绑定</h2>
<div class="card mono">
门禁命令（web test / typecheck / diff --check / openspec --strict）由对应 change 的 tasks.md 记录真实输出；<br/>
本报告只从证据工件绑定：after head=<span class="mono">${esc(head)}</span>（git rev-parse HEAD）· before 捕获 commit=<span class="mono">${esc(beforeCommit)}</span>（${esc(beforeCommitSourceFinal)}）· 当前 origin/main=<span class="mono">${esc(baseSha)}</span><br/>
before 截图不标注为当前 base/head；缺失 before 捕获 commit 时标 unknown 并在报告顶部显式提示。<br/>
</div>
</body>
</html>
`;
await writeFile(path.join(OUT, "report.html"), html);
console.log(`report.html written → ${path.join(OUT, "report.html")} | UNCOVERED=${uncovered} | cells=${coveredCells}/${totalCellShots} | after-dom-fail=${domFailures.length} | before-dom-fail=${beforeFailures.length}`);
