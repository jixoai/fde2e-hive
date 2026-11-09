import { verifyServiceRequest } from "@fde2e-hive/shared";
import { createMiddleware } from "hono/factory";
import type { TunnelWorkerConfig } from "../config.ts";

export type ServiceAuthEnv = {
  Variables: {
    serviceVerified: true;
  };
};

/** 统一错误信封（与 hive 契约一致：数值状态 + {code,message}） */
export function errorResponse(
  c: import("hono").Context,
  status: number,
  code: string,
  message: string,
  extra?: Record<string, unknown>,
) {
  return c.json(extra ? { code, message, ...extra } : { code, message }, status as never);
}

/**
 * 通道 API 的服务令牌鉴权（hive → tunnel.worker）。
 * - 缺 `TUNNEL_SERVICE_SECRET` → 503（明确未配置，不静默放开）；
 * - 签名覆盖 method + path/query + body hash + 时间窗（±300s），失败 401。
 */
export function serviceAuthMiddleware(config: TunnelWorkerConfig) {
  return createMiddleware<ServiceAuthEnv>(async (c, next) => {
    if (!config.serviceSecret) {
      return errorResponse(
        c,
        503,
        "E_UNAVAILABLE",
        "服务令牌未配置（TUNNEL_SERVICE_SECRET），通道 API 不可用",
      );
    }
    const rawBody = await c.req.raw.clone().text();
    const search = new URL(c.req.url).search;
    const verified = verifyServiceRequest({
      secret: config.serviceSecret,
      method: c.req.method,
      path: `${c.req.path}${search}`,
      body: rawBody,
      timestampHeader: c.req.header("x-hive-ts"),
      signatureHeader: c.req.header("x-hive-sign"),
    });
    if (!verified.ok) {
      return errorResponse(c, 401, "E_UNAUTHENTICATED", "服务签名校验失败", {
        reason: verified.reason,
      });
    }
    c.set("serviceVerified", true);
    await next();
  });
}
