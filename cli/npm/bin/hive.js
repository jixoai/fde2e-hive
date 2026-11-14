#!/usr/bin/env node
/**
 * hive CLI launcher（npm 分发入口；change hive-cli-go P6）。
 *
 * npm 包 `fde2e-hive` 只承载**启动器**：真实二进制按平台放在同包
 * `binaries/<os>-<arch>/hive[.exe]`，本脚本选对平台并 exec 之（stdio 直通、
 * 退出码原样透传）。这样一次 `npm i -g fde2e-hive` 即可，不需要 6 个平台子包
 * （npm 聚合仓/optionalDependencies 的 6 份 trusted publisher 配置）。
 *
 * 纪律：不打印令牌、不改环境；平台不支持时明确报错并给手动下载路径。
 */
'use strict';

const { spawn } = require('node:child_process');
const { existsSync } = require('node:fs');
const { join } = require('node:path');

const SUPPORTED = new Set(['darwin-x64', 'darwin-arm64', 'linux-x64', 'linux-arm64', 'win32-x64', 'win32-arm64']);

function platformKey() {
  const arch = process.arch === 'arm64' ? 'arm64' : process.arch === 'x64' ? 'x64' : process.arch;
  return `${process.platform}-${arch}`;
}

function main() {
  const key = platformKey();
  if (!SUPPORTED.has(key)) {
    console.error(
      `hive: 不支持的平台 ${key}。\n` +
        `支持的平台：${[...SUPPORTED].join(', ')}\n` +
        '手动下载：https://www.fde2e.com/downloads（或 GitHub Releases 的 hive-v<ver>）'
    );
    process.exit(2);
  }
  const exe = process.platform === 'win32' ? 'hive.exe' : 'hive';
  const binary = join(__dirname, '..', 'binaries', key, exe);
  if (!existsSync(binary)) {
    console.error(
      `hive: 安装包内缺少 ${key} 二进制（${binary}）。\n` +
        '这通常是包发布异常——请重装（npm i -g fde2e-hive）或改用官方安装包。'
    );
    process.exit(2);
  }
  const child = spawn(binary, process.argv.slice(2), { stdio: 'inherit' });
  child.on('error', (err) => {
    console.error(`hive: 启动失败：${err.message}`);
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

main();
