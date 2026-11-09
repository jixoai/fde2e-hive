import { Hono } from "hono";
import type { Pool } from "pg";
import { createAuth } from "../auth/index.ts";
import { createPool } from "../db/pool.ts";
import type { AppConfig } from "../config.ts";
import type { AppDeps } from "./deps.ts";
import { ApiError, ErrorCodes, errorResponse } from "./errors.ts";
import { originCheck, type AppEnv } from "./middleware.ts";
import { SlidingWindowLimiter } from "./rateLimit.ts";
import { createAdminRoutes } from "./routes/admin.ts";
import { createAuthRoutes } from "./routes/auth.ts";

/** 应用装配：中间件次序 Origin 校验 → （各路由内）限流 → 会话 → 强改密门（design §T2.2） */
export function createApp(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();

  app.onError((err, c) => {
    if (err instanceof ApiError) {
      return errorResponse(c, err.status, err.code, err.message, err.extra);
    }
    console.error("[api] 未处理异常：", err);
    return errorResponse(c, 500, ErrorCodes.E_INTERNAL, "服务器内部错误");
  });

  app.notFound((c) => errorResponse(c, 404, ErrorCodes.E_NOT_FOUND, "接口不存在"));

  app.get("/healthz", (c) => c.json({ ok: true }));

  // 所有 /api/* 走 Origin/Referer 校验（非 GET）；引擎原生端点一律不挂载 → 404
  app.use("/api/*", originCheck(deps.config));
  app.route("/api/auth", createAuthRoutes(deps));
  app.route("/api/admin", createAdminRoutes(deps));

  return app;
}

export function createDeps(config: AppConfig, existingPool?: Pool): AppDeps {
  const pool = existingPool ?? createPool(config.databaseUrl);
  return {
    config,
    pool,
    auth: createAuth(config, pool),
    limiter: new SlidingWindowLimiter(),
  };
}
