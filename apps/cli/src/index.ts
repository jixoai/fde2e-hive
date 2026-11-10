/**
 * hive CLI 入口（bin/hive → dist/index.js，或开发态直跑本文件）。
 *
 * 顶格副作用入口：runCli → process.exitCode（不用 process.exit，保证 stdout/stderr 落盘）。
 * EPIPE（下游管道提前关闭，如 `hive tunnels list | head -1`）静默退出 0。
 */
import { runCli } from "./lib/runtime/run.ts";

process.stdout.on("error", (err: NodeJS.ErrnoException) => {
  if (err.code === "EPIPE") process.exit(0);
});
process.stderr.on("error", () => {
  // stderr 关闭不致命
});

const exitCode = await runCli({
  argv: process.argv.slice(2),
  installSignalHandlers: true,
});
process.exitCode = exitCode;
