import { Hono } from "hono";
import { issueCredential } from "../../domain/quotas.ts";
import { ACCOUNT_PATTERN, TTL_MAX_SECONDS, TTL_MIN_SECONDS } from "../../turn/credential.ts";
import type { AppDeps } from "../deps.ts";
import { ApiError, ErrorCodes } from "../errors.ts";
import { clientIp } from "../helpers.ts";
import { hasServiceHeaders, verifyRequest, type WorkerEnv } from "../serviceAuth.ts";

function requireQueryValue(c: { req: { query: (name: string) => string | undefined } }, name: string): string {
  const value = c.req.query(name);
  if (value === undefined || value.trim() === "") {
    throw new ApiError(400, ErrorCodes.E_VALIDATION, `参数校验失败：缺少 ${name}`);
  }
  return value.trim();
}

function optionalQueryValue(
  c: { req: { query: (name: string) => string | undefined } },
  name: string,
): string | undefined {
  const value = c.req.query(name);
  if (value === undefined || value.trim() === "") return undefined;
  return value.trim();
}

export function createIceRoutes(deps: AppDeps): Hono<WorkerEnv> {
  const app = new Hono<WorkerEnv>();

  app.on(["GET", "HEAD"], "/ice", async (c) => {
    // 匿名：保持一期公共 STUN 形态（缓存 300s）——绝不匿名下发 TURN 凭证
    if (!hasServiceHeaders(c)) {
      c.header("Cache-Control", "public, max-age=300");
      return c.json({ iceServers: [{ urls: [deps.config.stunUrl] }] });
    }

    // 存在认证意图即必须验证通过，绝不静默降级为匿名
    const auth = await verifyRequest(c, deps);
    if (!auth.ok) {
      throw new ApiError(401, ErrorCodes.E_SERVICE_UNAUTHENTICATED, "服务令牌签名无效或已过期", {
        reason: auth.reason,
      });
    }

    const account = requireQueryValue(c, "account");
    if (!ACCOUNT_PATTERN.test(account)) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：account 只允许 [A-Za-z0-9._-]，长度 1..64");
    }
    const sub = optionalQueryValue(c, "sub");
    if (sub !== undefined && !ACCOUNT_PATTERN.test(sub)) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：sub 只允许 [A-Za-z0-9._-]，长度 1..64");
    }
    const ttlRaw = optionalQueryValue(c, "ttlSeconds");
    let ttlSeconds = deps.config.turnTtlSeconds;
    if (ttlRaw !== undefined) {
      const parsed = Number(ttlRaw);
      if (
        !Number.isInteger(parsed) ||
        parsed < TTL_MIN_SECONDS ||
        parsed > TTL_MAX_SECONDS
      ) {
        throw new ApiError(
          400,
          ErrorCodes.E_VALIDATION,
          `参数校验失败：ttlSeconds 须为 ${TTL_MIN_SECONDS}..${TTL_MAX_SECONDS} 的整数`,
        );
      }
      ttlSeconds = parsed;
    }

    const issued = await issueCredential(deps.pool, deps.config, {
      accountId: account,
      sub: sub ?? account,
      ttlSeconds,
      via: "ice",
      service: auth.service,
      ip: clientIp(c, deps.config),
    });
    c.header("Cache-Control", "no-store");
    return c.json({
      iceServers: issued.iceServers,
      expiresAt: issued.expiresAt.toISOString(),
      ttlSeconds: issued.ttlSeconds,
    });
  });

  // 非 GET/HEAD：405（与一期 vhost 语义一致）
  app.all("/ice", (c) =>
    c.json({ code: ErrorCodes.E_METHOD_NOT_ALLOWED, message: "仅支持 GET/HEAD" }, 405),
  );

  return app;
}
