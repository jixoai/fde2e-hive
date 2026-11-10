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
import { type AppEnv, mustChangeGate, sessionMiddleware } from "../middleware.ts";

/** coturn sub 前缀：worker 侧 username=`<expiry>:hive-<username>`（可审计来源） */
const SUB_PREFIX = "hive-";
const ISSUE_PATH = "/api/webrtc/ice";

/**
 * 我的 WebRTC（change feat-hive-turn-selfservice）。
 *
 * `GET /api/webrtc/ice`：登录会话 → 以 SERVICE_SECRET 服务令牌向 webrtc-worker
 * `POST /v1/turn-credentials` 领取当前账号的临时 TURN 凭证。
 *
 * 安全语义：
 * - 只签自己：不接受 account/sub/ttlSeconds 参数（TTL 走 worker 默认；防代签耗配额）；
 * - 凭证只经响应返回（`no-store`），不落库、不写日志、不进审计；
 * - 配额/封禁由 worker 权威裁决，这里只透传 429/403；worker 5xx/网络/签名失效归一为 503。
 */
export function createWebrtcRoutes(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();
  const { config, webrtcWorker } = deps;

  app.use("*", sessionMiddleware(deps));
  app.use("*", mustChangeGate());

  app.get("/ice", async (c) => {
    const session = c.get("session");
    const user = session.user;
    const ip = clientIp(c, config);
    const userAgent = userAgentOf(c);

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

    c.header("Cache-Control", "no-store");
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
