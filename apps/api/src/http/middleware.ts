import type { Context } from "hono";
import { createMiddleware } from "hono/factory";
import { type TokenScope, statementsToScopes } from "../auth/tokenScopes.ts";
import type { AppConfig } from "../config.ts";
import { getAccountById } from "../domain/accounts.ts";
import { writeAuthEvent } from "../domain/audit.ts";
import type { AppDeps } from "./deps.ts";
import { ApiError, ErrorCodes, errorResponse } from "./errors.ts";
import { clientIp, type SessionBundle, type SessionUser, userAgentOf } from "./helpers.ts";

/** 令牌凭据命中时的 principal（whoami / scope 门用；**不含** key 明文或其片段） */
export type TokenPrincipal = {
  id: string;
  name: string | null;
  scopes: TokenScope[];
  expiresAt: string | null;
};

export type AppEnv = {
  Variables: {
    session: SessionBundle;
    /** 请求认证来源：cookie 会话 / API 令牌（机器面；design §5.2） */
    authSource: "session" | "api-key";
    /** 令牌凭据命中时的元数据（cookie 会话为 null） */
    token: TokenPrincipal | null;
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

/**
 * 会话解析（引擎 getSession；cookie 一把钥匙）。
 * **ban 兜底（复核 F4）**：被禁账号的请求一律拒（含 /me）——引擎会话层不校验封禁，
 * 唯一防线不能只是 ban 时的 `DELETE FROM session`（多实例/崩溃/竞态窗口下会话可能存活）。
 * 语义与引擎一致：`banExpires` 已过即视为到期解禁（引擎在建会话时会自动清理）。
 */
export function isSessionBanned(user: SessionUser, now: Date = new Date()): boolean {
  if (user.banned !== true) return false;
  if (user.banExpires) {
    const expires = user.banExpires instanceof Date ? user.banExpires : new Date(String(user.banExpires));
    if (!Number.isNaN(expires.getTime()) && expires.getTime() <= now.getTime()) return false;
  }
  return true;
}

/** 令牌凭据头长度上限（畸形大输入的廉价闸，先于哈希/查库；真实 key ≈ 前缀+64 字符） */
const MAX_TOKEN_CREDENTIAL_LENGTH = 512;

/**
 * 读取机器凭据（design §5.2）：`Authorization: Bearer hive_…` 或 `x-api-key`。
 * Authorization 头存在但非 Bearer 形态时**不回落** x-api-key（防凭据来源混淆）；命中即返回原文
 * （调用方负责不落日志/不回显）。
 */
export function readTokenCredential(c: Context): string | null {
  const authorization = c.req.header("authorization");
  if (authorization !== undefined) {
    const match = /^Bearer\s+(\S+)$/i.exec(authorization.trim());
    return match?.[1] ?? null;
  }
  const apiKey = c.req.header("x-api-key")?.trim();
  return apiKey ? apiKey : null;
}

/**
 * 引擎验 key（`auth.api.verifyApiKey`，服务端专用端点）→ principal 校验：
 * - 无效/过期/已吊销（含引擎验 key 即删过期行）→ 401 E_UNAUTHENTICATED（不泄露具体原因）；
 * - 引擎 per-key 限流/额度耗尽 → 429 E_RATE_LIMITED（+Retry-After）；
 * - 账号封禁 → 403 E_TOKEN_BANNED（含过期即解禁语义；并记拒绝事实审计）；
 * - `mustChangePassword=true` → 403 E_PASSWORD_CHANGE_REQUIRED（机器凭据不豁免强改密门）。
 * 构造与服务端 introspect 等价的账号快照（权威读 `user` 行；令牌归属只认 referenceId）。
 */
async function authenticateApiToken(
  deps: AppDeps,
  c: Context,
  rawKey: string,
): Promise<{ session: SessionBundle; principal: TokenPrincipal }> {
  const { auth, pool, config } = deps;
  if (rawKey.length > MAX_TOKEN_CREDENTIAL_LENGTH) {
    throw new ApiError(401, ErrorCodes.E_UNAUTHENTICATED, "凭据无效或已过期");
  }
  const result = (await auth.api.verifyApiKey({ body: { key: rawKey } })) as {
    valid?: boolean;
    error?: { code?: string; message?: string } | null;
    key?: {
      id?: string;
      name?: string | null;
      referenceId?: string;
      permissions?: unknown;
      expiresAt?: Date | string | null;
    } | null;
  };
  if (result.valid !== true || !result.key?.id || !result.key.referenceId) {
    const code = result.error?.code;
    if (code === "RATE_LIMIT_EXCEEDED" || code === "USAGE_EXCEEDED") {
      c.header("Retry-After", "60");
      throw new ApiError(429, ErrorCodes.E_RATE_LIMITED, "请求过于频繁，请稍后再试");
    }
    throw new ApiError(401, ErrorCodes.E_UNAUTHENTICATED, "凭据无效或已过期");
  }

  const account = await getAccountById(pool, result.key.referenceId);
  if (!account) {
    // 属主行缺失（无 FK）：机器凭据一律失效，绝不降级
    throw new ApiError(401, ErrorCodes.E_UNAUTHENTICATED, "凭据无效或已过期");
  }
  if (isSessionBanned({ banned: account.banned, banExpires: account.banExpires } as SessionUser)) {
    await writeAuthEvent(pool, {
      type: "authz.denied",
      userId: account.id,
      ip: clientIp(c, config),
      userAgent: userAgentOf(c),
      meta: {
        reason: "token_banned",
        tokenId: result.key.id,
        method: c.req.method,
        path: c.req.path,
      },
    });
    throw new ApiError(403, ErrorCodes.E_TOKEN_BANNED, "账号已被禁用，请联系管理员");
  }
  if (account.mustChangePassword === true) {
    throw new ApiError(
      403,
      ErrorCodes.E_PASSWORD_CHANGE_REQUIRED,
      "首次登录须先修改初始密码，之后才能使用其它功能",
    );
  }

  const expiresAt = result.key.expiresAt ? new Date(String(result.key.expiresAt)) : null;
  const principal: TokenPrincipal = {
    id: String(result.key.id),
    name: result.key.name ?? null,
    scopes: statementsToScopes(result.key.permissions),
    expiresAt:
      expiresAt && !Number.isNaN(expiresAt.getTime()) ? expiresAt.toISOString() : null,
  };
  const session: SessionBundle = {
    session: {
      id: `apikey:${principal.id}`,
      userId: account.id,
      expiresAt: expiresAt && !Number.isNaN(expiresAt.getTime()) ? expiresAt : new Date(0),
    },
    user: account as unknown as SessionUser,
  };
  return { session, principal };
}

/**
 * 会话解析（引擎 getSession；cookie 一把钥匙）；**无会话时回退机器凭据**（API 令牌）。
 * **ban 兜底（复核 F4）**：被禁账号的请求一律拒（含 /me）——引擎会话层不校验封禁，
 * 唯一防线不能只是 ban 时的 `DELETE FROM session`（多实例/崩溃/竞态窗口下会话可能存活）。
 * 语义与引擎一致：`banExpires` 已过即视为到期解禁（引擎在建会话时会自动清理）。
 *
 * cookie 优先级不变（design §5.2「浏览器会话路径不受影响」）：命中会话即走原路径，
 * 仅在**无会话**且携带 `Authorization: Bearer`/`x-api-key` 时才走令牌校验。
 */
export function sessionMiddleware(deps: AppDeps) {
  const { auth, pool, config } = deps;
  return createMiddleware<AppEnv>(async (c, next) => {
    const session = (await auth.api.getSession({ headers: c.req.raw.headers })) as SessionBundle | null;
    if (session) {
      if (isSessionBanned(session.user)) {
        await writeAuthEvent(pool, {
          type: "authz.denied",
          userId: session.user.id,
          ip: clientIp(c, config),
          userAgent: userAgentOf(c),
          meta: { reason: "banned", method: c.req.method, path: c.req.path },
        });
        throw new ApiError(401, ErrorCodes.E_ACCOUNT_BANNED, "账号已被禁用，请联系管理员");
      }
      c.set("session", session);
      c.set("authSource", "session");
      c.set("token", null);
      await next();
      return;
    }
    const rawKey = readTokenCredential(c);
    if (rawKey === null) throw new ApiError(401, ErrorCodes.E_UNAUTHENTICATED, "请先登录");
    const { session: tokenSession, principal } = await authenticateApiToken(deps, c, rawKey);
    c.set("session", tokenSession);
    c.set("authSource", "api-key");
    c.set("token", principal);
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

/**
 * 令牌 scope 门（v1 最小实现，change hive-cli §A）：**仅对 API 令牌凭据生效**——
 * cookie 会话不受影响。所需 scope 由路由声明（wave B 起由操作目录单一信源下发，
 * 本层保持同一入口不变）。
 */
export function tokenScopeGate(...required: TokenScope[]) {
  return createMiddleware<AppEnv>(async (c, next) => {
    if (c.get("authSource") === "api-key") {
      const scopes = c.get("token")?.scopes ?? [];
      const missing = required.filter((scope) => !scopes.includes(scope));
      if (missing.length > 0) {
        throw new ApiError(
          403,
          ErrorCodes.E_TOKEN_SCOPE,
          `令牌 scope 不足（需要 ${missing.join(", ")}）`,
        );
      }
    }
    await next();
  });
}

/**
 * 仅网页会话可执行的操作门（改密等）：令牌凭据一律 403 E_TOKEN_SCOPE——
 * admin 面与改密不开放给个人令牌（design §5.2）。
 */
export function sessionOnlyGate() {
  return createMiddleware<AppEnv>(async (c, next) => {
    if (c.get("authSource") === "api-key") {
      throw new ApiError(403, ErrorCodes.E_TOKEN_SCOPE, "该操作仅限网页会话，不支持 API 令牌");
    }
    await next();
  });
}

/** 管理面守卫：令牌凭据一票否决（admin 面仍限网页会话）；非 admin → 403 且记审计（spec「非管理员拒绝」） */
export function adminGuard(deps: Pick<AppDeps, "pool" | "config">) {
  return createMiddleware<AppEnv>(async (c, next) => {
    const session = c.get("session");
    if (c.get("authSource") === "api-key") {
      await writeAuthEvent(deps.pool, {
        type: "authz.denied",
        userId: session.user.id,
        ip: clientIp(c, deps.config),
        userAgent: userAgentOf(c),
        meta: {
          reason: "token_not_allowed",
          tokenId: c.get("token")?.id ?? null,
          method: c.req.method,
          path: c.req.path,
          requiredRole: "admin",
        },
      });
      throw new ApiError(403, ErrorCodes.E_TOKEN_SCOPE, "管理员操作仅限网页会话，不支持 API 令牌");
    }
    const roles = String(session.user.role ?? "")
      .split(",")
      .map((role) => role.trim())
      .filter((role) => role.length > 0);
    if (!roles.includes("admin")) {
      await writeAuthEvent(deps.pool, {
        type: "authz.denied",
        userId: session.user.id,
        ip: clientIp(c, deps.config),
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
