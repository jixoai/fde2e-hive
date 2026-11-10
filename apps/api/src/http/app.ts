import { Hono } from "hono";
import type { Pool } from "pg";
import { createAuth } from "../auth/index.ts";
import { createPool, DEFAULT_STATEMENT_TIMEOUT_MS } from "../db/pool.ts";
import type { AppConfig } from "../config.ts";
import { createSiteWorkerClient, type SiteWorkerClient } from "../domain/siteWorker.ts";
import { createTunnelWorkerClient, type TunnelWorkerClient } from "../domain/tunnelWorker.ts";
import { createWebrtcWorkerClient, type WebrtcWorkerClient } from "../domain/webrtcWorker.ts";
import type { AppDeps } from "./deps.ts";
import { apiErrorHandler } from "./errorHandler.ts";
import { ErrorCodes, errorResponse } from "./errors.ts";
import { originCheck, type AppEnv } from "./middleware.ts";
import { SlidingWindowLimiter } from "./rateLimit.ts";
import { Semaphore } from "./semaphore.ts";
import { createAccountsRoutes } from "./routes/accounts.ts";
import { createAdminRoutes } from "./routes/admin.ts";
import { createAuditRoutes } from "./routes/audit.ts";
import { createAuthRoutes } from "./routes/auth.ts";
import { createAuthWorkerApp } from "./routes/authWorker.ts";
import { createCapabilityRoutes } from "./routes/capabilities.ts";
import { createCliRoutes } from "./routes/cli.ts";
import { createDomainRoutes } from "./routes/domains.ts";
import { createTunnelRoutes } from "./routes/tunnels.ts";
import { createTokenRoutes } from "./routes/tokens.ts";
import { createWebrtcRoutes } from "./routes/webrtc.ts";

/** 应用装配：中间件次序 Origin 校验 → （各路由内）限流 → 会话 → 强改密门（design §T2.2） */
export function createApp(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();

  // 统一异常出口（ApiError / 瞬态 DB 503 / 500），主 app 与独立 auth worker app 共用同一份
  app.onError(apiErrorHandler);

  app.notFound((c) => errorResponse(c, 404, ErrorCodes.E_NOT_FOUND, "接口不存在"));

  app.get("/healthz", (c) => c.json({ ok: true }));

  // auth worker 面（change feat-auth-worker-introspect）：公开 `/v1/healthz` + 服务令牌
  // `/v1/introspect`；独立 vhost（auth.worker.fde2e.com）限定暴露面，hive 域不受影响。
  app.route("/", createAuthWorkerApp(deps));

  // 所有 /api/* 走 Origin/Referer 校验（非 GET）；引擎原生端点一律不挂载 → 404
  app.use("/api/*", originCheck(deps.config));
  app.route("/api/auth", createAuthRoutes(deps));
  app.route("/api/accounts", createAccountsRoutes(deps));
  app.route("/api/audit", createAuditRoutes(deps));
  app.route("/api/capabilities", createCapabilityRoutes(deps));
  app.route("/api/cli", createCliRoutes(deps));
  app.route("/api/domains", createDomainRoutes(deps));
  app.route("/api/tunnels", createTunnelRoutes(deps));
  app.route("/api/tokens", createTokenRoutes(deps));
  app.route("/api/webrtc", createWebrtcRoutes(deps));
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
  existingWebrtcWorker?: WebrtcWorkerClient,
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
    webrtcWorker: existingWebrtcWorker ?? createWebrtcWorkerClient(config),
  };
}
