import { verifyServiceRequest } from "@fde2e-hive/shared";
import { Hono } from "hono";
import { getAccountById } from "../../domain/accounts.ts";
import { listEffectiveCapabilities } from "../../domain/capabilities.ts";
import type { AppDeps } from "../deps.ts";
import { apiErrorHandler } from "../errorHandler.ts";
import { ApiError, ErrorCodes, errorResponse } from "../errors.ts";
import { clientIp, type SessionBundle } from "../helpers.ts";
import { type AppEnv, isSessionBanned, rateLimitedResponse } from "../middleware.ts";

/**
 * auth worker 面（change feat-auth-worker-introspect）：服务级身份核验 API。
 *
 * 边界：认证引擎（better-auth）继续内嵌 hive API 进程与同一数据库，本模块**只做只读核验**
 * ——不签发/刷新/注销会话、不解析或比对 session token（一律转发调用方 Cookie 给引擎
 * `getSession`）、不落审计写操作。暴露面由独立 vhost（auth.worker.fde2e.com）限定为
 * `/v1/healthz` 与 `/v1/*`，hive 产品面 `/api/*` 不在该域暴露。
 *
 * 路由：
 * - `GET /v1/healthz`（公开）：依赖探活（DB 可用性），与 hive `/healthz`（进程探活）独立；
 * - `POST /v1/introspect`（服务令牌）：限流 → 验签 → 引擎核验会话 → 账号快照 + 有效能力集。
 *
 * 安全护栏：Cookie/签名/时间戳/body 一律不落日志、不回显；验签失败只回签名库的枚举
 * `reason`（missing_headers/bad_timestamp/expired/bad_signature）。
 *
 * 独立导出（不依赖主 app 的 `/api/*` 中间件链）以便测试断言「该 app 上 `/api/*` 为 404」；
 * 主 app 以 `route("/", …)` 合并（Hono 对 `"/"` 前缀的路径拼接是恒等的）。
 */
export function createAuthWorkerApp(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();
  const { config, pool, auth, limiter } = deps;

  app.onError(apiErrorHandler);

  /** 依赖探活（DB 可用性）；错误细节不外泄 */
  app.get("/v1/healthz", async (c) => {
    try {
      await pool.query("SELECT 1");
      return c.json({ ok: true });
    } catch (err) {
      console.error("[auth-worker] 健康检查失败：", err);
      return c.json({ ok: false }, 503);
    }
  });

  /**
   * 服务级会话核验。返回账号快照（banned/mustChangePassword 只作标志，由消费方决策）：
   * - 请求体＝`{"cookie":"<原始 Cookie 头值>"}`——**Cookie 走 body 不走独立头**，签名覆盖 body hash，
   *   从而把会话凭据本身绑进签名（复核 H1 加固：独立 Cookie 头可被 ±5min 内重放至他人凭据）；
   * - 验签用**原始 request-target**（未解码路径）；签名失败 → 401 E_SERVICE_AUTH；
   *   body 非法/缺 cookie 字段 → 400 E_VALIDATION；`SERVICE_SECRET` 缺失 → 503（不静默放开）；
   * - 无/过期/已吊销会话或账号行不存在 → 401 E_INVALID_SESSION；
   * - 限流：按 IP 60/min（独立桶），超限 429 + Retry-After。
   */
  app.post("/v1/introspect", async (c) => {
    // 1) 限流（最便宜，先做；不消耗 DB/引擎资源）
    const ip = clientIp(c, config);
    const limited = limiter.check(
      `auth:introspect:ip:${ip ?? "unknown"}`,
      config.rateLimits.authIntrospectPerIp,
    );
    if (!limited.allowed) return rateLimitedResponse(c, limited.retryAfterSec);

    // 2) 服务签名（共享规范：x-hive-ts/x-hive-sign，覆盖 method/path/body hash，±5min）。
    //    路径一律取原始 request-target（`new URL().pathname` 不做 %-解码；复核 H2 加固：
    //    解码后路径会让 `/v1/%69ntrospect` 用 `/v1/introspect` 的签名通过验签）。
    if (!config.serviceSecret) {
      throw new ApiError(
        503,
        ErrorCodes.E_UNAVAILABLE,
        "服务令牌未配置（SERVICE_SECRET），身份核验 API 不可用",
      );
    }
    const rawBody = await c.req.raw.clone().text();
    const rawUrl = new URL(c.req.url);
    const verified = verifyServiceRequest({
      secret: config.serviceSecret,
      method: c.req.method,
      path: `${rawUrl.pathname}${rawUrl.search}`,
      body: rawBody,
      timestampHeader: c.req.header("x-hive-ts"),
      signatureHeader: c.req.header("x-hive-sign"),
    });
    if (!verified.ok) {
      // 只回枚举原因；原始头值/body/Cookie 一律不落日志、不回显
      throw new ApiError(401, ErrorCodes.E_SERVICE_AUTH, "服务签名校验失败", {
        reason: verified.reason,
      });
    }

    // 3) 取被核验的会话凭据（签名已覆盖 body；此处只做形状校验）。
    //    长度上限防滥用放大；超限/畸形一律 400，与「无会话」的 401 语义区分。
    let payload: unknown;
    try {
      payload = JSON.parse(rawBody);
    } catch {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "请求体须为 JSON 对象");
    }
    const record =
      payload !== null && typeof payload === "object" ? (payload as Record<string, unknown>) : null;
    const cookie = record && typeof record.cookie === "string" ? record.cookie.trim() : "";
    if (cookie.length === 0 || cookie.length > 16_384) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "cookie 字段缺失或长度非法");
    }

    // 4) 引擎核验（会话真值唯一来源）：只转发 Cookie，不解析 token、不用 cookie 缓存
    const headers = new Headers();
    headers.set("cookie", cookie);
    const session = (await auth.api.getSession({ headers })) as SessionBundle | null;
    if (!session) throw new ApiError(401, ErrorCodes.E_INVALID_SESSION, "会话无效或已过期");

    // 5) 账号权威读 + 有效能力集（子账号含父账号继承；仅未过期行）
    const account = await getAccountById(pool, session.user.id);
    if (!account) throw new ApiError(401, ErrorCodes.E_INVALID_SESSION, "会话无效或已过期");
    const banned = isSessionBanned({
      ...session.user,
      banned: account.banned,
      banExpires: account.banExpires,
    });
    const capabilities = await listEffectiveCapabilities(pool, {
      userId: account.id,
      kind: account.kind,
      parentAccountId: account.parentAccountId,
    });

    return c.json({
      ok: true,
      account: {
        id: account.id,
        username: account.username,
        displayName: account.name || account.username || "",
        kind: account.kind ?? "personal",
        parentAccountId: account.parentAccountId,
        status: banned ? "banned" : "active",
        banned,
        mustChangePassword: account.mustChangePassword === true,
        createdVia: account.createdVia,
        capabilities: [...new Set(capabilities.map((row) => row.capability))],
      },
      session: { expiresAt: session.session.expiresAt },
    });
  });

  // 该 app 上任何其它路径（含 /api/*）不存在——auth worker 面不含产品面路由
  app.notFound((c) => errorResponse(c, 404, ErrorCodes.E_NOT_FOUND, "接口不存在"));

  return app;
}
