#!/usr/bin/env node
// Generate the Hive work-mail E2E report from the captured screenshots and
// recorded verification facts. The HTML is generated, never hand-edited.
import { existsSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const shots = (name) => join(here, "shots", name);
const img = (name, caption) =>
  existsSync(shots(name))
    ? `<figure><img src="shots/${name}" alt="${caption}" loading="lazy"/><figcaption>${caption}</figcaption></figure>`
    : `<p class="missing">缺少截图：${name}</p>`;

const dns = [
  ["fde2e.com", "MX 10", "mail.fde2e.com"],
  ["fde2e.com", "TXT", "v=spf1 mx -all"],
  ["_dmarc.fde2e.com", "TXT", "v=DMARC1; p=none; rua=mailto:dmarc@fde2e.com; fo=1"],
  ["v1-ed25519-20261201._domainkey", "TXT", "Ed25519 DKIM（Stalwart 生成）"],
  ["v1-rsa-20261201._domainkey", "TXT", "RSA DKIM（Stalwart 生成，长值分段）"],
  ["mail.fde2e.com", "A", "47.117.152.3（泛解析）"],
];

const api = [
  ["管理员登录", "POST /api/auth/login", "200"],
  ["我的邮箱", "GET /api/mail/me", "200 · hiveowner@fde2e.com · active"],
  ["邮箱列表", "GET /api/admin/mailboxes", "200 · total 1"],
  ["创建 agent 邮箱", "POST /api/admin/mailboxes", "201 · pending"],
  ["reconciler 开通", "POST /api/admin/mail/reconcile", "200 · active · 写 mail.reconcile.run 审计"],
  ["pending 期别名", "POST /api/admin/mail-aliases → provision", "200 · provision 后引擎别名已同步"],
  ["重置邮箱密码", "POST /api/admin/mailboxes/:id/reset-password", "200 · 一次性明文 · no-store"],
  ["自助重置限流", "POST /api/mail/me/password ×5 错", "401 ×5 → 第 6 次 429"],
  ["失败任务重试", "POST /api/admin/mail/jobs/retry", "200 · retried ≥ 1"],
  ["IMAP 登录", "imaplib IMAP4_SSL 993", "OK"],
  ["入站投递", "SMTP 25 → 临时 agent 邮箱", "INBOX 1（反垃圾关闭后）"],
  ["别名投递", "SMTP → alias@fde2e.com → IMAP", "INBOX 1"],
  ["未知收件人", "RCPT no-such@fde2e.com", "550 5.1.1 Mailbox does not exist"],
  ["开放中继", "未认证 RCPT example.com", "550 5.7.1 Relay not allowed"],
  ["From 冒用", "认证 alice 提交 From: ceo@fde2e.com", "550 5.7.1 From header must match"],
  ["停用/恢复", "ban → suspended → unban", "引擎 disabled=true → false；密码不变"],
  ["删除邮箱", "DELETE /api/admin/mailboxes/:id", "200 · deleted；地址保留至引擎销毁"],
  ["删除后 IMAP", "imaplib login", "rejected（账户已销毁）"],
];

const checks = [
  ["Gate 0 入站 25", "check-host.net 5 节点 4 通（CH/ID/PL/VN；UA 超时）", "PASS"],
  ["Gate 0 出站 25", "服务器 → Gmail/QQ 25 全部超时；→ Resend 465 OK", "BLOCKED（预期）"],
  ["DNS", "MX/SPF/DMARC/Ed25519/RSA DKIM 公共解析可见", "PASS"],
  ["TLS", "*.fde2e.com 证书覆盖 mail.fde2e.com；465/993 隐式 TLS", "PASS"],
  ["入站", "外部 SMTP → admin/postmaster → INBOX；agent 邮箱 → INBOX", "PASS"],
  ["出站中继", "Stalwart → smtp.resend.com:465；Resend 550 域名未验证", "BLOCKED（Owner 验证域名）"],
  ["From 头防冒用", "DATA-stage from-header；spoofed From → 550；本人 From → 250", "PASS"],
  ["未知收件人 / 开放中继", "550 5.1.1 / 550 5.7.1", "PASS"],
  ["控制面", "创建 → 开通 → 重置 → 别名 → 停用/恢复 → 删除 → 失败任务重试", "PASS"],
  ["反垃圾", "SpamSettings.enable=false；消息进 INBOX 而非 Junk Mail", "PASS"],
  ["Webmail", "mail.fde2e.com 登录/收件箱（SnappyMail）", "PASS"],
  ["Webmail 管理面板", "?admin / ?admin= / ?admin=1 / ?foo&admin / ?%61dmin → 403；容器内 allow_admin_panel=Off", "PASS"],
  ["备份/恢复", "停容器冷备 2.5MB；tar/gzip 回读；临时容器 healthz=200", "PASS"],
  ["TLS 续期", "每日 03:47 tls-sync；证书未变时幂等退出", "PASS"],
  ["内存", "Stalwart ~64MiB / SnappyMail ~42MiB；宿主 available ~256MiB", "PASS（需监控）"],
];

const commands = [
  ["cd server && gofmt -l .", "0", "空"],
  ["cd server && go vet ./...", "0", "无输出"],
  ["cd server && go test -count=1 ./...", "0", "18 包 ok（httpapi 9.4s / mail 0.3s）"],
  ["cd server && go run ./cmd/hive spec check", "0", "spec check: OK (api/openapi.json)"],
  ["pnpm --filter @fde2e-hive/web typecheck", "0", "tsc --noEmit"],
  ["vitest run --no-file-parallelism", "0", "50 files / 509 tests passed"],
  ["openspec validate feat-hive-mail-service --strict", "0", "valid"],
  ["curl https://mail.fde2e.com/?admin", "0", "403"],
  ["SMTP AUTH + spoofed From", "0", "550 5.7.1 The From header must match"],
  ["SMTP 25 未认证外部 RCPT", "0", "550 5.7.1 Relay not allowed"],
  ["/opt/fde2e/hive/bin/mail-backup.sh", "0", "2.5M；Stalwart 恢复 Up"],
  ["mail-tls-sync.sh", "0", "mail tls unchanged"],
];

const reviews = [
  [
    "A 安全红队",
    "通过（P0 0 / P1 3→0）",
    "3 个 P1 全部修复并复测：From 头伪造 550、管理面板所有 URL 形态 403、自助重置并发限流（单飞 + 原子配额）。开放中继/未知收件人/越权均被拒。",
  ],
  [
    "B 功能与链路红队",
    "通过（P0 0 / P1 9→0；外部 1）",
    "别名 pending 期同步、删除幂等/地址保留、崩溃 running job 回收、provision 不复活已删邮箱、部署脚本投递邮件资产、冷备+恢复演练、TLS 续期钩子、报告证据均已补齐。Resend 域名验证仍是 Owner 外部阻塞。",
  ],
  [
    "C 视觉与设备红队",
    "通过（P0 0 / P1 2→0）",
    "768 邮箱管理改用卡片分支，不再截断表格；健康条中文化并标红异常项。375/390/768/1440 四档重拍，无页面级横向溢出。",
  ],
];

const defects = [
  ["From 头可冒用任意 @fde2e.com", "P1", "configure-stalwart.py 增加 DATA-stage from-header Sieve；实测 spoof → 550", "已修复"],
  ["Webmail ?admin 边缘 403 可绕过", "P1", "nginx 改查 $args 并拦截百分号编码；SnappyMail allow_admin_panel=Off；实测 5 种 URL 均 403", "已修复"],
  ["自助重置限流可被并发绕过 / argon2 OOM", "P1", "原子 Begin/Finish + 单飞信号量；6 次请求 429", "已修复"],
  ["pending 期创建的别名丢失", "P1", "provisionJob 创建引擎账户后同步全量别名；Go 测试覆盖", "已修复"],
  ["删除后重建复用旧引擎账户 / 旧 delete 反杀", "P1", "地址保留到 delete job 成功；delete notFound 视为成功；orphan 按 local part 查找销毁", "已修复"],
  ["running 任务崩溃后永久卡死", "P1", "10 分钟 stale running 回收；启动/每分钟扫描", "已修复"],
  ["provision 复活已删邮箱", "P1", "UPDATE 加 status <> 'deleted' 守卫；删除后 auto-provision 不再重建", "已修复"],
  ["deploy-go.sh 未投递邮件资产", "P1", "脚本随 deploy 投递 mail/、nginx vhost、backup/TLS cron 并 reload", "已修复"],
  ["热备 RocksDB / 无恢复演练", "P1", "备份前停 Stalwart；tar/gzip 回读 + 临时容器 healthz=200", "已修复"],
  ["768 表格截断 / 健康条英文", "P1", "卡片断点提升到 1024；后台任务/待处理/失败中文化", "已修复"],
  ["出站真实投递", "外部", "Resend 要求 Owner 在控制台验证 fde2e.com；验证前 550", "待 Owner"],
];

const html = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>Hive 工作邮箱 E2E 报告 · 2026-12-01</title>
<style>
  :root { color-scheme: dark; --bg:#0f1115; --card:#171a21; --line:#2a2f3a; --text:#e8eaf0; --muted:#9aa3b2; --ok:#4ade80; --warn:#fbbf24; --bad:#f87171; --accent:#93c5fd; }
  * { box-sizing: border-box; }
  body { margin:0; background:var(--bg); color:var(--text); font:15px/1.65 -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif; }
  main { max-width:1180px; margin:0 auto; padding:40px 24px 80px; }
  h1 { font-size:30px; margin:0 0 8px; }
  h2 { font-size:20px; margin:36px 0 12px; border-bottom:1px solid var(--line); padding-bottom:8px; }
  h3 { font-size:16px; margin:22px 0 8px; }
  p, li { color:var(--text); }
  .sub { color:var(--muted); margin:0 0 24px; }
  .grid { display:grid; grid-template-columns:repeat(auto-fit,minmax(260px,1fr)); gap:12px; }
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
  .callout { border-left:3px solid var(--warn); background:#1c1a12; padding:12px 16px; border-radius:6px; }
  .callout strong { color:var(--warn); }
  .missing { color:var(--bad); }
  .note { color:var(--muted); font-size:13px; }
  a { color:var(--accent); }
</style>
</head>
<body>
<main>
  <h1>Hive 工作邮箱 · E2E 报告</h1>
  <p class="sub">2026-12-01 · 生产环境 fde2e-cloud · Stalwart v1.2.2 + SnappyMail v3.2.0 · 报告由 <code>qa/mail-e2e/generate-report.mjs</code> 生成</p>

  <div class="grid">
    <div class="card"><b>收信</b><span class="ok">PASS</span><br/>MX → 25 → Stalwart → IMAP/Webmail</div>
    <div class="card"><b>发信链路</b><span class="ok">PASS（链路）</span><br/>Stalwart → Resend 465；From 头已强制对齐</div>
    <div class="card"><b>域名验证</b><span class="warn">待 Owner</span><br/>fde2e.com 未在 Resend 验证</div>
    <div class="card"><b>控制面</b><span class="ok">PASS</span><br/>创建→开通→重置→停用→删除→重试</div>
    <div class="card"><b>反垃圾</b><span class="ok">已关闭</span><br/>全量投递；未来外置 AI</div>
    <div class="card"><b>内存</b><span class="warn">需监控</span><br/>Stalwart ~64MiB / Webmail ~42MiB</div>
  </div>

  <div class="callout" style="margin-top:18px">
    <strong>唯一外部阻塞（Owner）：</strong>在 Resend 控制台验证 <code>fde2e.com</code>，并按 Resend 提供的记录补齐 SPF/DKIM。
    验证前出站会被 Resend 以 <code>550 The fde2e.com domain is not verified</code> 拒绝并生成 DSN；验证后无需改代码即可投递。
    send-only key 已写入服务器 <code>.env</code>（0600）。
  </div>

  <h2>1. 验证矩阵</h2>
  <table>
    <thead><tr><th>项目</th><th>证据</th><th>结论</th></tr></thead>
    <tbody>${checks.map(([name, evidence, result]) => `<tr><td>${name}</td><td>${evidence}</td><td class="${result.startsWith("PASS") ? "ok" : "warn"}">${result}</td></tr>`).join("")}</tbody>
  </table>

  <h2>2. 命令与退出码</h2>
  <table>
    <thead><tr><th>命令 / 动作</th><th>退出码</th><th>关键输出</th></tr></thead>
    <tbody>${commands.map(([cmd, code, out]) => `<tr><td><code>${cmd}</code></td><td>${code}</td><td>${out}</td></tr>`).join("")}</tbody>
  </table>

  <h2>3. DNS</h2>
  <table>
    <thead><tr><th>名称</th><th>类型</th><th>值 / 说明</th></tr></thead>
    <tbody>${dns.map(([name, type, value]) => `<tr><td><code>${name}</code></td><td>${type}</td><td>${value}</td></tr>`).join("")}</tbody>
  </table>
  <p class="note">DKIM 的权威来源是 Stalwart <code>x:Domain/get.dnsZoneFile</code>；生产 Ed25519/RSA 记录已用公共解析器验证。DMARC 先 <code>p=none</code>，Resend 域名验证后按 Resend 记录补 SPF/DKIM 再切 quarantine。</p>

  <h2>4. 控制面 API 闭环</h2>
  <table>
    <thead><tr><th>步骤</th><th>接口 / 动作</th><th>结果</th></tr></thead>
    <tbody>${api.map(([step, action, result]) => `<tr><td>${step}</td><td><code>${action}</code></td><td>${result}</td></tr>`).join("")}</tbody>
  </table>
  <p class="note">临时 agent 邮箱测完即删；数据库只保留 <code>hiveowner@fde2e.com</code>。所有管理员动作写审计；失败任务可在健康条「重试失败任务」恢复。</p>

  <h2>5. 工作邮箱（自助页）</h2>
  <h3>1440×900 / 390×844</h3>
  <div class="grid">${img("mail-self-1440.png", "工作邮箱 · 1440×900")}${img("mail-self-390.png", "工作邮箱 · 390×844")}</div>
  <h3>375×667 / 768×1024</h3>
  <div class="grid">${img("mail-self-375.png", "工作邮箱 · 375×667")}${img("mail-self-768.png", "工作邮箱 · 768×1024")}</div>
  <p class="note">成功态包含地址、状态、配额/用量、IMAP/SMTP 客户端参数、webmail 入口、一次性密码重置；空态/权限不足/错误/加载由 <code>mail-page.test.tsx</code> 与页面五态覆盖。权限不足使用统一 <code>CapabilityDenied</code>，不再泄露 <code>mail.basic</code> 原始 slug。</p>

  <h2>6. 邮箱管理（admin）</h2>
  <h3>1440×900 / 390×844</h3>
  <div class="grid">${img("mailboxes-1440.png", "邮箱管理 · 1440×900")}${img("mailboxes-390.png", "邮箱管理 · 390×844")}</div>
  <h3>375×667 / 768×1024</h3>
  <div class="grid">${img("mailboxes-375.png", "邮箱管理 · 375×667")}${img("mailboxes-768.png", "邮箱管理 · 768×1024")}</div>
  <h3>筛选空态</h3>
  <div class="grid">${img("mailboxes-empty-1440.png", "没有匹配的邮箱 · 1440×900")}${img("mailboxes-empty-390.png", "没有匹配的邮箱 · 390×844")}</div>
  <p class="note">768 及以下使用卡片分支，表格不再被截断；健康条展示引擎/MX/SPF/DMARC/中继 TCP/pending-failed，异常项标红。行操作含重置密码、别名、停用/恢复、删除（键入地址确认）。</p>

  <h2>7. Webmail（mail.fde2e.com）</h2>
  <div class="grid">${img("webmail-inbox-1440.png", "SnappyMail 收件箱 · 1440×900")}${img("webmail-inbox-390.png", "SnappyMail 收件箱 · 390×844")}</div>
  <p class="note">登录 = 邮箱地址 + 邮箱密码（与 Hive 登录密码分离）；web 管理面板在 OpenResty 边缘 403 且应用层 <code>allow_admin_panel=Off</code>，域名配置走文件层。收件箱中的 <code>E2E webmail inbound</code> 为外部 SMTP 投递。</p>

  <h2>8. 三轴审查</h2>
  <table>
    <thead><tr><th>轴</th><th>结论</th><th>证据</th></tr></thead>
    <tbody>${reviews.map(([axis, verdict, evidence]) => `<tr><td>${axis}</td><td class="ok">${verdict}</td><td>${evidence}</td></tr>`).join("")}</tbody>
  </table>

  <h2>9. 缺陷分级与修复</h2>
  <table>
    <thead><tr><th>缺陷</th><th>级别</th><th>修复 / 证据</th><th>状态</th></tr></thead>
    <tbody>${defects.map(([name, level, fix, status]) => `<tr><td>${name}</td><td>${level}</td><td>${fix}</td><td class="${status === "已修复" ? "ok" : "warn"}">${status}</td></tr>`).join("")}</tbody>
  </table>

  <h2>10. 运行手册</h2>
  <p>部署/重建：<code>deploy/hive/mail/README.md</code> 与 <code>bootstrap-stalwart.sh</code>；备份：<code>/opt/fde2e/hive/bin/mail-backup.sh</code>（每日 03:17，停容器冷备，保留 14 天）；TLS：<code>/opt/fde2e/hive/bin/mail-tls-sync.sh</code>（每日 03:47，证书变更时重启 Stalwart）。内存告警先停 SnappyMail，邮件引擎与 IMAP 客户端继续可用。</p>
</main>
</body>
</html>
`;

writeFileSync(join(here, "report.html"), html);
console.log("report written:", join(here, "report.html"));
