import type { Context } from "hono";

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
 * IP 提取：优先 X-Forwarded-For（生产由 OpenResty 反代注入）→ X-Real-IP → socket。
 * 开发/测试直连时回退 `127.0.0.1` 仅用于限流分桶，不作为安全依据。
 */
export function clientIp(c: Context): string {
  const xff = c.req.header("x-forwarded-for");
  if (xff) {
    const first = xff.split(",")[0]?.trim();
    if (first) return first;
  }
  const real = c.req.header("x-real-ip");
  if (real?.trim()) return real.trim();
  const env = c.env as { incoming?: { socket?: { remoteAddress?: string } } } | undefined;
  return env?.incoming?.socket?.remoteAddress ?? "127.0.0.1";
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
