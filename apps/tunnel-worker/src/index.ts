import { serve } from "@hono/node-server";
import { configWarnings, loadConfig } from "./config.ts";
import { createPool } from "./db/pool.ts";
import { reapExpiredChannels } from "./domain/channels.ts";
import { createSiteWorkerClient } from "./domain/siteWorker.ts";
import { createTunnelWorkerApp, type TunnelWorkerDeps } from "./http/app.ts";

const config = loadConfig();
for (const warning of configWarnings(config)) {
  console.warn(`[tunnel-worker] 配置告警：${warning}`);
}

const pool = createPool(config.databaseUrl, { statementTimeoutMs: 30_000 });
const siteWorker = createSiteWorkerClient(config);
const deps: TunnelWorkerDeps = { config, pool, siteWorker };
const app = createTunnelWorkerApp(deps);

const server = serve({ fetch: app.fetch, port: config.port, hostname: config.host }, (info) => {
  console.log(`[tunnel-worker] listening on http://${config.host}:${info.port}`);
  console.log(
    `[tunnel-worker] site.worker ${config.siteWorkerUrl}；frps vhost ${config.frpsVhostUrl}；` +
      `配额 active=${config.maxActiveChannels}/daily=${config.dailyCreateLimit}`,
  );
});

// 过期回收：启动一次 + 周期扫描（0=只手动/list 触发）
async function reap(): Promise<void> {
  try {
    const expired = await reapExpiredChannels(deps);
    if (expired > 0) console.log(`[tunnel-worker] 已回收过期通道 ${expired} 条`);
  } catch (err) {
    console.error("[tunnel-worker] 过期回收失败：", err);
  }
}
void reap();
const reaper = config.reapIntervalMs > 0 ? setInterval(() => void reap(), config.reapIntervalMs) : null;
reaper?.unref();

for (const signal of ["SIGINT", "SIGTERM"] as const) {
  process.on(signal, () => {
    console.log(`[tunnel-worker] ${signal} → 关闭中`);
    if (reaper) clearInterval(reaper);
    server.close(() => {
      void pool.end().finally(() => process.exit(0));
    });
  });
}
