import { serve } from "@hono/node-server";
import { loadConfig } from "./config.ts";
import { createApp, createDeps } from "./http/app.ts";

const config = loadConfig();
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
