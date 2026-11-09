import { serve } from "@hono/node-server";
import { configWarnings, loadConfig } from "./config.ts";
import { createApp, createDeps } from "./http/app.ts";

const config = loadConfig();
// 启动配置告警（复核 N5）：夹逼/回退与 TRUST_PROXY 部署前提必须显式可见，禁止静默降级
for (const warning of configWarnings()) {
  console.warn(`[api] 配置告警：${warning}`);
}
const deps = createDeps(config);
const app = createApp(deps);

const server = serve({ fetch: app.fetch, port: config.port, hostname: config.host }, (info) => {
  console.log(`[api] listening on http://${config.host}:${info.port}`);
});

for (const signal of ["SIGINT", "SIGTERM"] as const) {
  process.on(signal, () => {
    console.log(`[api] ${signal} → 关闭中`);
    server.close(() => {
      void Promise.allSettled([deps.pool.end(), deps.invitePool.end()]).finally(() =>
        process.exit(0),
      );
    });
  });
}
