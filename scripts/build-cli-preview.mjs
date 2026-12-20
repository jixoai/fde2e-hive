// Run at the checked-out PR root. Only the temporary package bundles binaries;
// the normal cli/npm launcher continues to download tagged release assets.
import { execFileSync } from 'node:child_process';
import { appendFileSync, copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { join, relative, resolve } from 'node:path';

const require = createRequire(resolve('cli/npm/package.json'));
const { SUPPORTED_PLATFORMS, assetFileName } = require('./lib/launcher.js');
const { name, bin, repository, license, engines, os, cpu } = require('./package.json');
const sha = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim();
if (sha !== process.argv[2] || !/^[0-9a-f]{40}$/.test(sha) || name !== 'fde2e-hive') {
  throw new Error('Expected the selected PR commit and fde2e-hive package');
}
const version = `0.0.0-preview-${sha.slice(0, 12)}`;
const commitTime = execFileSync('git', ['show', '-s', '--format=%ct', 'HEAD'], { encoding: 'utf8' });
const date = new Date(Number(commitTime) * 1000).toISOString();
const info = 'github.com/jixoai/fde2e-hive/cli/internal/buildinfo';
const dir = mkdtempSync(join(tmpdir(), 'hive-preview-'));
const pkg = join(dir, 'package');
try {
  mkdirSync(join(pkg, 'bin'), { recursive: true });
  mkdirSync(join(pkg, 'lib'));
  copyFileSync('cli/npm/LICENSE', join(pkg, 'LICENSE'));
  copyFileSync('cli/npm/lib/launcher.js', join(pkg, 'lib/launcher.js'));
  writeFileSync(join(pkg, 'package.json'), JSON.stringify({ name, version, bin, repository, license, engines, os, cpu }));
  writeFileSync(join(pkg, 'bin/hive.js'), `#!/usr/bin/env node
const { platformKey, assertSupportedPlatform, assetFileName, runBinary } = require('../lib/launcher.js');
const key = platformKey();
assertSupportedPlatform(key);
runBinary(require('node:path').join(__dirname, assetFileName(key)), process.argv.slice(2));
`, { mode: 0o755 });

  for (const key of SUPPORTED_PLATFORMS) {
    const [platform, arch] = key.split('-');
    console.log(`Building ${key} at ${sha}`);
    execFileSync('go', ['build', '-trimpath', '-buildvcs=false', '-ldflags',
      `-s -w -X ${info}.Version=${version} -X ${info}.Commit=${sha} -X ${info}.BuildDate=${date}`,
      '-o', join(pkg, 'bin', assetFileName(key)), '.'], {
      cwd: 'cli', stdio: 'inherit',
      env: { ...process.env, CGO_ENABLED: '0', GOOS: platform === 'win32' ? 'windows' : platform, GOARCH: arch === 'x64' ? 'amd64' : arch },
    });
  }

  // Install the very tarball that will be published, with no lifecycle scripts.
  mkdirSync('dist', { recursive: true });
  const dest = mkdtempSync(resolve('dist/cli-preview-'));
  const [pack] = JSON.parse(execFileSync('npm', ['pack', '--ignore-scripts', '--json', '--pack-destination', dest], { cwd: pkg }));
  const files = pack.files.map(file => file.path);
  if (SUPPORTED_PLATFORMS.length !== 6 || !SUPPORTED_PLATFORMS.every(key => files.includes(`bin/${assetFileName(key)}`))) {
    throw new Error('Preview is missing platform binaries');
  }
  const tarball = join(dest, pack.filename);
  const smoke = join(dir, 'smoke');
  mkdirSync(smoke);
  execFileSync('npm', ['install', '--offline', '--ignore-scripts', '--no-audit', '--no-fund', '--prefix', smoke, tarball], { stdio: 'inherit' });
  const installed = join(smoke, 'node_modules/.bin/hive');
  const actual = JSON.parse(execFileSync(installed, ['version', '-o', 'json'], {
    env: { ...process.env, HIVE_CLI_BINARY: join(dir, 'must-not-use-release') },
  }));
  if (actual.version !== version || actual.commit !== sha) throw new Error('Installed CLI does not match the PR');
  console.log(`Verified ${name}@${version}: ${tarball} (${pack.size} bytes)`);
  if (process.env.GITHUB_OUTPUT) {
    appendFileSync(process.env.GITHUB_OUTPUT, `tarball=./${relative(process.cwd(), tarball)}\n`);
  }
} finally {
  rmSync(dir, { recursive: true, force: true });
}
