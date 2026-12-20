// This file runs with PR write permission. Load it from the workflow commit only.
import { pathToFileURL } from 'node:url';

const marker = '<!-- pkg-pr-new:hive-cli -->';

export async function report(env, request = fetch) {
  const { GITHUB_REPOSITORY: repo, GH_TOKEN: token, PR_NUMBER: number, PREVIEW_SHA: sha,
    PREVIEW_RESULT: result, PREVIEW_URL: url, GITHUB_RUN_ID: run } = env;
  if (!token || !/^[\w.-]+\/[\w.-]+$/.test(repo) || !/^[1-9]\d*$/.test(number) ||
      !/^[0-9a-f]{40}$/.test(sha) || !/^\d+$/.test(run) || !['success', 'failure'].includes(result)) {
    throw new Error('Invalid preview report metadata');
  }
  const expected = `https://pkg.pr.new/${repo}/fde2e-hive@${sha}`;
  const success = result === 'success' && url === expected;
  const log = `https://github.com/${repo}/actions/runs/${run}`;
  const body = [marker, `### hive CLI 预览${success ? '已就绪' : '失败'} · \`${sha.slice(0, 12)}\``,
    success ? `仅在信任此提交时试用（不覆盖全局安装）：\n\n\`\`\`sh\nnpx --yes --package='${expected}' hive version\n\`\`\`\n\n将 \`version\` 换成要测试的命令。此预览不部署服务端。`
      : '构建、测试、发布或预览地址校验未通过。',
    `[查看运行日志](${log})`].join('\n\n');

  async function api(path, method = 'GET') {
    const response = await request(`https://api.github.com/repos/${repo}/${path}`, {
      method, headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
      body: method === 'GET' ? undefined : JSON.stringify({ body }),
    });
    if (!response.ok) throw new Error(`GitHub ${method} ${path}: ${response.status}`);
    return response.json();
  }

  const comments = `issues/${number}/comments`;
  let existing;
  for (let page = 1; ; page++) {
    const items = await api(`${comments}?per_page=100&page=${page}`);
    existing = items.find(item => item.user.login === 'github-actions[bot]' && item.body?.startsWith(marker));
    if (existing || items.length < 100) break;
  }
  const pr = await api(`pulls/${number}`);
  if (pr.state !== 'open' || pr.head.sha !== sha) {
    console.log('PR closed or head changed; skipping preview report.');
    return;
  }
  if (existing) await api(`issues/comments/${existing.id}`, 'PATCH');
  else await api(comments, 'POST');
  if (result === 'success' && !success) throw new Error('Unexpected preview URL');
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) await report(process.env);
