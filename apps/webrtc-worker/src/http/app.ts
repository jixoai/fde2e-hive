import { Hono } from "hono";
import type { AppDeps } from "./deps.ts";
import { ApiError, ErrorCodes, errorResponse } from "./errors.ts";
import { checkDb, isTransientDbErrorDeep } from "./helpers.ts";
import { QuotaError } from "../domain/quotas.ts";
import { createAdminRoutes } from "./routes/admin.ts";
import { createCredentialRoutes } from "./routes/credentials.ts";
import { createIceRoutes } from "./routes/ice.ts";
import type { WorkerEnv } from "./serviceAuth.ts";

/**
 * 应用装配：CORS/安全头 → 路由（凭证 / ICE / 健康 / 管理）。
 * 认证在路由内（服务令牌；/v1/ice 匿名仅 STUN）。
 */
export function createApp(deps: AppDeps): Hono<WorkerEnv> {
  const app = new Hono<WorkerEnv>();

  app.use("*", async (c, next) => {
    c.header("Access-Control-Allow-Origin", "*");
    c.header("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, OPTIONS");
    c.header(
      "Access-Control-Allow-Headers",
      "Content-Type, X-FDE2E-Service, X-FDE2E-Timestamp, X-FDE2E-Nonce, X-FDE2E-Signature",
    );
    c.header("X-Content-Type-Options", "nosniff");
    if (c.req.method === "OPTIONS") return c.body(null, 204);
    await next();
  });

  app.use("*", async (c, next) => {
    if (process.env.NODE_ENV === "test") {
      await next();
      return;
    }
    const startedAt = performance.now();
    await next();
    const elapsedMs = Math.round(performance.now() - startedAt);
    const service = (c.get("service") as string | undefined) ?? "-";
    // 只记方法/路径（不含 query）/状态/耗时/service——绝不记 body、签名或密钥
    console.log(
      `[webrtc-worker] ${c.req.method} ${c.req.path} -> ${c.res.status} ${elapsedMs}ms service=${service}`,
    );
  });

  app.onError((err, c) => {
    if (err instanceof QuotaError) {
      if (err.retryAfterSec > 0) c.header("Retry-After", String(err.retryAfterSec));
      return errorResponse(c, err.status, err.code, err.message);
    }
    if (err instanceof ApiError) {
      if (err.status === 503) c.header("Retry-After", "5");
      return errorResponse(c, err.status, err.code, err.message, err.extra);
    }
    if (isTransientDbErrorDeep(err)) {
      console.error("[webrtc-worker] 数据库暂不可用（连接池/瞬态故障）：", err);
      c.header("Retry-After", "5");
      return errorResponse(c, 503, ErrorCodes.E_UNAVAILABLE, "服务繁忙，请稍后重试");
    }
    console.error("[webrtc-worker] 未处理异常：", err);
    return errorResponse(c, 500, ErrorCodes.E_INTERNAL, "服务器内部错误");
  });

  app.notFound((c) => errorResponse(c, 404, ErrorCodes.E_NOT_FOUND, "接口不存在"));

  app.get("/healthz", async (c) => {
    const [dbOk, coturn] = await Promise.all([
      checkDb(deps.pool, Math.min(2_000, deps.config.probeTimeoutMs)),
      deps.probe(deps.config.probeHost, deps.config.probePort, deps.config.probeTimeoutMs),
    ]);
    const ok = dbOk && coturn.reachable;
    return c.json({ ok, db: dbOk ? "ok" : "error", coturn }, ok ? 200 : 503);
  });

  app.route("/v1", createCredentialRoutes(deps));
  app.route("/v1", createIceRoutes(deps));
  app.route("/v1/admin", createAdminRoutes(deps));

  return app;
}
