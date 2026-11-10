import { Hono } from "hono";
import { getAccountById } from "../../domain/accounts.ts";
import { writeAuthEvent } from "../../domain/audit.ts";
import {
  WebrtcServiceNotConfiguredError,
  WebrtcWorkerRequestError,
} from "../../domain/webrtcWorker.ts";
import type { AppDeps } from "../deps.ts";
import { ApiError, ErrorCodes, errorResponse } from "../errors.ts";
import { clientIp, userAgentOf } from "../helpers.ts";
import {
  type AppEnv,
  mustChangeGate,
  rateLimitedResponse,
  sessionMiddleware,
} from "../middleware.ts";

/** coturn sub 前缀：worker 侧 username=`<expiry>:hive-<username>`（可审计来源） */
const SUB_PREFIX = "hive-";
const ISSUE_PATH = "/api/webrtc/ice";

/**
 * 我的 WebRTC（change feat-hive-turn-selfservice；加固 change fix-webrtc-ice-hardening）。
 *
 * `GET /api/webrtc/ice`：登录会话 → 以 SERVICE_SECRET 服务令牌向 webrtc-worker
 * `POST /v1/turn-credentials` 领取当前账号的临时 TURN 凭证。
 *
 * 安全语义：
 * - 只签自己：不接受 account/sub/ttlSeconds 参数（TTL 走 worker 默认；防代签耗配额）；
 * - 凭证只经响应返回，不落库、不写日志、不进审计；
 * - **全部响应**（含 401/403/429/503）一律 `Cache-Control: no-store`（统一出口中间件）；
 * - 跨站浏览器请求（`Sec-Fetch-Site: cross-site`）403——本路由是有副作用的 GET，
 *   全局 Origin 门（非 GET 才校验）盖不住跨源顶层导航；
 * - 按会话用户独立限流桶（20/min，429 + Retry-After，拒绝记审计事实）——
 *   未登录会话层 401 先拦，不占桶；
 * - 配额/封禁由 worker 权威裁决，这里只透传 429/403；worker 5xx/网络/签名失效归一为 503。
 */
export function createWebrtcRoutes(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();
  const { config, webrtcWorker } = deps;

  // 全响应 no-store（统一出口，不散落手写；先于会话/守卫注册，故错误路径全部继承）
  app.use("*", async (c, next) => {
    c.header("Cache-Control", "no-store");
    await next();
  });

  app.use("*", sessionMiddleware(deps));
  app.use("*", mustChangeGate());

  app.get("/ice", async (c) => {
    const session = c.get("session");
    const user = session.user;
    const ip = clientIp(c, config);
    const userAgent = userAgentOf(c);

    // 跨源顶层导航防护（change fix-webrtc-ice-hardening）：全局 originCheck 对 GET/HEAD/OPTIONS
    // 放行（middleware.ts），而本路由是有副作用的 GET（触发签发、烧配额）。浏览器发出的跨站
    // 请求一律 403，且**在限流之前**拦——不给跨源请求消费会话用户限流桶的机会。
    // 头缺失（curl/omni/桌面端等非浏览器客户端）与 same-origin/same-site/none 一律放行。
    if (c.req.header("sec-fetch-site")?.trim().toLowerCase() === "cross-site") {
      throw new ApiError(403, ErrorCodes.E_ORIGIN_FORBIDDEN, "跨源请求被拒绝");
    }

    // 按会话用户独立桶（design：签发有副作用，防单账号连点/脚本烧配额）。
    // 会话先解析 → 未登录 401 不占桶；超限 429 + Retry-After，并记拒绝事实
    // （口径对齐既有 login 限流 gate 的 `login.rate_limited`：scope + 纯事实）。
    const icePolicy = config.rateLimits.webrtcIcePerUser;
    const limited = deps.limiter.check(`webrtc:ice:user:${user.id}`, icePolicy);
    if (!limited.allowed) {
      await writeAuthEvent(deps.pool, {
        type: "webrtc.credential.rate_limited",
        userId: user.id,
        ip,
        userAgent,
        meta: { scope: "user", limit: icePolicy.limit, windowMs: icePolicy.windowMs },
      });
      return rateLimitedResponse(c, limited.retryAfterSec);
    }

    let username = user.username?.trim() || null;
    if (!username) {
      const account = await getAccountById(deps.pool, user.id);
      username = account?.username ?? null;
    }
    if (!username) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "当前账号没有可用的用户名");
    }

    let issued;
    try {
      issued = await webrtcWorker.issueTurnCredential({
        account: username,
        sub: `${SUB_PREFIX}${username}`,
        via: "hive",
      });
    } catch (err) {
      if (err instanceof WebrtcServiceNotConfiguredError) {
        throw new ApiError(
          503,
          ErrorCodes.E_UNAVAILABLE,
          "WebRTC 服务互联未配置（SERVICE_SECRET），请联系管理员",
        );
      }
      if (err instanceof WebrtcWorkerRequestError) {
        // 配额/封禁原样透传（429 必须保留 worker 的 Retry-After 建议）
        if (err.status === 429) {
          c.header("Retry-After", String(err.retryAfterSec > 0 ? err.retryAfterSec : 60));
          return errorResponse(c, 429, err.code, err.message);
        }
        if (err.status === 403 && err.code === "E_TURN_BANNED") {
          throw new ApiError(403, ErrorCodes.E_TURN_BANNED, err.message);
        }
        if (err.status === 400 && err.code === "E_VALIDATION") {
          throw new ApiError(400, ErrorCodes.E_VALIDATION, err.message);
        }
        // worker 401（服务签名不匹配）绝不透传为浏览器 401：按依赖不可用处理
        console.error("[api] webrtc.worker 调用失败：", err.status, err.code, err.message);
        throw new ApiError(503, ErrorCodes.E_UNAVAILABLE, "WebRTC 服务暂时不可用，请稍后重试");
      }
      console.error("[api] WebRTC 凭证领取失败（未预期）：", err);
      throw new ApiError(503, ErrorCodes.E_UNAVAILABLE, "WebRTC 服务暂时不可用，请稍后重试");
    }

    try {
      await writeAuthEvent(deps.pool, {
        type: "webrtc.credential.issue",
        userId: user.id,
        ip,
        userAgent,
        // 只记事实与配额；绝不含 credential/username/密码/签名
        meta: {
          sub: `${SUB_PREFIX}${username}`,
          expiresAt: issued.expiresAt,
          ttlSeconds: issued.ttlSeconds,
          dailyUsed: issued.quota.dailyUsed,
          dailyLimit: issued.quota.dailyLimit,
          concurrentUsed: issued.quota.concurrentUsed,
          concurrentLimit: issued.quota.concurrentLimit,
        },
      });
    } catch (err) {
      console.error(`[api] ${ISSUE_PATH} 审计写入失败（凭证已签发，未返回给客户端）：`, err);
      throw new ApiError(500, ErrorCodes.E_INTERNAL, "凭证已签发但审计写入失败，请稍后重试");
    }

    return c.json({
      iceServers: issued.iceServers,
      ttl: issued.ttlSeconds,
      expiresAt: issued.expiresAt,
      quota: {
        used: issued.quota.dailyUsed,
        limit: issued.quota.dailyLimit,
        concurrentUsed: issued.quota.concurrentUsed,
        concurrentLimit: issued.quota.concurrentLimit,
      },
    });
  });

  return app;
}
