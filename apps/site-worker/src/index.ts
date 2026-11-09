import { serve } from "@hono/node-server";
import { configWarnings, loadConfig } from "./config.ts";
import { createPool } from "./db/pool.ts";
import { RouteStore } from "./domain/routes.ts";
import { createSiteWorkerApp } from "./http/app.ts";

const config = loadConfig();
for (const warning of configWarnings(config)) {
  console.warn(`[site-worker] 配置告警：${warning}`);
}
const pool = createPool(config.databaseUrl, { statementTimeoutMs: 30_000 });
const store = new RouteStore(pool, config.routeCacheTtlMs);
const app = createSiteWorkerApp({ config, store });

const server = serve({ fetch: app.fetch, port: config.port, hostname: config.host }, (info) => {
  console.log(`[site-worker] listening on http://${config.host}:${info.port}`);
  console.log(
    `[site-worker] cache TTL ${config.routeCacheTtlMs}ms；upstream timeout ${config.upstreamTimeoutMs}ms`,
  );
});

for (const signal of ["SIGINT", "SIGTERM"] as const) {
  process.on(signal, () => {
    console.log(`[site-worker] ${signal} → 关闭中`);
    server.close(() => {
      void pool.end().finally(() => process.exit(0));
    });
  });
}
