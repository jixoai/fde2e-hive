#!/usr/bin/env node
// Contact-hub production E2E report generator (2026-12-17).
// The HTML is generated from the facts below and the captured screenshots; it is
// never hand-edited. Screenshots live in ./shots and were captured against the
// production tag noted in `summary`.
import { existsSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const img = (name, caption) => {
  const path = join(here, "shots", name);
  return existsSync(path)
    ? `<figure><img src="shots/${name}" alt="${caption}" loading="lazy"/><figcaption>${caption}</figcaption></figure>`
    : `<p class="missing">缺少截图：${name}</p>`;
};

const summary = [
  ["部署版本", "go-202612172255", "Hive Go API + worker"],
  ["迁移", "schema 28", "0025→0028 已应用"],
  ["线索", "10 条", "5 条旧库迁移 + 5 条验收；验收后已归档"],
  ["contact@", "active", "agent 邮箱，owner_ref=contact-hub"],
  ["订阅", "3 个活跃", "地址不公开；上限 100"],
  ["表单通知", "5 个 job done", "提交入 outbox，worker 自动投递"],
  ["外部来信", "forwarded 1 封", "订阅者自发信 skipped_subscriber"],
  ["CSV", "18 列 + BOM", "按筛选/选中导出，旧表头兼容"],
  ["滥用边界", "30/h + 30/h", "表单全站上限；入站转发上限"],
  ["实时", "SSE ready + change", "界面不重复显示同步文案"],
];

const checks = [
  ["公开表单", "POST https://c.fde2e.com/api/contact", "201 {ok,id}", "PASS"],
  ["www 同源代理", "POST https://www.fde2e.com/api/contact", "201 / 422 契约一致", "PASS"],
  ["个人校验", "缺昵称/联系方式/留言", "422 字段级错误", "PASS"],
  ["企业表单", "12 问题 + 部门/痛点", "201；后台展示部门结构与繁琐任务", "PASS"],
  ["线索列表", "GET /api/admin/contact/submissions", "200 · total 10 · no-store", "PASS"],
  ["状态流转", "PATCH .../submissions/{id}", "200 · 未处理 → 已归档", "PASS"],
  ["CSV 导出", "GET .../export?type=personal", "18 列旧表头 · 8 行 · BOM · CRLF", "PASS"],
  ["选中导出", "GET .../export?ids=（2 个 id）", "200 · 666 bytes · 仅 2 行", "PASS"],
  ["导出 0 禁用", "筛选未处理 0", "按钮禁用；选择模式也禁用", "PASS"],
  ["CSV 文件头", "Content-Disposition", "fde2e-leads-2026-12-17.csv", "PASS"],
  ["订阅读", "GET .../subscriptions（read）", "200 · 3 条", "PASS"],
  ["订阅写拒绝", "POST .../subscriptions（read+write，无 manage）", "403 E_FORBIDDEN · 提示 contact:manage", "PASS"],
  ["管理员 /me", "GET /api/auth/me", "31 项 · contact:* source=admin", "PASS"],
  ["子账号 /me", "临时账号 read+write", "仅 contact:read/write", "PASS"],
  ["旧后台退役", "www/admin.html, /admin, /admin/", "301 → hive.fde2e.com/contact", "PASS"],
  ["旧 contact 子路径", "/api/contact/export 等", "410 Gone（不再回源 fde2e-core）", "PASS"],
  ["表单通知", "worker outbox", "5 个 job done；订阅收件箱收到通知", "PASS"],
  ["外部来信转发", "SMTP 25 → contact@", "contact_mail_seen=forwarded", "PASS"],
  ["订阅邮箱回信", "SMTP 25 from subscriber", "skipped_subscriber；不形成循环", "PASS"],
  ["基线哨兵", "__hive_contact_baseline_done__", "历史邮件不补发；后续来信正常", "PASS"],
  ["自动回执/退信", "mailer-daemon / NDR / 自动回复", "单测覆盖 skipped_auto；生产未制造退信", "PASS（单测）"],
  ["SSE 实时", "GET /api/admin/contact/events", "ready → change；验收时列表 9→10 无需刷新", "PASS"],
  ["实时文案", "列表头 / 线索箱", "无「实时同步」重复文案", "PASS"],
  ["选择模式", "选择 → 勾选 2 条", "半选态、2 条已选、导出选中/归档启用", "PASS"],
  ["三栏布局", "1440 生产截图", "左筛选 / 中列表 / 右阅读；根宽 1152", "PASS"],
  ["窄屏适配", "768 / 390 生产截图", "容器 <900 收左栏；<640 单栏+返回；scrollWidth=视口", "PASS"],
  ["全站表单上限", "1 小时 30 条（事务内 advisory lock）", "第 31 条 429；不落库/不建 job", "PASS（单测）"],
  ["通知队列上限", "pending form job 200", "超限 429 Retry-After 300", "PASS（代码）"],
  ["入站转发上限", "滚动 1 小时 30 封", "超出 skipped_throttled 并标读", "PASS（单测）"],
  ["订阅创建者", "GET .../subscriptions", "createdByName 返回并展示", "PASS"],
  ["撤销/封禁清理", "撤销 manage / 封禁 / 周期兜底", "自动停用其创建订阅并写审计（DB 单测）", "PASS"],
  ["公开表单默认", "https://c.fde2e.com/", "个人联系默认选中；企业联系为第二 tab", "PASS"],
  ["选填画像", "个人表单「补充一点背景」", "公司/职务/行业折叠；「不填也完全没问题」", "PASS"],
];

const gates = [
  ["gofmt -l .", "0", "空"],
  ["go build ./...", "0", "OK"],
  ["go vet ./...", "0", "无输出"],
  ["go test ./... -count=1 -p 1", "0", "全包 ok（隔离 PostgreSQL，含 0028 迁移）"],
  ["hive spec emit / check", "0", "api/openapi.json 零漂移"],
  ["hive gen + CLI coverage", "0", "operations_generated.go 零漂移；contact 操作已投影"],
  ["web typecheck", "0", "tsc --noEmit"],
  ["web test", "0", "63 files / 613 tests（串行）"],
  ["web build", "0", "vite build；容器查询 CSS 已产出"],
  ["openspec validate --strict", "0", "change 2026-12-17-contact-hub 通过"],
];

const shots = [
  ["01-admin-1440.png", "联系线索 · 1440：左线索箱 / 中紧凑列表 / 右阅读区；列表头显示「导出 10 条」与「选择」"],
  ["02-admin-detail-1440.png", "联系线索 · 1440 详情：企业部门结构、繁琐任务与状态控件"],
  ["03-admin-selection-1440.png", "选择模式 · 1440：半选态、2 条已选、导出选中/归档；行内勾选与左侧强调条"],
  ["04-admin-export-zero.png", "筛选未处理 0：导出 0 条与选择均禁用，右栏保留无边框空态"],
  ["05-admin-768.png", "联系线索 · 768：全局侧栏保留，容器宽度不足时收掉左栏，列表占满内容区"],
  ["06-admin-detail-768.png", "联系线索 · 768 详情：单栏阅读、返回按钮出现、无横向滚动"],
  ["07-admin-390.png", "联系线索 · 390：移动端列表，导出条数/选择入口与 44px 触控目标"],
  ["08-admin-detail-390.png", "联系线索 · 390 详情：全屏阅读、返回与状态控件可点"],
  ["09-admin-selection-390.png", "选择模式 · 390：全选/已选计数/导出选中/归档，搜索与计数行让位给批量操作"],
  ["10-admin-nav-390.png", "联系线索 · 390 筛选 Sheet：状态/类型/订阅入口；不再显示实时同步"],
  ["11-admin-subscriptions.png", "订阅抽屉：3 个活跃邮箱、创建者用户名、新增入口与停用操作（地址不展开）"],
  ["11-public-personal-1440.png", "c.fde2e.com 个人联系：昵称/联系方式/留言，选填背景已展开"],
  ["12-public-personal-tabs-1440.png", "c.fde2e.com：个人联系默认选中，企业联系为第二 tab"],
  ["13-public-personal-390.png", "c.fde2e.com · 390：浅色导航可读，个人联系默认"],
  ["14-capability-grant.png", "能力分配：contact:read / write / manage 可整体授予任意账号"],
  ["15-public-success.png", "公开表单成功态：返回提交编号"],
];

const rows = (items) =>
  items.map((cells) => `<tr>${cells.map((cell) => `<td>${cell}</td>`).join("")}</tr>`).join("\n");

const html = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>联系中台 E2E 报告 · 2026-12-17</title>
<style>
  :root { color-scheme: dark; --bg:#0f1115; --card:#171a21; --line:#2a2f3a; --text:#e8eaf0; --muted:#9aa3b2; --ok:#4ade80; --warn:#fbbf24; --bad:#f87171; --accent:#93c5fd; }
  * { box-sizing: border-box; }
  body { margin:0; background:var(--bg); color:var(--text); font:15px/1.65 -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif; }
  main { max-width:1180px; margin:0 auto; padding:40px 24px 80px; }
  h1 { font-size:30px; margin:0 0 8px; }
  h2 { font-size:20px; margin:36px 0 12px; border-bottom:1px solid var(--line); padding-bottom:8px; }
  p, li { color:var(--text); }
  .sub { color:var(--muted); margin:0 0 24px; }
  .grid { display:grid; grid-template-columns:repeat(auto-fit,minmax(250px,1fr)); gap:12px; }
  .card { background:var(--card); border:1px solid var(--line); border-radius:10px; padding:14px 16px; }
  .card b { display:block; font-size:13px; color:var(--muted); font-weight:500; }
  .ok { color:var(--ok); } .warn { color:var(--warn); } .bad { color:var(--bad); }
  table { width:100%; border-collapse:collapse; background:var(--card); border:1px solid var(--line); border-radius:10px; overflow:hidden; }
  th, td { text-align:left; padding:9px 12px; border-bottom:1px solid var(--line); vertical-align:top; font-size:14px; }
  th { color:var(--muted); font-weight:500; background:#1c2028; }
  tr:last-child td { border-bottom:0; }
  code { background:#0b0d11; border:1px solid var(--line); border-radius:4px; padding:1px 5px; font-size:13px; }
  figure { margin:0; background:var(--card); border:1px solid var(--line); border-radius:10px; overflow:hidden; }
  figure img { display:block; width:100%; height:auto; }
  figcaption { padding:8px 10px; color:var(--muted); font-size:12px; }
  .shots { display:grid; grid-template-columns:repeat(auto-fit,minmax(320px,1fr)); gap:14px; }
  .callout { border-left:3px solid var(--accent); background:#121a24; padding:12px 16px; border-radius:6px; }
  .missing { color:var(--bad); }
  .note { color:var(--muted); font-size:13px; }
  a { color:var(--accent); }
</style>
</head>
<body>
<main>
  <h1>联系中台 · 生产 E2E 报告</h1>
  <p class="sub">2026-12-17 · tag <code>go-202612172255</code> · schema 28 · <a href="https://hive.fde2e.com/contact">https://hive.fde2e.com/contact</a> · 报告由 <code>qa/contact-hub-prod/generate-report.mjs</code> 生成</p>

  <div class="grid">
    ${summary.map(([label, value, note]) => `<div class="card"><b>${label}</b><span class="ok">${value}</span><br/><span class="note">${note}</span></div>`).join("\n    ")}
  </div>

  <div class="callout" style="margin-top:18px">
    <strong>结论：</strong>官网表单、contact@ 来信、订阅通知、后台列表/详情/状态/CSV、SSE 实时与能力委派均已贯通。后台按邮箱工作台重构成三栏：左筛选、中列表、右阅读；导出移入列表头并按当前筛选计数，0 条禁用；选择模式支持全选本页、导出选中和批量归档，移动端不再显示重复的实时同步文案。匿名表单与入站转发均有全站小时上限，撤销管理能力或封禁账号会自动停用其创建的订阅。管理员与普通账号的权限边界由 Hive session + capability 双重校验；旧后台已 301 到 Hive，旧 SQLite 线索已全量迁入。
  </div>

  <h2>验收矩阵</h2>
  <table><thead><tr><th>项</th><th>请求 / 操作</th><th>结果</th><th>判定</th></tr></thead><tbody>
  ${rows(checks)}
  </tbody></table>

  <h2>代码与构建门禁</h2>
  <table><thead><tr><th>命令</th><th>退出码</th><th>结果</th></tr></thead><tbody>
  ${rows(gates)}
  </tbody></table>
  <p class="note">Go 全量测试对隔离 PostgreSQL 串行执行（含 0028 迁移）；Web 串行 63 files / 613 tests、typecheck、build 全绿。</p>

  <h2>浏览器走查</h2>
  <div class="shots">
    ${shots.map(([name, caption]) => img(name, caption)).join("\n    ")}
  </div>
  <p class="note">实测 <code>document.documentElement.scrollWidth</code>：1440=1440、768=768、390=390，均无横向溢出。768 的关键修复点是按内容容器宽度（而非视口）切换：全局侧栏 288px 仍展开时，内容容器只有 480px，<code>@min-[640px]</code> 之前只显示详情并保留返回按钮，避免阅读区被压到约 190px。</p>

  <h2>邮件链路</h2>
  <table><thead><tr><th>场景</th><th>事实</th></tr></thead><tbody>
    <tr><td>表单通知</td><td>表单一提交即入 <code>contact_mail_jobs</code>；worker 自动投递；当前 5 个 job 均为 done</td></tr>
    <tr><td>外部来信</td><td><code>forwarded</code> 1 封；基线哨兵 <code>__hive_contact_baseline_done__</code> 存在，历史邮件记 <code>skipped_initial</code>，不补发</td></tr>
    <tr><td>订阅回信</td><td>订阅地址向 contact@ 发信 → <code>skipped_subscriber</code>，不转发，避免循环</td></tr>
    <tr><td>自动回执/退信</td><td><code>isAutoGenerated</code> 跳过 mailer-daemon / NDR / 自动回复；生产未制造退信，单测覆盖 <code>skipped_auto</code></td></tr>
    <tr><td>游标</td><td>入站只取未读（<code>Unread:true</code>），处理后 <code>SetKeywords $seen</code>；不再使用「最新 N 封」窗口</td></tr>
  </tbody></table>

  <h2>权限委派</h2>
  <table><thead><tr><th>账号</th><th>能力</th><th>结果</th></tr></thead><tbody>
    <tr><td>hiveowner（admin）</td><td>contact:read/write/manage（source=admin）</td><td>全功能；/me 31 项</td></tr>
    <tr><td>临时普通账号</td><td>contact:read + contact:write</td><td>列表 200、PATCH 200、导出 200；订阅新增 403；订阅列表 200；页面无管理入口</td></tr>
    <tr><td>未登录</td><td>—</td><td>管理端点 401；公开 POST /api/contact 仍匿名可用</td></tr>
  </tbody></table>
  <p class="note">临时账号验收完成后已回收两项能力并封禁（审计记录：contact-hub production E2E cleanup）。</p>

  <h2>迁移与回滚</h2>
  <table><thead><tr><th>项</th><th>事实</th></tr></thead><tbody>
    <tr><td>SQLite 备份</td><td><code>/opt/fde2e/data/leads.db.pre-hive-20261217T183837Z</code>（sha256 f112bf30…）</td></tr>
    <tr><td>迁移</td><td>5 行 COPY → staging → INSERT ON CONFLICT；保留 id/created_at/status/payload</td></tr>
    <tr><td>入口切换</td><td>c/www <code>= /api/contact</code> → 127.0.0.1:8804；其余 /api 仍 8787</td></tr>
    <tr><td>旧后台</td><td><code>/admin</code>、<code>/admin.html</code>、<code>/admin/</code> → 301 Hive /contact</td></tr>
    <tr><td>回滚</td><td>恢复 nginx 备份（<code>*.bak-contact-hub-*</code>）即回到 fde2e-core；Hive 新表保留不删</td></tr>
  </tbody></table>

  <h2>已知边界（残余风险）</h2>
  <ul>
    <li>表单除 20/h/IP 外有全站 30/h 与 pending job ≤200 硬上限；攻击者仍可耗尽全站额度，使合法表单在窗口内收到 429。未上验证码/Captcha，影响有界但非零。</li>
    <li>入站转发 30 封/小时；攻击者可耗尽该额度，超出邮件记 <code>skipped_throttled</code> 并标读，不会无限重试，也不会挤占表单发件。</li>
    <li>撤销 <code>contact:manage</code> 或封禁账号会自动停用其创建的订阅；系统/历史订阅（<code>created_by</code> 为空）仍需管理员显式停用。</li>
    <li>一期不转发附件；仅 HTML 正文的来信以纯文本提示代替。</li>
    <li>入站只在 worker 轮询时处理未读邮件；若另有客户端先把 contact@ 邮件标为已读，worker 不会转发该封。</li>
    <li>无活跃订阅时表单通知 job 直接完成；之后新增订阅不会补发历史线索。</li>
  </ul>
</main>
</body>
</html>
`;

writeFileSync(join(here, "report.html"), html);
// The alpha report host serves the directory root; keep index.html byte-identical
// so the public link can stay short and stable.
writeFileSync(join(here, "index.html"), html);
console.log(`contact-hub report: ${join(here, "report.html")} (${html.length} bytes)`);
