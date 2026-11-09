import { Hono } from "hono";
import type { Pool } from "pg";
import type { TunnelWorkerConfig } from "../config.ts";
import type { SiteWorkerClient } from "../domain/siteWorker.ts";
import { createChannelsAdminApp } from "./routes/channels.ts";
import { createFrpsPluginApp } from "./routes/frpsPlugin.ts";
import { errorResponse } from "./serviceAuth.ts";

export type TunnelWorkerDeps = {
  config: TunnelWorkerConfig;
  pool: Pool;
  siteWorker: SiteWorkerClient;
};

export function createTunnelWorkerApp(deps: TunnelWorkerDeps): Hono {
  const app = new Hono();

  app.onError((err, c) => {
    console.error("[tunnel-worker] 未处理异常：", err);
    return errorResponse(c, 500, "E_INTERNAL", "服务器内部错误");
  });

  app.notFound((c) => errorResponse(c, 404, "E_NOT_FOUND", "接口不存在"));

  app.get("/healthz", async (c) => {
    try {
      await deps.pool.query("SELECT 1");
      return c.json({ ok: true });
    } catch (err) {
      console.error("[tunnel-worker] 健康检查失败：", err);
      return c.json({ ok: false }, 503);
    }
  });

  // hive 服务令牌 API（service-auth）
  app.route("/api/channels", createChannelsAdminApp(deps));
  // frps server plugin（路径秘密段可选；只由 frps 调用）
  app.route("/frps/plugin", createFrpsPluginApp(deps));

  return app;
}
