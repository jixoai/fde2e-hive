import { serve } from "@hono/node-server";
import { configWarnings, loadConfig } from "./config.ts";
import { createPool } from "./db/pool.ts";
import { createApp } from "./http/app.ts";
import { createDeps } from "./http/deps.ts";

const config = loadConfig();
for (const warning of configWarnings()) {
  console.warn(`[webrtc-worker] 配置告警：${warning}`);
}

const pool = createPool(config.databaseUrl, { max: config.dbPoolMax });
const deps = createDeps(config, pool);
const app = createApp(deps);

const server = serve({ fetch: app.fetch, port: config.port, hostname: config.host }, (info) => {
  console.log(`[webrtc-worker] listening on http://${config.host}:${info.port}`);
});

for (const signal of ["SIGINT", "SIGTERM"] as const) {
  process.on(signal, () => {
    console.log(`[webrtc-worker] ${signal} → 关闭中`);
    server.close(() => {
      void pool.end().finally(() => process.exit(0));
    });
  });
}
