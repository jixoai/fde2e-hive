import assert from 'node:assert/strict';
import test from 'node:test';
import { report } from './pkg-pr-new-report.mjs';

const sha = 'a'.repeat(40);
const env = {
  GITHUB_REPOSITORY: 'jixoai/fde2e-hive', PR_NUMBER: '12', PREVIEW_SHA: sha, GITHUB_RUN_ID: '123',
  PREVIEW_RESULT: 'success', PREVIEW_URL: `https://pkg.pr.new/jixoai/fde2e-hive/fde2e-hive@${sha}`,
  GH_TOKEN: 'fixture',
};
const open = { state: 'open', head: { sha } };
const comment = { id: 9, user: { login: 'github-actions[bot]' }, body: '<!-- pkg-pr-new:hive-cli -->' };

function mock(pr = open, pages = [[]]) {
  const writes = [];
  async function request(url, options) {
    if (options.method === 'GET') return Response.json(url.endsWith('/pulls/12') ? pr : pages.shift());
    writes.push({ method: options.method, path: new URL(url).pathname, ...JSON.parse(options.body) });
    return Response.json({});
  }
  return { writes, request };
}

test('posts the pinned install command, ignoring a copied marker', async () => {
  const { writes, request } = mock(open, [[{ ...comment, user: { login: 'other' } }]]);
  await report(env, request);
  assert.equal(writes.length, 1);
  assert.equal(writes[0].method, 'POST');
  assert.ok(writes[0].body.includes(`--package='${env.PREVIEW_URL}' hive version`));
});

test('finds the bot comment across pages and removes the install link on failure', async () => {
  const { writes, request } = mock(open, [Array(100).fill({ user: { login: 'other' } }), [comment]]);
  await report({ ...env, PREVIEW_RESULT: 'failure' }, request);
  assert.equal(writes[0].method, 'PATCH');
  assert.ok(writes[0].path.endsWith('/issues/comments/9'));
  assert.match(writes[0].body, /actions\/runs\/123/);
  assert.doesNotMatch(writes[0].body, /npx/);
});

test('skips stale and closed PRs', async () => {
  for (const pr of [{ ...open, state: 'closed' }, { ...open, head: { sha: 'b'.repeat(40) } }]) {
    const { writes, request } = mock(pr);
    await report(env, request);
    assert.deepEqual(writes, []);
  }
});

test('never publishes an untrusted URL from the build job', async () => {
  const { writes, request } = mock();
  await assert.rejects(report({ ...env, PREVIEW_URL: env.PREVIEW_URL + '/other' }, request), /Unexpected preview URL/);
  assert.doesNotMatch(writes[0].body, /npx|\/other/);
});
