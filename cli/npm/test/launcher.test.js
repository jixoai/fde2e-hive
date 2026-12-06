'use strict';

/**
 * hive CLI 启动器测试（`node --test`）。
 *
 * 全部走本地 mock HTTP server：不触达真实网络，也不执行真实 Go 二进制。
 * 需要 fork 启动器的用例一律把下载源（HIVE_CLI_BINARY_BASE /
 * HIVE_CLI_GITHUB_RELEASE_BASE / HIVE_CLI_MIRRORS）指向本地服务。
 * 子进程必须用异步 spawn：spawnSync 会阻塞父事件循环，mock server 无法应答。
 */

const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const fs = require('node:fs');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const { spawn } = require('node:child_process');
const { after, test } = require('node:test');

const launcher = require('../lib/launcher.js');

const BIN = path.join(__dirname, '..', 'bin', 'hive.js');
const VERSION = launcher.VERSION;
const PLATFORM = launcher.platformKey();
const POSIX_ONLY = process.platform !== 'win32';
const createdDirs = [];

/** 假二进制：POSIX shell 脚本；回显参数并以 7 退出。exec 用例只在非 Windows 跑。 */
const FAKE_SCRIPT = '#!/bin/sh\nprintf "fake-hive-args:%s\\n" "$*"\nprintf "fake-hive-stderr\\n" >&2\nexit 7\n';

function sha256(text) {
  return crypto.createHash('sha256').update(text).digest('hex');
}

/**
 * 本地 mock 源。routes: { '/path': string | {body,status,type} | (req,res)=>void }
 */
function startServer(routes) {
  const state = { requests: [] };
  const server = http.createServer((req, res) => {
    const url = new URL(req.url, 'http://127.0.0.1');
    state.requests.push(url.pathname);
    const route = routes[url.pathname];
    if (route === undefined) {
      res.writeHead(404, { 'content-type': 'text/plain' });
      res.end('not found');
      return;
    }
    if (typeof route === 'function') {
      route(req, res);
      return;
    }
    if (typeof route === 'string') {
      res.writeHead(200, { 'content-type': 'text/plain' });
      res.end(route);
      return;
    }
    res.writeHead(route.status ?? 200, { 'content-type': route.type ?? 'text/plain' });
    res.end(route.body ?? '');
  });
  return new Promise((resolve) => {
    server.listen(0, '127.0.0.1', () => {
      state.base = `http://127.0.0.1:${server.address().port}`;
      state.server = server;
      resolve(state);
    });
  });
}

function stopServer(state) {
  return new Promise((resolve) => state.server.close(resolve));
}

function mkCache() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'hive-launcher-test-'));
  createdDirs.push(dir);
  return dir;
}

function newEnv(overrides = {}) {
  const env = { ...process.env, ...overrides };
  for (const [key, value] of Object.entries(env)) {
    if (value === undefined) delete env[key];
  }
  return env;
}

function runLauncher(args, env) {
  return new Promise((resolve) => {
    const child = spawn(process.execPath, [BIN, ...args], { env, stdio: ['ignore', 'pipe', 'pipe'] });
    let stdout = '';
    let stderr = '';
    child.stdout.on('data', (chunk) => {
      stdout += chunk;
    });
    child.stderr.on('data', (chunk) => {
      stderr += chunk;
    });
    const timer = setTimeout(() => child.kill('SIGKILL'), 60_000);
    child.on('error', (err) => {
      clearTimeout(timer);
      resolve({ code: null, signal: null, stdout, stderr: `${stderr}\nspawn error: ${err.message}` });
    });
    child.on('close', (code, signal) => {
      clearTimeout(timer);
      resolve({ code, signal, stdout, stderr });
    });
  });
}

/**
 * 默认把所有下载源钉死到不可达的本地地址：任何漏网的默认源（GitHub 直链）
 * 都不会真的出网，测试因此是封闭的。需要第二个源的用例显式覆盖。
 */
function noNetworkEnv(cacheDir, overrides = {}) {
  return newEnv({
    HIVE_CLI_CACHE_DIR: cacheDir,
    HIVE_CLI_MIRRORS: '',
    HIVE_CLI_BINARY: undefined,
    HIVE_CLI_NO_DOWNLOAD: undefined,
    HIVE_CLI_BINARY_BASE: 'http://127.0.0.1:1/blocked',
    HIVE_CLI_GITHUB_RELEASE_BASE: 'http://127.0.0.1:1/blocked',
    ...overrides,
  });
}

function expectedCachePath(cacheDir, key = PLATFORM) {
  return path.join(cacheDir, `v${VERSION}`, key, launcher.binaryFileName(key));
}

// ---------------------------------------------------------------------------
// 纯函数：平台口径 / 校验清单解析 / URL 脱敏 / 源顺序
// ---------------------------------------------------------------------------

test('platformKey 归一化：windows→win32、amd64→x64、aarch64→arm64', () => {
  assert.equal(launcher.platformKey('darwin', 'arm64'), 'darwin-arm64');
  assert.equal(launcher.platformKey('linux', 'amd64'), 'linux-x64');
  assert.equal(launcher.platformKey('windows', 'x64'), 'win32-x64');
  assert.equal(launcher.platformKey('linux', 'aarch64'), 'linux-arm64');
  assert.equal(launcher.platformKey('freebsd', 'x64'), 'freebsd-x64');
});

test('资产名与缓存文件名：windows 带 .exe', () => {
  assert.equal(launcher.assetFileName('linux-arm64'), 'hive-linux-arm64');
  assert.equal(launcher.assetFileName('win32-arm64'), 'hive-win32-arm64.exe');
  assert.equal(launcher.binaryFileName('linux-x64'), 'hive');
  assert.equal(launcher.binaryFileName('win32-x64'), 'hive.exe');
});

test('六个支持平台，其它平台抛 UnsupportedPlatformError（含手动下载路径）', () => {
  assert.deepEqual(launcher.SUPPORTED_PLATFORMS, [
    'darwin-x64',
    'darwin-arm64',
    'linux-x64',
    'linux-arm64',
    'win32-x64',
    'win32-arm64',
  ]);
  for (const key of launcher.SUPPORTED_PLATFORMS) {
    assert.equal(launcher.assertSupportedPlatform(key), key);
  }
  assert.throws(
    () => launcher.assertSupportedPlatform('freebsd-x64'),
    (err) => err.code === 'UNSUPPORTED_PLATFORM' && /手动下载/.test(err.message) && /freebsd-x64/.test(err.message)
  );
  assert.throws(() => launcher.downloadSources('freebsd-x64', {}), { code: 'UNSUPPORTED_PLATFORM' });
});

test('parseChecksums 兼容 sha256sum 三种写法并忽略其他文件', () => {
  const sums = [
    `${'a'.repeat(64)}  hive-darwin-amd64`,
    '# comment',
    `${sha256(FAKE_SCRIPT)} *hive-linux-x64`,
    `${'b'.repeat(64)}  ./out/hive-win32-arm64.exe`,
  ].join('\n');
  assert.equal(launcher.parseChecksums(sums, 'hive-linux-x64'), sha256(FAKE_SCRIPT));
  assert.equal(launcher.parseChecksums(sums, 'hive-win32-arm64.exe'), 'b'.repeat(64));
  assert.equal(launcher.parseChecksums(sums, 'hive-linux-arm64'), null);
  assert.equal(launcher.parseChecksums('garbage', 'hive-linux-x64'), null);
});

test('sanitizeUrl 去掉查询串与 fragment', () => {
  assert.equal(launcher.sanitizeUrl('https://example.com/a/b?token=secret#frag'), 'https://example.com/a/b');
  assert.equal(launcher.sanitizeUrl('not a url?x=1'), 'not a url');
});

test('凭据只发给 GitHub 官方主机；镜像/自建基址绝不带 token', () => {
  const env = { HIVE_CLI_GITHUB_TOKEN: 'ghp_secret' };
  assert.equal(launcher.authorizationFor('https://github.com/o/r/releases/download/v1/hive-linux-x64', env), 'Bearer ghp_secret');
  assert.equal(launcher.authorizationFor('https://api.github.com/repos/o/r', env), 'Bearer ghp_secret');
  assert.equal(launcher.authorizationFor('https://gh-proxy.com/https://github.com/o/r', env), null, '第三方镜像不转发 token');
  assert.equal(launcher.authorizationFor('https://intranet.example/mirror/hive', env), null);
  assert.equal(launcher.authorizationFor('https://github.com/o/r/x', {}), null, '无 token 时匿名');
  assert.equal(launcher.authorizationFor('not-a-url', env), null);
});

test('下载请求按主机决定是否带 Authorization（GitHub 带、本地 mock 不带）', async (t) => {
  const seen = [];
  const cacheDir = mkCache();
  const server = await startServer({
    [`/hive-${PLATFORM}`]: (req, res) => {
      seen.push(req.headers.authorization || null);
      res.writeHead(200, { 'content-type': 'application/octet-stream' });
      res.end(FAKE_SCRIPT);
    },
    '/SHA256SUMS': (req, res) => {
      seen.push(req.headers.authorization || null);
      res.writeHead(200, { 'content-type': 'text/plain' });
      res.end(`${sha256(FAKE_SCRIPT)}  hive-${PLATFORM}\n`);
    },
  });
  t.after(() => stopServer(server));

  await launcher.ensureBinary({
    key: PLATFORM,
    env: {
      ...process.env,
      HIVE_CLI_CACHE_DIR: cacheDir,
      HIVE_CLI_BINARY_BASE: server.base,
      HIVE_CLI_GITHUB_RELEASE_BASE: 'http://127.0.0.1:1/blocked',
      HIVE_CLI_MIRRORS: '',
      HIVE_CLI_GITHUB_TOKEN: 'ghp_secret',
    },
    log: () => {},
  });

  assert.deepEqual(seen, [null, null], '非 GitHub 主机绝不附带 token');
});

test('下载源顺序：显式 base → GitHub Releases 直链 → 镜像列表', () => {
  const env = {
    HIVE_CLI_BINARY_BASE: 'https://mirror.example/base/',
    HIVE_CLI_MIRRORS: 'https://gh-proxy.com/{url},https://ghproxy.net',
    HIVE_CLI_GITHUB_RELEASE_BASE: 'https://gh.example/releases/v0.2.0',
  };
  const sources = launcher.downloadSources('darwin-arm64', env);
  assert.deepEqual(
    sources.map((source) => source.binaryUrl),
    [
      'https://mirror.example/base/hive-darwin-arm64',
      'https://gh.example/releases/v0.2.0/hive-darwin-arm64',
      'https://gh-proxy.com/https://gh.example/releases/v0.2.0/hive-darwin-arm64',
      'https://ghproxy.net/hive-darwin-arm64',
    ]
  );
  assert.deepEqual(
    sources.map((source) => source.checksumsUrl),
    [
      'https://mirror.example/base/SHA256SUMS',
      'https://gh.example/releases/v0.2.0/SHA256SUMS',
      'https://gh-proxy.com/https://gh.example/releases/v0.2.0/SHA256SUMS',
      'https://ghproxy.net/SHA256SUMS',
    ]
  );
});

test('默认源：GitHub Release + gh-proxy 镜像（HIVE_CLI_MIRRORS 可覆盖为空）', () => {
  const sources = launcher.downloadSources('linux-x64', {});
  assert.equal(sources[0].label, 'GitHub Release');
  assert.match(sources[0].binaryUrl, /^https:\/\/github\.com\/jixoai\/fde2e-hive\/releases\/download\/v\d+\.\d+\.\d+\/hive-linux-x64$/);
  assert.equal(sources[0].checksumsUrl.endsWith('/SHA256SUMS'), true);
  assert.ok(sources.length >= 2, '至少一个镜像');
  assert.match(sources[1].binaryUrl, /https:\/\/gh-proxy\.com\/https:\/\/github\.com/);
  assert.equal(launcher.downloadSources('linux-x64', { HIVE_CLI_MIRRORS: '' }).length, 1);
  assert.deepEqual(launcher.mirrorList({ HIVE_CLI_MIRRORS: ' a , ,b ' }), ['a', 'b']);
});

test('镜像模板展开：{url} 替换、基址拼接、带查询串的基址', () => {
  const direct = 'https://github.example/v0.2.0/hive-linux-x64';
  assert.equal(launcher.expandMirror('https://gh-proxy.com/{url}', direct, 'hive-linux-x64'), `https://gh-proxy.com/${direct}`);
  assert.equal(launcher.expandMirror('https://m.example/base/', direct, 'hive-linux-x64'), 'https://m.example/base/hive-linux-x64');
  assert.equal(
    launcher.expandMirror('https://m.example/d?token=abc', direct, 'hive-linux-x64'),
    'https://m.example/d/hive-linux-x64?token=abc',
    '资产名必须在查询串之前'
  );
  assert.equal(
    launcher.expandMirror('https://m.example/d?token=abc#frag', direct, 'SHA256SUMS'),
    'https://m.example/d/SHA256SUMS?token=abc#frag'
  );
});

test('默认缓存路径 <HOME>/.hive/bin/v<ver>/<platform>/hive[.exe]（HIVE_CLI_CACHE_DIR 可覆盖）', () => {
  const home = path.join(os.tmpdir(), 'hive-home-test');
  const env = { HOME: home };
  assert.equal(
    launcher.cacheBinaryPath('darwin-arm64', env),
    path.join(home, '.hive', 'bin', `v${VERSION}`, 'darwin-arm64', 'hive')
  );
  assert.equal(
    launcher.cacheBinaryPath('win32-arm64', { HIVE_CLI_CACHE_DIR: '~/custom cache' }),
    path.join(os.homedir(), 'custom cache', `v${VERSION}`, 'win32-arm64', 'hive.exe')
  );
});

// ---------------------------------------------------------------------------
// 下载：首次下载 + 校验 + 缓存命中 + exec 语义
// ---------------------------------------------------------------------------

test('首次下载 → SHA256 校验 → 原子落盘 → exec 透传参数与退出码；二次命中不再下载', async (t) => {
  if (!POSIX_ONLY) return t.skip('POSIX-only exec 用例');
  const cacheDir = mkCache();
  const script = FAKE_SCRIPT;
  const server = await startServer({
    [`/hive-${PLATFORM}`]: script,
    '/SHA256SUMS': `${sha256(script)}  hive-${PLATFORM}\n`,
  });
  t.after(() => stopServer(server));

  const env = noNetworkEnv(cacheDir, {
    HIVE_CLI_BINARY_BASE: server.base,
    HIVE_CLI_GITHUB_RELEASE_BASE: `${server.base}/should-not-be-used`,
  });
  const result = await runLauncher(['version', '--json'], env);

  assert.equal(result.code, 7, result.stderr);
  assert.match(result.stdout, /fake-hive-args:version --json/);
  assert.match(result.stderr, /fake-hive-stderr/);
  const binaryPath = expectedCachePath(cacheDir);
  assert.ok(fs.existsSync(binaryPath), '二进制应落盘');
  assert.equal(fs.readFileSync(binaryPath, 'utf8'), script);
  assert.equal(fs.readFileSync(`${binaryPath}.sha256`, 'utf8').trim(), sha256(script));
  assert.equal(fs.statSync(binaryPath).mode & 0o777, 0o755, 'POSIX 应设为 755');
  assert.deepEqual(
    fs.readdirSync(path.dirname(binaryPath)).filter((name) => name.startsWith('.download-')),
    [],
    '不应残留临时文件'
  );
  // 每个源都先取 SHA256SUMS（拿到期望值）再取二进制。
  assert.deepEqual(server.requests, ['/SHA256SUMS', `/hive-${PLATFORM}`]);

  // 第二次：缓存命中，零下载请求。
  const secondResult = await runLauncher(['version'], env);
  assert.equal(secondResult.code, 7);
  assert.match(secondResult.stdout, /fake-hive-args:version/);
  assert.doesNotMatch(secondResult.stderr, /正在下载/);
  assert.deepEqual(server.requests, ['/SHA256SUMS', `/hive-${PLATFORM}`], '缓存命中不应再发请求');
});

test('缓存命中且校验通过时，即使 NO_DOWNLOAD=1 也直接 exec', async () => {
  if (!POSIX_ONLY) return;
  const cacheDir = mkCache();
  const binaryPath = expectedCachePath(cacheDir);
  fs.mkdirSync(path.dirname(binaryPath), { recursive: true });
  fs.writeFileSync(binaryPath, FAKE_SCRIPT, { mode: 0o755 });
  fs.writeFileSync(`${binaryPath}.sha256`, `${sha256(FAKE_SCRIPT)}\n`);

  const result = await runLauncher(['version'], noNetworkEnv(cacheDir, { HIVE_CLI_NO_DOWNLOAD: '1' }));
  assert.equal(result.code, 7, result.stderr);
  assert.match(result.stdout, /fake-hive-args:version/);
  assert.doesNotMatch(result.stderr, /HIVE_CLI_NO_DOWNLOAD/);
});

test('第一个源 404 → 回退第二个源并成功', async (t) => {
  const cacheDir = mkCache();
  const script = FAKE_SCRIPT;
  const first = await startServer({});
  const second = await startServer({
    [`/hive-${PLATFORM}`]: script,
    '/SHA256SUMS': `${sha256(script)}  hive-${PLATFORM}\n`,
  });
  t.after(() => Promise.all([stopServer(first), stopServer(second)]));

  const result = await runLauncher(['version'], noNetworkEnv(cacheDir, {
    HIVE_CLI_BINARY_BASE: first.base,
    HIVE_CLI_GITHUB_RELEASE_BASE: second.base,
  }));

  assert.match(result.stderr, /回退下一个/, result.stderr);
  assert.deepEqual(first.requests, ['/SHA256SUMS']);
  assert.ok(fs.existsSync(expectedCachePath(cacheDir)), '回退源应成功落盘');
  if (POSIX_ONLY) assert.equal(result.code, 7, result.stderr);
});

test('第一个源 SHA256 不匹配 → 换下一个源；不落盘半成品', async (t) => {
  const cacheDir = mkCache();
  const script = FAKE_SCRIPT;
  const first = await startServer({
    [`/hive-${PLATFORM}`]: script,
    '/SHA256SUMS': `${sha256('other-content')}  hive-${PLATFORM}\n`,
  });
  const second = await startServer({
    [`/hive-${PLATFORM}`]: script,
    '/SHA256SUMS': `${sha256(script)}  hive-${PLATFORM}\n`,
  });
  t.after(() => Promise.all([stopServer(first), stopServer(second)]));

  const result = await runLauncher(['version'], noNetworkEnv(cacheDir, {
    HIVE_CLI_BINARY_BASE: first.base,
    HIVE_CLI_GITHUB_RELEASE_BASE: second.base,
  }));

  assert.match(result.stderr, /SHA256 校验失败/, result.stderr);
  const binaryPath = expectedCachePath(cacheDir);
  assert.equal(fs.readFileSync(binaryPath, 'utf8'), script);
  assert.equal(fs.readFileSync(`${binaryPath}.sha256`, 'utf8').trim(), sha256(script));
  if (POSIX_ONLY) assert.equal(result.code, 7, result.stderr);
});

test('全部源失败 → 非 0 退出，错误含手动下载路径与本地二进制提示', async (t) => {
  const cacheDir = mkCache();
  const first = await startServer({});
  const second = await startServer({});
  t.after(() => Promise.all([stopServer(first), stopServer(second)]));

  const result = await runLauncher(['version'], noNetworkEnv(cacheDir, {
    HIVE_CLI_BINARY_BASE: first.base,
    HIVE_CLI_GITHUB_RELEASE_BASE: second.base,
  }));

  assert.equal(result.code, 2, result.stderr);
  assert.match(result.stderr, /下载 .* 二进制失败/);
  assert.match(result.stderr, /已尝试 2 个下载源/);
  assert.match(result.stderr, /1\. HIVE_CLI_BINARY_BASE：HTTP 404/, '逐源列出失败原因');
  assert.match(result.stderr, /2\. GitHub Release/);
  assert.match(result.stderr, /手动下载：http:\/\/127\.0\.0\.1:\d+\/hive-/);
  assert.match(result.stderr, /校验清单：http:\/\/127\.0\.0\.1:\d+\/SHA256SUMS/);
  assert.match(result.stderr, /HIVE_CLI_BINARY=/);
  assert.match(result.stderr, /HIVE_CLI_BINARY_BASE=/);
  assert.equal(fs.existsSync(expectedCachePath(cacheDir)), false);
  assert.deepEqual(fs.readdirSync(path.dirname(expectedCachePath(cacheDir))).filter((n) => n.startsWith('.download-')), []);
});

test('SHA256SUMS 缺少本平台条目 → 不下载二进制、不落盘', async (t) => {
  const cacheDir = mkCache();
  const server = await startServer({
    '/SHA256SUMS': `${'a'.repeat(64)}  hive-win32-arm64.exe\n`,
  });
  t.after(() => stopServer(server));

  const result = await runLauncher(['version'], noNetworkEnv(cacheDir, { HIVE_CLI_BINARY_BASE: server.base }));
  assert.equal(result.code, 2, result.stderr);
  assert.match(result.stderr, /SHA256SUMS 中缺少/);
  assert.deepEqual(server.requests, ['/SHA256SUMS'], '缺条目时不应请求二进制');
  assert.equal(fs.existsSync(expectedCachePath(cacheDir)), false);
});

test('已缓存但校验失败 → 重新下载并原子替换（旧内容被覆盖）', async (t) => {
  const cacheDir = mkCache();
  const binaryPath = expectedCachePath(cacheDir);
  fs.mkdirSync(path.dirname(binaryPath), { recursive: true });
  fs.writeFileSync(binaryPath, 'stale-content', { mode: 0o755 });
  fs.writeFileSync(`${binaryPath}.sha256`, `${sha256('other')}\n`);

  const server = await startServer({
    [`/hive-${PLATFORM}`]: FAKE_SCRIPT,
    '/SHA256SUMS': `${sha256(FAKE_SCRIPT)}  hive-${PLATFORM}\n`,
  });
  t.after(() => stopServer(server));

  const result = await runLauncher(['version'], noNetworkEnv(cacheDir, { HIVE_CLI_BINARY_BASE: server.base }));
  assert.match(result.stderr, /缓存校验失败/);
  assert.equal(fs.readFileSync(binaryPath, 'utf8'), FAKE_SCRIPT);
  assert.equal(fs.readFileSync(`${binaryPath}.sha256`, 'utf8').trim(), sha256(FAKE_SCRIPT));
  assert.equal(fs.statSync(binaryPath).mode & 0o777, 0o755);
  if (POSIX_ONLY) assert.equal(result.code, 7, result.stderr);
});

test('缓存二进制被篡改 → 不 exec 篡改内容，重新下载后 exec 新二进制', async (t) => {
  if (!POSIX_ONLY) return t.skip('POSIX-only exec 用例');
  const cacheDir = mkCache();
  const binaryPath = expectedCachePath(cacheDir);
  fs.mkdirSync(path.dirname(binaryPath), { recursive: true });
  fs.writeFileSync(binaryPath, FAKE_SCRIPT, { mode: 0o755 });
  fs.writeFileSync(`${binaryPath}.sha256`, `${'a'.repeat(64)}\n`);

  const fresh = '#!/bin/sh\nprintf "fresh:%s\\n" "$*"\nexit 5\n';
  const server = await startServer({
    [`/hive-${PLATFORM}`]: fresh,
    '/SHA256SUMS': `${sha256(fresh)}  hive-${PLATFORM}\n`,
  });
  t.after(() => stopServer(server));

  const result = await runLauncher(['version'], noNetworkEnv(cacheDir, { HIVE_CLI_BINARY_BASE: server.base }));
  assert.equal(result.code, 5, result.stderr);
  assert.match(result.stdout, /fresh:version/);
  assert.match(result.stderr, /缓存校验失败/);
});

test('日志与错误不泄漏 URL 查询串', async (t) => {
  const cacheDir = mkCache();
  const server = await startServer({});
  t.after(() => stopServer(server));

  const result = await runLauncher(['version'], noNetworkEnv(cacheDir, {
    HIVE_CLI_GITHUB_RELEASE_BASE: `${server.base}/gh`,
    HIVE_CLI_MIRRORS: `${server.base}/mirror?token=super-secret&sig=abc`,
  }));
  assert.equal(result.code, 2, result.stderr);
  assert.doesNotMatch(result.stderr, /super-secret/);
  assert.doesNotMatch(result.stderr, /sig=abc/);
  assert.match(result.stderr, /http:\/\/127\.0\.0\.1:\d+\/mirror/, '镜像源应脱敏展示');
});

test('唯一源校验失败（无后续源）→ 退出 2 且缓存目录无二进制/临时文件', async (t) => {
  const cacheDir = mkCache();
  const server = await startServer({
    [`/hive-${PLATFORM}`]: FAKE_SCRIPT,
    '/SHA256SUMS': `${'a'.repeat(64)}  hive-${PLATFORM}\n`,
  });
  t.after(() => stopServer(server));

  const result = await runLauncher(['version'], noNetworkEnv(cacheDir, { HIVE_CLI_BINARY_BASE: server.base }));
  assert.equal(result.code, 2, result.stderr);
  assert.match(result.stderr, /SHA256 校验失败/);
  assert.match(result.stderr, /手动下载/);
  const dir = path.dirname(expectedCachePath(cacheDir));
  assert.equal(fs.existsSync(expectedCachePath(cacheDir)), false);
  assert.deepEqual(fs.readdirSync(dir).filter((n) => n.startsWith('.download-')), []);
});

// ---------------------------------------------------------------------------
// 覆盖开关：本地二进制直跑 / 禁止下载
// ---------------------------------------------------------------------------

test('HIVE_CLI_BINARY 本地路径直跑（不下载、不查缓存）', async () => {
  if (!POSIX_ONLY) return;
  const dir = mkCache();
  const local = path.join(dir, 'local-hive');
  fs.writeFileSync(local, FAKE_SCRIPT, { mode: 0o755 });

  const result = await runLauncher(['whoami'], noNetworkEnv(path.join(dir, 'cache'), { HIVE_CLI_BINARY: local }));
  assert.equal(result.code, 7, result.stderr);
  assert.match(result.stdout, /fake-hive-args:whoami/);
  assert.equal(fs.existsSync(path.join(dir, 'cache')), false, '本地直跑不应创建缓存');
});

test('HIVE_CLI_BINARY 指向不存在文件 → 退出 2 并提示', async () => {
  const dir = mkCache();
  const result = await runLauncher(['version'], noNetworkEnv(path.join(dir, 'cache'), {
    HIVE_CLI_BINARY: path.join(dir, 'missing-hive'),
  }));
  assert.equal(result.code, 2);
  assert.match(result.stderr, /HIVE_CLI_BINARY 指向的文件不存在/);
});

test('HIVE_CLI_NO_DOWNLOAD=1 且无缓存 → 退出 2，错误含手动下载与本地二进制提示', async () => {
  const cacheDir = mkCache();
  const result = await runLauncher(['version'], noNetworkEnv(cacheDir, { HIVE_CLI_NO_DOWNLOAD: '1' }));
  assert.equal(result.code, 2);
  assert.match(result.stderr, /HIVE_CLI_NO_DOWNLOAD=1/);
  assert.match(result.stderr, /手动下载：http:\/\/127\.0\.0\.1:1\/blocked\/hive-/);
  assert.match(result.stderr, /HIVE_CLI_BINARY=/);
  assert.equal(fs.existsSync(expectedCachePath(cacheDir)), false);
});

test('默认 GitHub Release 基址用于手动下载提示（无覆盖时）', () => {
  const err = new launcher.NoDownloadAllowedError('darwin-arm64', {});
  assert.match(err.message, /手动下载：https:\/\/github\.com\/jixoai\/fde2e-hive\/releases\/download\/v\d+\.\d+\.\d+\/hive-darwin-arm64/);
});

test('显式 HIVE_CLI_BINARY_BASE 时手动下载提示指向该基址（内网不引向公网）', () => {
  const env = { HIVE_CLI_BINARY_BASE: 'https://intranet.example/hive-mirror' };
  const noDownload = new launcher.NoDownloadAllowedError('linux-arm64', env).message;
  assert.match(noDownload, /手动下载：https:\/\/intranet\.example\/hive-mirror\/hive-linux-arm64/);
  assert.doesNotMatch(noDownload, /github\.com/);

  const allFailed = new launcher.AllSourcesFailedError(
    'linux-arm64',
    [{ label: 'HIVE_CLI_BINARY_BASE', message: 'HTTP 503' }],
    env
  ).message;
  assert.match(allFailed, /1\. HIVE_CLI_BINARY_BASE：HTTP 503/);
  assert.match(allFailed, /手动下载：https:\/\/intranet\.example\/hive-mirror\/hive-linux-arm64/);
});

// ---------------------------------------------------------------------------
// 库层（不经进程）：ensureBinary 的原子性与清理
// ---------------------------------------------------------------------------

test('ensureBinary 失败后目录里无临时文件、无半成品二进制', async (t) => {
  const cacheDir = mkCache();
  const server = await startServer({ [`/hive-${PLATFORM}`]: { status: 500, body: 'boom' } });
  t.after(() => stopServer(server));

  await assert.rejects(
    launcher.ensureBinary({
      key: PLATFORM,
      env: {
        ...process.env,
        HIVE_CLI_CACHE_DIR: cacheDir,
        HIVE_CLI_BINARY_BASE: server.base,
        HIVE_CLI_GITHUB_RELEASE_BASE: 'http://127.0.0.1:1/blocked',
        HIVE_CLI_MIRRORS: '',
      },
      log: () => {},
    }),
    (err) => err.code === 'ALL_SOURCES_FAILED' && /手动下载/.test(err.message)
  );

  assert.equal(fs.existsSync(expectedCachePath(cacheDir)), false);
  assert.deepEqual(fs.readdirSync(path.dirname(expectedCachePath(cacheDir))).filter((n) => n.startsWith('.download-')), []);
});

test('ensureBinary 缓存命中返回 source=cache 且 downloaded=false', async () => {
  const cacheDir = mkCache();
  const binaryPath = expectedCachePath(cacheDir);
  fs.mkdirSync(path.dirname(binaryPath), { recursive: true });
  fs.writeFileSync(binaryPath, 'x', { mode: 0o755 });
  fs.writeFileSync(`${binaryPath}.sha256`, `${sha256('x')}\n`);

  const resolved = await launcher.ensureBinary({
    key: PLATFORM,
    env: { ...process.env, HIVE_CLI_CACHE_DIR: cacheDir, HIVE_CLI_GITHUB_RELEASE_BASE: 'http://127.0.0.1:1/blocked', HIVE_CLI_MIRRORS: '' },
    log: () => {},
  });
  assert.equal(resolved.downloaded, false);
  assert.equal(resolved.source, 'cache');
  assert.equal(resolved.hash, sha256('x'));
});

test('ensureBinary 对不支持平台直接抛错（不建目录、不联网）', async () => {
  const cacheDir = mkCache();
  await assert.rejects(
    launcher.ensureBinary({ key: 'freebsd-x64', env: { ...process.env, HIVE_CLI_CACHE_DIR: cacheDir }, log: () => {} }),
    { code: 'UNSUPPORTED_PLATFORM' }
  );
  assert.equal(fs.existsSync(cacheDir), true); // mkdtemp 自身建目录；断言没有子目录即可
  assert.deepEqual(fs.readdirSync(cacheDir), []);
});

after(() => {
  for (const dir of createdDirs) fs.rmSync(dir, { recursive: true, force: true });
});
