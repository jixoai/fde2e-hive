import type { Context } from "hono";
import { createMiddleware } from "hono/factory";
import type { HiveAuth } from "../auth/index.ts";
import type { AppConfig } from "../config.ts";
import type { Db } from "../db/pool.ts";
import { writeAuthEvent } from "../domain/audit.ts";
import { ApiError, ErrorCodes, errorResponse } from "./errors.ts";
import { clientIp, type SessionBundle, userAgentOf } from "./helpers.ts";

export type AppEnv = {
  Variables: {
    session: SessionBundle;
  };
};

/**
 * 非 GET 请求 Origin/Referer 校验（design §5：SameSite=Lax 之外的第二重 CSRF 防线）：
 * 白名单（WEB_ORIGINS）或同 Host 放行；跨源 403；非浏览器客户端（无 Origin/Referer）放行。
 */
export function originCheck(config: AppConfig) {
  return createMiddleware<AppEnv>(async (c, next) => {
    const method = c.req.method.toUpperCase();
    if (method === "GET" || method === "HEAD" || method === "OPTIONS") {
      await next();
      return;
    }
    // 同源判定：Host 头优先；缺失（测试/直连）时用请求 URL 的 host
    const host = c.req.header("host") ?? (() => {
      try {
        return new URL(c.req.url).host;
      } catch {
        return null;
      }
    })();
    const isAllowed = (value: string | undefined): boolean => {
      if (!value) return true;
      let url: URL;
      try {
        url = new URL(value);
      } catch {
        return false;
      }
      if (config.webOrigins.includes(url.origin)) return true;
      return host !== null && url.host === host;
    };
    if (!isAllowed(c.req.header("origin")) || !isAllowed(c.req.header("referer"))) {
      return errorResponse(c, 403, ErrorCodes.E_ORIGIN_FORBIDDEN, "跨源请求被拒绝");
    }
    await next();
  });
}

/** 会话解析（引擎 getSession；cookie 一把钥匙） */
export function sessionMiddleware(auth: HiveAuth) {
  return createMiddleware<AppEnv>(async (c, next) => {
    const session = (await auth.api.getSession({ headers: c.req.raw.headers })) as SessionBundle | null;
    if (!session) throw new ApiError(401, ErrorCodes.E_UNAUTHENTICATED, "请先登录");
    c.set("session", session);
    await next();
  });
}

/** 强改密门放行清单（design §1.4/§3.4） */
export const MUST_CHANGE_ALLOWLIST: ReadonlyArray<{ method: string; path: string }> = [
  { method: "GET", path: "/api/auth/me" },
  { method: "POST", path: "/api/auth/logout" },
  { method: "POST", path: "/api/auth/password" },
];

export function isMustChangeAllowed(method: string, path: string): boolean {
  return MUST_CHANGE_ALLOWLIST.some(
    (rule) => rule.method === method.toUpperCase() && rule.path === path,
  );
}

/**
 * 强改密门（Hono 中间件）：`mustChangePassword=true` 的会话除 me/logout/password 外一律
 * 403 E_PASSWORD_CHANGE_REQUIRED；改密成功即解锁（design §1.4）。
 */
export function mustChangeGate() {
  return createMiddleware<AppEnv>(async (c, next) => {
    const session = c.get("session");
    if (
      session.user.mustChangePassword === true &&
      !isMustChangeAllowed(c.req.method, c.req.path)
    ) {
      throw new ApiError(
        403,
        ErrorCodes.E_PASSWORD_CHANGE_REQUIRED,
        "首次登录须先修改初始密码，之后才能使用其它功能",
      );
    }
    await next();
  });
}

/** 管理面守卫：非 admin → 403 且记审计（spec「非管理员拒绝」） */
export function adminGuard(deps: { db: Db }) {
  return createMiddleware<AppEnv>(async (c, next) => {
    const session = c.get("session");
    const roles = String(session.user.role ?? "")
      .split(",")
      .map((role) => role.trim())
      .filter((role) => role.length > 0);
    if (!roles.includes("admin")) {
      await writeAuthEvent(deps.db, {
        type: "authz.denied",
        userId: session.user.id,
        ip: clientIp(c),
        userAgent: userAgentOf(c),
        meta: { method: c.req.method, path: c.req.path, requiredRole: "admin" },
      });
      throw new ApiError(403, ErrorCodes.E_FORBIDDEN, "需要管理员权限");
    }
    await next();
  });
}

export function rateLimitedResponse(c: Context, retryAfterSec: number) {
  c.header("Retry-After", String(retryAfterSec));
  return errorResponse(c, 429, ErrorCodes.E_RATE_LIMITED, "请求过于频繁，请稍后再试");
}
