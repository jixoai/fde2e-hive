'use strict';

/**
 * hive CLI 启动器（npm 分发入口；change hive-cli-go P6 / issue #9）。
 *
 * npm 包 `fde2e-hive` 只承载 JS 启动器 + 按需下载器，不再打包六平台二进制：
 * 二进制与 `SHA256SUMS` 由 release workflow 挂到 GitHub Release `v<ver>`，
 * 首次运行时按平台从多通路下载、SHA256 校验通过后原子落
 * `~/.hive/bin/v<version>/<platform>/hive[.exe]`，之后直接 exec。
 *
 * 纪律：不打印令牌、不改环境；日志不含 URL 查询串；平台不支持时明确报错并给手动下载路径。
 */

const { spawn } = require('node:child_process');
const crypto = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { Readable } = require('node:stream');
const { pipeline } = require('node:stream/promises');

const pkg = require('../package.json');

const VERSION = pkg.version;
const REPO = 'jixoai/fde2e-hive';
const SUPPORTED_PLATFORMS = Object.freeze([
  'darwin-x64',
  'darwin-arm64',
  'linux-x64',
  'linux-arm64',
  'win32-x64',
  'win32-arm64',
]);
const DEFAULT_MIRRORS = Object.freeze(['https://gh-proxy.com/{url}', 'https://ghproxy.net/{url}']);
const CHECKSUMS_NAME = 'SHA256SUMS';
const SUMS_TIMEOUT_MS = 30_000;
const BINARY_TIMEOUT_MS = 10 * 60_000;
const MAX_SUMS_BYTES = 1024 * 1024;
const USER_AGENT = `fde2e-hive/${VERSION} (npm launcher)`;

class UnsupportedPlatformError extends Error {
  constructor(key, env = process.env) {
    super(
      `hive: 不支持的平台 ${key}。\n` +
        `支持的平台：${SUPPORTED_PLATFORMS.join(', ')}\n` +
        `手动下载：${joinUrl(manualDownloadBase(env), assetFileName(key))}\n` +
        `或直接指定本地二进制：HIVE_CLI_BINARY=/path/to/hive`
    );
    this.name = 'UnsupportedPlatformError';
    this.code = 'UNSUPPORTED_PLATFORM';
  }
}

class NoDownloadAllowedError extends Error {
  constructor(key, env) {
    super(
      `hive: 未找到 ${key} 的可用本地二进制，且已设置 HIVE_CLI_NO_DOWNLOAD=1（禁止下载）。\n` +
        `手动下载：${joinUrl(manualDownloadBase(env), assetFileName(key))}\n` +
        `校验清单：${joinUrl(manualDownloadBase(env), CHECKSUMS_NAME)}\n` +
        `或直接指定本地二进制：HIVE_CLI_BINARY=/path/to/hive\n` +
        `缓存位置：${cacheBinaryPath(key, env)}`
    );
    this.name = 'NoDownloadAllowedError';
    this.code = 'NO_DOWNLOAD';
  }
}

class AllSourcesFailedError extends Error {
  constructor(key, attempts, env) {
    const manualBase = manualDownloadBase(env);
    const detail = attempts
      .map((attempt, index) => `  ${index + 1}. ${attempt.label}：${attempt.message}`)
      .join('\n');
    super(
      `hive: 下载 ${key} 二进制失败（v${VERSION}，已尝试 ${attempts.length} 个下载源）。\n` +
        (detail ? `${detail}\n` : '') +
        `手动下载：${joinUrl(manualBase, assetFileName(key))}\n` +
        `校验清单：${joinUrl(manualBase, CHECKSUMS_NAME)}\n` +
        `下载后任选其一：\n` +
        `  HIVE_CLI_BINARY=/path/to/hive hive version\n` +
        `  把文件放到 ${cacheBinaryPath(key, env)}，并把期望 SHA256 写入 ${hashFilePath(cacheBinaryPath(key, env))}\n` +
        `也可指定其他下载源：HIVE_CLI_BINARY_BASE=<base> 或 HIVE_CLI_MIRRORS=<逗号分隔列表>\n` +
        `私有仓库（GitHub Release 资产匿名 404）：设置 HIVE_CLI_GITHUB_TOKEN / GITHUB_TOKEN / GH_TOKEN`
    );
    this.name = 'AllSourcesFailedError';
    this.code = 'ALL_SOURCES_FAILED';
    this.attempts = attempts;
  }
}

function normalizeArch(arch) {
  if (arch === 'amd64') return 'x64';
  if (arch === 'aarch64') return 'arm64';
  return arch;
}

/** 平台键，如 `darwin-arm64`（发布资产与缓存目录共用同一口径）。 */
function platformKey(platform = process.platform, arch = process.arch) {
  const osName = platform === 'windows' ? 'win32' : platform;
  return `${osName}-${normalizeArch(arch)}`;
}

function isSupportedPlatform(key) {
  return SUPPORTED_PLATFORMS.includes(key);
}

function assertSupportedPlatform(key, env = process.env) {
  if (!isSupportedPlatform(key)) throw new UnsupportedPlatformError(key, env);
  return key;
}

function isWindowsKey(key) {
  return key.startsWith('win32-');
}

/** 缓存里的可执行文件名（`hive` / `hive.exe`）。 */
function binaryFileName(key) {
  return isWindowsKey(key) ? 'hive.exe' : 'hive';
}

/** 发布资产名（`hive-<platform>[.exe]`）。 */
function assetFileName(key) {
  return `hive-${key}${isWindowsKey(key) ? '.exe' : ''}`;
}

function homeDir(env = process.env) {
  return env.HOME || env.USERPROFILE || os.homedir();
}

function expandHome(value, env = process.env) {
  if (!value) return value;
  if (value === '~') return homeDir(env);
  if (value.startsWith('~/') || value.startsWith('~\\')) {
    return path.join(homeDir(env), value.slice(2));
  }
  return value;
}

function cacheRoot(env = process.env) {
  const custom = env.HIVE_CLI_CACHE_DIR && env.HIVE_CLI_CACHE_DIR.trim();
  return expandHome(custom || path.join(homeDir(env), '.hive', 'bin'), env);
}

function cacheDir(key, env = process.env) {
  return path.join(cacheRoot(env), `v${VERSION}`, key);
}

function cacheBinaryPath(key, env = process.env) {
  return path.join(cacheDir(key, env), binaryFileName(key));
}

function hashFilePath(binaryPath) {
  return `${binaryPath}.sha256`;
}

function trimTrailingSlashes(value) {
  return value.replace(/\/+$/, '');
}

function joinUrl(base, name) {
  return `${trimTrailingSlashes(base)}/${name}`;
}

function githubReleaseBase(env = process.env) {
  const override = env.HIVE_CLI_GITHUB_RELEASE_BASE && env.HIVE_CLI_GITHUB_RELEASE_BASE.trim();
  if (override) return trimTrailingSlashes(expandHome(override, env));
  return `https://github.com/${REPO}/releases/download/v${VERSION}`;
}

/**
 * 报错里的「手动下载」基址：显式 HIVE_CLI_BINARY_BASE（企业内网/离线）优先，
 * 否则 GitHub Release。避免在内网场景把人引到不可达的公网地址。
 */
function manualDownloadBase(env = process.env) {
  const explicit = env.HIVE_CLI_BINARY_BASE && env.HIVE_CLI_BINARY_BASE.trim();
  if (explicit) return trimTrailingSlashes(expandHome(explicit, env));
  return githubReleaseBase(env);
}

/** 日志/错误里只保留 origin+pathname，绝不带查询串（可能含临时签名/凭据）。 */
function sanitizeUrl(raw) {
  try {
    const url = new URL(raw);
    return `${url.origin}${url.pathname}`;
  } catch {
    return String(raw).split(/[?#]/)[0];
  }
}

function mirrorList(env = process.env) {
  if (env.HIVE_CLI_MIRRORS === undefined) return [...DEFAULT_MIRRORS];
  return env.HIVE_CLI_MIRRORS.split(',')
    .map((item) => item.trim())
    .filter(Boolean);
}

/** 把镜像模板展开成资产 URL；含 `{url}` 时替换为完整 GitHub 资产直链，否则当基址拼接。 */
function expandMirror(template, directUrl, asset) {
  if (template.includes('{url}')) return template.split('{url}').join(directUrl);
  const hashIndex = template.indexOf('#');
  const withoutHash = hashIndex === -1 ? template : template.slice(0, hashIndex);
  const hash = hashIndex === -1 ? '' : template.slice(hashIndex);
  const queryIndex = withoutHash.indexOf('?');
  const pathPart = trimTrailingSlashes(queryIndex === -1 ? withoutHash : withoutHash.slice(0, queryIndex));
  const query = queryIndex === -1 ? '' : withoutHash.slice(queryIndex);
  // 资产名插在路径末尾；基址若带查询串（自建镜像常用 ?token=…），查询串留在资产名之后。
  return `${pathPart}/${asset}${query}${hash}`;
}

/**
 * 下载源顺序：HIVE_CLI_BINARY_BASE（显式）→ GitHub Releases 直链 → HIVE_CLI_MIRRORS。
 * 每个源都同时提供 `hive-<platform>[.exe]` 与 `SHA256SUMS`。
 */
function downloadSources(key, env = process.env) {
  if (!isSupportedPlatform(key)) throw new UnsupportedPlatformError(key, env);
  const asset = assetFileName(key);
  const sources = [];

  const explicitBase = env.HIVE_CLI_BINARY_BASE && env.HIVE_CLI_BINARY_BASE.trim();
  if (explicitBase) {
    const base = trimTrailingSlashes(expandHome(explicitBase, env));
    sources.push({
      label: 'HIVE_CLI_BINARY_BASE',
      binaryUrl: joinUrl(base, asset),
      checksumsUrl: joinUrl(base, CHECKSUMS_NAME),
    });
  }

  const ghBase = githubReleaseBase(env);
  const ghBinaryUrl = joinUrl(ghBase, asset);
  const ghChecksumsUrl = joinUrl(ghBase, CHECKSUMS_NAME);
  sources.push({
    label: 'GitHub Release',
    binaryUrl: ghBinaryUrl,
    checksumsUrl: ghChecksumsUrl,
  });

  for (const template of mirrorList(env)) {
    if (!template) continue;
    const expanded = expandMirror(template, ghBinaryUrl, asset);
    sources.push({
      label: `镜像 ${sanitizeUrl(expanded)}`,
      binaryUrl: expanded,
      checksumsUrl: expandMirror(template, ghChecksumsUrl, CHECKSUMS_NAME),
    });
  }

  return sources;
}

/** sha256sum 格式：`<hex>  [*]<name>`；按 basename 匹配平台资产名。 */
function parseChecksums(text, asset) {
  for (const rawLine of text.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith('#')) continue;
    const match = line.match(/^([0-9a-fA-F]{64})\s+(\*?)([^\s]+)$/);
    if (!match) continue;
    const name = match[3].split(/[\\/]/).pop();
    if (name === asset) return match[1].toLowerCase();
  }
  return null;
}

function sha256File(filePath) {
  return new Promise((resolve, reject) => {
    const hash = crypto.createHash('sha256');
    const stream = fs.createReadStream(filePath);
    stream.on('error', reject);
    stream.on('data', (chunk) => hash.update(chunk));
    stream.on('end', () => resolve(hash.digest('hex')));
  });
}

function readHashFile(filePath) {
  try {
    const value = fs.readFileSync(filePath, 'utf8').trim().split(/\s+/)[0];
    return value && /^[0-9a-fA-F]{64}$/.test(value) ? value.toLowerCase() : null;
  } catch {
    return null;
  }
}

/**
 * 原子替换：POSIX 直接 rename。Windows 上 Node 的 rename 通常能覆盖，但目标被占用
 * （同机另一个 hive 正在运行）会 EBUSY/EPERM——退回「移除再 rename」并短暂重试；
 * 下载内容已校验通过，最坏情况只是下次重新下载。
 */
function replaceFile(source, destination) {
  if (process.platform !== 'win32') {
    fs.renameSync(source, destination);
    return;
  }
  let lastError = null;
  try {
    fs.renameSync(source, destination);
    return;
  } catch (err) {
    if (!['EPERM', 'EBUSY', 'EACCES', 'EEXIST'].includes(err && err.code)) throw err;
    lastError = err;
  }
  for (let attempt = 0; attempt < 4; attempt += 1) {
    try {
      fs.rmSync(destination, { force: true });
      fs.renameSync(source, destination);
      return;
    } catch (err) {
      lastError = err;
      Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 50 * (attempt + 1));
    }
  }
  throw lastError;
}

/** chmod 尽力而为：某些挂载点（FAT/网络盘）不支持权限位，exec 失败会在启动时报出来。 */
function chmodBestEffort(filePath) {
  try {
    fs.chmodSync(filePath, 0o755);
  } catch {
    /* 权限位不可写时忽略；POSIX 上 exec 本身会给出 EACCES。 */
  }
}

function writeHashFileAtomically(hashPath, hash) {
  const tmp = `${hashPath}.tmp-${process.pid}-${crypto.randomBytes(6).toString('hex')}`;
  try {
    fs.writeFileSync(tmp, `${hash}\n`, { mode: 0o644 });
    replaceFile(tmp, hashPath);
  } catch (err) {
    fs.rmSync(tmp, { force: true });
    throw err;
  }
}

/**
 * 仅在 GitHub 官方主机上附带凭据（私有仓库的 Release 资产需要 token）。
 * 镜像/自建基址一律不发 Authorization，避免把用户 token 泄露给第三方代理。
 * 返回 null 表示匿名请求。
 */
function authorizationFor(rawUrl, env = process.env) {
  const token = env.HIVE_CLI_GITHUB_TOKEN || env.GITHUB_TOKEN || env.GH_TOKEN;
  if (!token || !token.trim()) return null;
  let host = null;
  try {
    host = new URL(rawUrl).hostname.toLowerCase();
  } catch {
    return null;
  }
  if (host === 'github.com' || host === 'api.github.com') return `Bearer ${token.trim()}`;
  return null;
}

async function fetchWithTimeout(url, timeoutMs, env = process.env) {
  const signal = typeof AbortSignal.timeout === 'function' ? AbortSignal.timeout(timeoutMs) : undefined;
  const headers = { 'user-agent': USER_AGENT };
  const authorization = authorizationFor(url, env);
  if (authorization) headers.authorization = authorization;
  const response = await fetch(url, {
    headers,
    redirect: 'follow',
    signal,
  });
  if (!response.ok) throw new Error(`HTTP ${response.status}：${sanitizeUrl(url)}`);
  return response;
}

async function fetchText(url, timeoutMs, env = process.env) {
  const response = await fetchWithTimeout(url, timeoutMs, env);
  const declared = Number(response.headers.get('content-length'));
  if (Number.isFinite(declared) && declared > MAX_SUMS_BYTES) {
    throw new Error(`SHA256SUMS 响应过大：${sanitizeUrl(url)}`);
  }
  const text = await response.text();
  if (text.length > MAX_SUMS_BYTES) {
    throw new Error(`SHA256SUMS 响应过大：${sanitizeUrl(url)}`);
  }
  return text;
}

async function fetchToFile(url, destination, timeoutMs, env = process.env) {
  const response = await fetchWithTimeout(url, timeoutMs, env);
  if (!response.body) throw new Error(`空响应：${sanitizeUrl(url)}`);
  await pipeline(Readable.fromWeb(response.body), fs.createWriteStream(destination, { mode: 0o600 }));
}

/**
 * 单源下载：先取 SHA256SUMS 找到期望值，再下载二进制并校验。
 * 校验失败会移除临时文件（绝不落盘到缓存路径）。
 */
async function downloadFromSource(source, key, tempPath, env = process.env) {
  const asset = assetFileName(key);
  const checksums = await fetchText(source.checksumsUrl, SUMS_TIMEOUT_MS, env);
  const expected = parseChecksums(checksums, asset);
  if (!expected) {
    throw new Error(`SHA256SUMS 中缺少 ${asset}：${sanitizeUrl(source.checksumsUrl)}`);
  }

  await fetchToFile(source.binaryUrl, tempPath, BINARY_TIMEOUT_MS, env);
  const actual = await sha256File(tempPath);
  if (actual !== expected) {
    fs.rmSync(tempPath, { force: true });
    throw new Error(`SHA256 校验失败（期望 ${expected}，实际 ${actual}）：${sanitizeUrl(source.binaryUrl)}`);
  }
  return actual;
}

function makeTempPath(dir) {
  return path.join(dir, `.download-${process.pid}-${Date.now()}-${crypto.randomBytes(6).toString('hex')}.tmp`);
}

function defaultLog(message) {
  process.stderr.write(`${message}\n`);
}

/**
 * 确保缓存里有可用的二进制。
 * 缓存命中：二进制与同目录 `.sha256` 一致 → 直接返回；否则重新下载并原子替换。
 */
async function ensureBinary({ key = platformKey(), env = process.env, log = defaultLog } = {}) {
  assertSupportedPlatform(key, env);

  const dir = cacheDir(key, env);
  const binaryPath = cacheBinaryPath(key, env);
  const hashPath = hashFilePath(binaryPath);
  const asset = assetFileName(key);

  if (fs.existsSync(binaryPath) && fs.existsSync(hashPath)) {
    const stored = readHashFile(hashPath);
    if (stored) {
      const actual = await sha256File(binaryPath);
      if (actual === stored) {
        if (!isWindowsKey(key)) chmodBestEffort(binaryPath);
        return { path: binaryPath, source: 'cache', hash: stored, downloaded: false };
      }
    }
    log(`hive: 缓存校验失败（${binaryPath}），重新下载 v${VERSION} …`);
  }

  if (env.HIVE_CLI_NO_DOWNLOAD === '1') throw new NoDownloadAllowedError(key, env);

  fs.mkdirSync(dir, { recursive: true, mode: 0o755 });
  const sources = downloadSources(key, env);
  const attempts = [];

  log(`hive: 首次运行，正在下载 ${key} 二进制（v${VERSION}）…`);
  for (let index = 0; index < sources.length; index += 1) {
    const source = sources[index];
    const tempPath = makeTempPath(dir);
    try {
      const hash = await downloadFromSource(source, key, tempPath, env);
      if (!isWindowsKey(key)) chmodBestEffort(tempPath);
      replaceFile(tempPath, binaryPath);
      writeHashFileAtomically(hashPath, hash);
      log(`hive: 已下载并校验 ${asset}（${source.label}）→ ${binaryPath}`);
      return { path: binaryPath, source: source.label, hash, downloaded: true };
    } catch (err) {
      fs.rmSync(tempPath, { force: true });
      const message = err && err.message ? err.message : String(err);
      attempts.push({ label: source.label, message });
      if (index + 1 < sources.length) {
        log(`hive: 下载源 ${index + 1}/${sources.length} 不可用（${source.label}）：${message}；回退下一个 …`);
      }
    }
  }

  throw new AllSourcesFailedError(key, attempts, env);
}

function runBinary(binaryPath, args, env = process.env) {
  const child = spawn(binaryPath, args, { stdio: 'inherit', env });
  child.on('error', (err) => {
    process.stderr.write(`hive: 启动失败：${err.message}\n`);
    process.exit(1);
  });
  child.on('exit', (code, signal) => {
    if (signal) {
      // 还原被信号终止的语义（130 = SIGINT，143 = SIGTERM）。
      process.kill(process.pid, signal);
      return;
    }
    process.exit(code === null ? 1 : code);
  });
}

function resolveLocalBinary(env) {
  const configured = env.HIVE_CLI_BINARY && env.HIVE_CLI_BINARY.trim();
  if (!configured) return null;
  const binaryPath = path.resolve(expandHome(configured, env));
  let stat = null;
  try {
    stat = fs.statSync(binaryPath);
  } catch {
    stat = null;
  }
  if (!stat || !stat.isFile()) {
    process.stderr.write(
      `hive: HIVE_CLI_BINARY 指向的文件不存在：${binaryPath}\n` + '请使用绝对路径，或取消该变量让启动器按需下载。\n'
    );
    process.exit(2);
  }
  return binaryPath;
}

/**
 * 完整入口：本地直跑（HIVE_CLI_BINARY）→ 平台门 → 缓存/下载 → exec。
 * 该函数会 `process.exit`；测试走导出的内部函数或子进程。
 */
async function main(args = process.argv.slice(2), env = process.env) {
  const localBinary = resolveLocalBinary(env);
  if (localBinary) {
    runBinary(localBinary, args, env);
    return;
  }

  const key = platformKey();
  try {
    assertSupportedPlatform(key);
  } catch (err) {
    process.stderr.write(`${err.message}\n`);
    process.exit(2);
  }

  try {
    const resolved = await ensureBinary({ key, env });
    runBinary(resolved.path, args, env);
  } catch (err) {
    process.stderr.write(`${err && err.message ? err.message : String(err)}\n`);
    process.exit(2);
  }
}

module.exports = {
  VERSION,
  REPO,
  SUPPORTED_PLATFORMS,
  CHECKSUMS_NAME,
  UnsupportedPlatformError,
  NoDownloadAllowedError,
  AllSourcesFailedError,
  normalizeArch,
  platformKey,
  isSupportedPlatform,
  assertSupportedPlatform,
  binaryFileName,
  assetFileName,
  cacheRoot,
  cacheDir,
  cacheBinaryPath,
  hashFilePath,
  githubReleaseBase,
  manualDownloadBase,
  authorizationFor,
  sanitizeUrl,
  mirrorList,
  expandMirror,
  parseChecksums,
  sha256File,
  readHashFile,
  downloadSources,
  downloadFromSource,
  ensureBinary,
  runBinary,
  main,
};
