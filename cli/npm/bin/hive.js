#!/usr/bin/env node
/**
 * hive CLI launcher（npm 分发入口；change hive-cli-go P6 / issue #9）。
 *
 * npm 包 `fde2e-hive` 只承载启动器 + 按需下载器：本文件是薄入口，逻辑全在
 * `lib/launcher.js`（平台探测 → 缓存命中 → 多通路下载 + SHA256 校验 → exec）。
 * 二进制与 `SHA256SUMS` 由 release workflow 挂到 GitHub Release `v<ver>`。
 *
 * 纪律：不打印令牌、不改环境；平台不支持时明确报错并给手动下载路径。
 */
'use strict';

const { main } = require('../lib/launcher.js');

main().catch((err) => {
  process.stderr.write(`hive: 启动器异常：${err && err.stack ? err.stack : String(err)}\n`);
  process.exit(1);
});
