import { Hono } from "hono";
import type { Pool } from "pg";
import { createAuth } from "../auth/index.ts";
import { createPool, DEFAULT_STATEMENT_TIMEOUT_MS } from "../db/pool.ts";
import type { AppConfig } from "../config.ts";
import { createSiteWorkerClient, type SiteWorkerClient } from "../domain/siteWorker.ts";
import { createTunnelWorkerClient, type TunnelWorkerClient } from "../domain/tunnelWorker.ts";
import type { AppDeps } from "./deps.ts";
import { ApiError, ErrorCodes, errorResponse } from "./errors.ts";
import { isTransientDbErrorDeep } from "./helpers.ts";
import { originCheck, type AppEnv } from "./middleware.ts";
import { SlidingWindowLimiter } from "./rateLimit.ts";
import { Semaphore } from "./semaphore.ts";
import { createAccountsRoutes } from "./routes/accounts.ts";
import { createAdminRoutes } from "./routes/admin.ts";
import { createAuthRoutes } from "./routes/auth.ts";
import { createDomainRoutes } from "./routes/domains.ts";
import { createTunnelRoutes } from "./routes/tunnels.ts";

/** 应用装配：中间件次序 Origin 校验 → （各路由内）限流 → 会话 → 强改密门（design §T2.2） */
export function createApp(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();

  app.onError((err, c) => {
    if (err instanceof ApiError) {
      // 统一退避语义（复核 N1）：所有 503 E_UNAVAILABLE 都带 Retry-After——无论来自
      // 本层瞬态判定还是路由映射（mapRegistrationError 等）。
      if (err.status === 503) c.header("Retry-After", "5");
      return errorResponse(c, err.status, err.code, err.message, err.extra);
    }
    // 连接预算耗尽/瞬态 DB 故障＝暂时不可用（非内部错误）：503 + Retry-After，客户端可退避重试。
    // 遍历 cause 链（复核 N1）：引擎把 pg-pool 超时包进 APIError.cause，直检必漏 → /me 等过引擎路径曾 500。
    if (isTransientDbErrorDeep(err)) {
      console.error("[api] 数据库暂不可用（连接池/瞬态故障）：", err);
      c.header("Retry-After", "5");
      return errorResponse(c, 503, ErrorCodes.E_UNAVAILABLE, "服务繁忙，请稍后重试");
    }
    console.error("[api] 未处理异常：", err);
    return errorResponse(c, 500, ErrorCodes.E_INTERNAL, "服务器内部错误");
  });

  app.notFound((c) => errorResponse(c, 404, ErrorCodes.E_NOT_FOUND, "接口不存在"));

  app.get("/healthz", (c) => c.json({ ok: true }));

  // 所有 /api/* 走 Origin/Referer 校验（非 GET）；引擎原生端点一律不挂载 → 404
  app.use("/api/*", originCheck(deps.config));
  app.route("/api/auth", createAuthRoutes(deps));
  app.route("/api/accounts", createAccountsRoutes(deps));
  app.route("/api/domains", createDomainRoutes(deps));
  app.route("/api/tunnels", createTunnelRoutes(deps));
  app.route("/api/admin", createAdminRoutes(deps));

  return app;
}

/**
 * 应用装配（design §T2.2）：Origin 校验 → 各路由内限流 → 会话 → 强改密门。
 * 连接预算：引擎/域共享池（max=config.dbPoolMax，带 30s 语句上限兜底）＋核销专用小池
 * （max=config.invitePoolMax，自带 10s 行锁 / 30s 语句 SET LOCAL）。
 * `existingSiteWorker` 供测试注入 fake；缺省按配置构造真实 HMAC 客户端。
 */
export function createDeps(
  config: AppConfig,
  existingPool?: Pool,
  existingInvitePool?: Pool,
  existingSiteWorker?: SiteWorkerClient,
  existingTunnelWorker?: TunnelWorkerClient,
): AppDeps {
  const pool =
    existingPool ??
    createPool(config.databaseUrl, {
      max: config.dbPoolMax,
      statementTimeoutMs: DEFAULT_STATEMENT_TIMEOUT_MS,
    });
  const invitePool =
    existingInvitePool ?? createPool(config.databaseUrl, { max: config.invitePoolMax });
  return {
    config,
    pool,
    invitePool,
    auth: createAuth(config, pool, invitePool),
    limiter: new SlidingWindowLimiter(),
    registrationGate: new Semaphore(config.registrationConcurrency),
    siteWorker: existingSiteWorker ?? createSiteWorkerClient(config),
    tunnelWorker: existingTunnelWorker ?? createTunnelWorkerClient(config),
  };
}
