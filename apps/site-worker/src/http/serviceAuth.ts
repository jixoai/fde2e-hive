import { verifyServiceRequest } from "@fde2e-hive/shared";
import { createMiddleware } from "hono/factory";
import type { SiteWorkerConfig } from "../config.ts";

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
 * 路由管理 API 的服务令牌鉴权（change tenant-domains-and-site-worker §4/§5.3）。
 * - 缺 `SERVICE_SECRET` → 503（明确未配置，不静默放开）；
 * - 站点 Host（`*.site.fde2e.com`）不得访问管理 API → 404（避免被泛域 vhost 暴露）；
 * - 签名覆盖 method + path/query + body hash + 时间窗（±300s），失败 401。
 */
export function serviceAuthMiddleware(config: SiteWorkerConfig) {
  return createMiddleware<ServiceAuthEnv>(async (c, next) => {
    if (!config.serviceSecret) {
      return errorResponse(
        c,
        503,
        "E_UNAVAILABLE",
        "服务令牌未配置（SERVICE_SECRET），路由管理 API 不可用",
      );
    }
    const host = c.req.header("host") ?? "";
    if (host && /\.site\.fde2e\.com(:\d+)?$/i.test(host.trim())) {
      return errorResponse(c, 404, "E_NOT_FOUND", "接口不存在");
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
