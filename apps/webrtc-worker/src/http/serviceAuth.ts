import type { Context } from "hono";
import { createMiddleware } from "hono/factory";
import {
  SERVICE_HEADER_NAMES,
  verifyServiceToken,
  type ServiceVerifyResult,
} from "../auth/serviceToken.ts";
import type { AppDeps } from "./deps.ts";
import { ApiError, ErrorCodes } from "./errors.ts";

export type WorkerEnv = {
  Variables: {
    service: string;
  };
};

export function hasServiceHeaders(c: Context): boolean {
  return Object.values(SERVICE_HEADER_NAMES).some((name) => c.req.header(name) !== undefined);
}

/** 校验当前请求（body 用 clone，避免消费 handler 的读取） */
export async function verifyRequest(c: Context, deps: AppDeps): Promise<ServiceVerifyResult> {
  const body = await c.req.raw.clone().arrayBuffer();
  const search = new URL(c.req.url).search;
  return verifyServiceToken({
    secret: deps.config.serviceSecret,
    headers: {
      service: c.req.header(SERVICE_HEADER_NAMES.service),
      timestamp: c.req.header(SERVICE_HEADER_NAMES.timestamp),
      nonce: c.req.header(SERVICE_HEADER_NAMES.nonce),
      signature: c.req.header(SERVICE_HEADER_NAMES.signature),
    },
    method: c.req.method,
    pathWithQuery: `${c.req.path}${search}`,
    body,
    nowSeconds: Math.floor(Date.now() / 1000),
    windowSeconds: deps.config.signatureWindowSeconds,
    nonceCache: deps.nonceCache,
  });
}

export function serviceAuth(deps: AppDeps) {
  return createMiddleware<WorkerEnv>(async (c, next) => {
    const result = await verifyRequest(c, deps);
    if (!result.ok) {
      throw new ApiError(401, ErrorCodes.E_SERVICE_UNAUTHENTICATED, "服务令牌签名无效或已过期", {
        reason: result.reason,
      });
    }
    c.set("service", result.service);
    await next();
  });
}
