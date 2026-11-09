import type { Context } from "hono";
import type { AppConfig } from "../config.ts";
import { sanitizeIp } from "../domain/audit.ts";
import { isPoolTimeoutError, isTransientDbError } from "../db/pool.ts";

/** 会话用户（引擎 getSession 返回，含 additionalFields 扩展列） */
export type SessionUser = {
  id: string;
  username?: string | null;
  name?: string | null;
  email?: string | null;
  role?: string | null;
  banned?: boolean | null;
  banReason?: string | null;
  banExpires?: Date | string | null;
  kind?: string | null;
  parentAccountId?: string | null;
  createdVia?: string | null;
  mustChangePassword?: boolean | null;
  initialPasswordExpiresAt?: Date | string | null;
  createdAt?: Date | string;
};

export type SessionBundle = {
  session: { id: string; token?: string; userId: string; expiresAt: Date | string };
  user: SessionUser;
};

export type AccountDto = {
  id: string;
  username: string | null;
  displayName: string;
  email: string;
  role: string | null;
  banned: boolean;
  kind: string;
  parentAccountId: string | null;
  createdVia: string | null;
  mustChangePassword: boolean;
  initialPasswordExpiresAt: string | null;
  createdAt: string;
};

function toIso(value: unknown): string | null {
  if (value === null || value === undefined) return null;
  if (value instanceof Date) return value.toISOString();
  const date = new Date(String(value));
  return Number.isNaN(date.getTime()) ? null : date.toISOString();
}

export function toAccountDto(user: SessionUser): AccountDto {
  return {
    id: String(user.id),
    username: user.username ?? null,
    displayName: String(user.name ?? user.username ?? ""),
    email: String(user.email ?? ""),
    role: user.role ?? null,
    banned: user.banned === true,
    kind: user.kind ?? "personal",
    parentAccountId: user.parentAccountId ?? null,
    createdVia: user.createdVia ?? null,
    mustChangePassword: user.mustChangePassword === true,
    initialPasswordExpiresAt: toIso(user.initialPasswordExpiresAt),
    createdAt: toIso(user.createdAt) ?? new Date(0).toISOString(),
  };
}

/** better-auth 的 Set-Cookie（可能多条）原样转发 */
export function forwardSetCookies(c: Context, headers: Headers): void {
  const cookies = typeof headers.getSetCookie === "function" ? headers.getSetCookie() : [];
  for (const cookie of cookies) {
    c.header("Set-Cookie", cookie, { append: true });
  }
}

/**
 * 客户端 IP 解析（信任边界唯一收口；复核 F1/F3）：
 * - `trustProxy=false`（默认）：只信 socket 地址；X-Forwarded-For / X-Real-IP 一律忽略
 *   ——客户端无法用轮换 header 绕过限流，也无法把畸形势力值塞进审计/核销写入；
 * - `trustProxy=true`（**仅生产边缘部署**，前提＝本服务只经受信反代暴露）：取 XFF 的
 *   **最后一段**——受信反代（OpenResty `$proxy_add_x_forwarded_for`）追加的那一段；
 *   客户端可写的前缀段永不采信。最后一段非法（边缘行为异常）→ 回退 socket 地址。
 * - 严格校验：结果要么是 `node:net` 认可的合法 IPv4/IPv6，要么是 null（畸形值绝不外流）。
 */
export function clientIp(c: Context, config: Pick<AppConfig, "trustProxy">): string | null {
  if (config.trustProxy) {
    const xff = c.req.header("x-forwarded-for");
    if (xff) {
      const segments = xff.split(",");
      const last = sanitizeIp(segments[segments.length - 1] ?? null);
      if (last) return last;
    }
  }
  const env = c.env as { incoming?: { socket?: { remoteAddress?: string } } } | undefined;
  return sanitizeIp(env?.incoming?.socket?.remoteAddress ?? null);
}

export function userAgentOf(c: Context): string | null {
  return c.req.header("user-agent") ?? null;
}

/** 读取 body 的克隆（限流中间件/处理器两侧都要看 body 时避免消费冲突） */
export async function cloneJson(c: Context): Promise<unknown> {
  try {
    return await c.req.raw.clone().json();
  } catch {
    return null;
  }
}

/** 引擎 APIError 判定（better-call 的 APIError 有 statusCode/body 字段） */
export type EngineApiError = {
  statusCode?: number;
  body?: { code?: string; message?: string };
  message?: string;
};

export function asEngineError(err: unknown): EngineApiError | null {
  if (typeof err !== "object" || err === null) return null;
  const candidate = err as Record<string, unknown>;
  if ("statusCode" in candidate && "body" in candidate) return candidate as EngineApiError;
  return null;
}

export function engineErrorCode(err: unknown): string | null {
  const apiError = asEngineError(err);
  const code = apiError?.body?.code;
  return typeof code === "string" ? code : null;
}

export function engineErrorStatusCode(err: unknown): number | null {
  const apiError = asEngineError(err);
  return typeof apiError?.statusCode === "number" ? apiError.statusCode : null;
}

/** 沿 cause 链查找（引擎可能把钩子错误包进 APIError.cause） */
export function findCause<T>(err: unknown, predicate: (candidate: unknown) => candidate is T): T | null {
  let current: unknown = err;
  for (let depth = 0; depth < 8 && current; depth += 1) {
    if (predicate(current)) return current;
    current = (current as { cause?: unknown }).cause;
  }
  return null;
}

/**
 * 连接池等待超时（含引擎包装形态，复核 N1）：better-auth 会把 pg-pool 错误包进
 * `APIError(Failed to get session/…)` 的 `cause`——必须遍历 cause 链，否则
 * 过载路径（如 /me）拿到 500 而非 503，退避语义丢失。
 */
export function isPoolTimeoutDeep(err: unknown): boolean {
  return findCause(err, (candidate): candidate is Error => {
    return candidate instanceof Error && isPoolTimeoutError(candidate);
  }) !== null;
}

/**
 * 瞬态数据库故障（池超时 + 锁/语句超时 + 连接故障；含 cause 链，复核 N1/N2）：
 * 统一映射 503 E_UNAVAILABLE + Retry-After，绝不与「输入非法」混为一谈。
 */
export function isTransientDbErrorDeep(err: unknown): boolean {
  return findCause(err, (candidate): candidate is Error => {
    return candidate instanceof Error && isTransientDbError(candidate);
  }) !== null;
}
