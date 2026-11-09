/**
 * 品牌化错误页（site-worker 网关 404/502/504）。
 * 自包含 HTML（无外部资源、无脚本），亮暗自适应；不泄露内部路由信息。
 */
function escapeHtml(value: string): string {
  return value
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
}

export type ErrorPageInput = {
  status: number;
  title: string;
  message: string;
  host?: string | null;
};

export function renderErrorPage(input: ErrorPageInput): string {
  const hostLine = input.host
    ? `<p class="host">${escapeHtml(input.host)}</p>`
    : "";
  return `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<meta name="robots" content="noindex" />
<title>${input.status} · ${escapeHtml(input.title)} · FDE2E</title>
<style>
  :root { color-scheme: light dark; --bg:#fafafa; --fg:#18181b; --muted:#71717a; --line:#e4e4e7; --card:#ffffff; }
  @media (prefers-color-scheme: dark) {
    :root { --bg:#09090b; --fg:#fafafa; --muted:#a1a1aa; --line:#27272a; --card:#111113; }
  }
  * { box-sizing: border-box; }
  body {
    margin: 0; min-height: 100svh; display: grid; place-items: center;
    background: var(--bg); color: var(--fg);
    font-family: ui-sans-serif, system-ui, -apple-system, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif;
    padding: 24px;
  }
  main {
    width: 100%; max-width: 28rem; background: var(--card);
    border: 1px solid var(--line); border-radius: 12px; padding: 32px 28px;
  }
  .brand { display:flex; align-items:center; gap:10px; font-weight:600; letter-spacing:.02em; }
  .brand .dot { width:10px; height:10px; border-radius:999px; background: currentColor; }
  .status { margin: 28px 0 6px; font-size: 44px; line-height: 1; font-weight: 700; letter-spacing: -0.03em; }
  h1 { margin: 0 0 8px; font-size: 18px; }
  p { margin: 0; color: var(--muted); line-height: 1.7; font-size: 14px; }
  .host { margin-top: 12px; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; word-break: break-all; }
  .foot { margin-top: 28px; padding-top: 16px; border-top: 1px solid var(--line); font-size: 12px; color: var(--muted); }
</style>
</head>
<body>
<main>
  <div class="brand"><span class="dot"></span> FDE2E</div>
  <div class="status">${input.status}</div>
  <h1>${escapeHtml(input.title)}</h1>
  <p>${escapeHtml(input.message)}</p>
  ${hostLine}
  <div class="foot">FDE2E 站点服务 · 如为站点所有者，请在 Hive 管理台检查域名与网关配置。</div>
</main>
</body>
</html>`;
}
