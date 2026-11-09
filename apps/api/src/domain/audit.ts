import { dbQuery, type Db } from "../db/pool.ts";

/**
 * auth_events 审计（design §2.3；append-only）。
 * 事件类型全集见 design §2.3；`authz.denied` 为本实现为「非 admin 越权拒绝需审计」
 * （spec：非 admin 调用 /api/admin/* → 403 且记审计）追加的类型（原列表未含拒绝类事件）。
 */
export const AUTH_EVENT_TYPES = [
  "register.open",
  "register.invite",
  "register.internal",
  "login.ok",
  "login.fail",
  "login.rate_limited",
  "logout",
  "password.change",
  "password.reset",
  "invite.create",
  "invite.revoke",
  "invite.redeem",
  "account.ban",
  "account.unban",
  "account.create",
  "capability.grant",
  "capability.revoke",
  "settings.update",
  "authz.denied",
] as const;

export type AuthEventType = (typeof AUTH_EVENT_TYPES)[number];

export type AuthEventInput = {
  type: AuthEventType;
  userId?: string | null;
  ip?: string | null;
  userAgent?: string | null;
  meta?: Record<string, unknown>;
};

const IP_SHAPE = /^[0-9a-fA-F:.]{2,45}$/;

/** inet 列只接受形状合法的地址；其余（伪造/畸形 XFF）落 null，不得因审计写入失败中断主流程 */
export function sanitizeIp(ip: string | null | undefined): string | null {
  if (!ip) return null;
  const candidate = ip.trim();
  if (!IP_SHAPE.test(candidate)) return null;
  return candidate;
}

/** 审计写入：任何失败只记录到 stderr，绝不影响认证主流程；调用方 await 以保证测试可见 */
export async function writeAuthEvent(db: Db, event: AuthEventInput): Promise<void> {
  try {
    await dbQuery(
      db,
      `INSERT INTO auth_events (user_id, type, ip, user_agent, meta)
       VALUES ($1, $2, $3, $4, $5)`,
      [
        event.userId ?? null,
        event.type,
        sanitizeIp(event.ip),
        event.userAgent ?? null,
        JSON.stringify(event.meta ?? {}),
      ],
    );
  } catch (err) {
    console.error("[auth_events] 审计写入失败：", err);
  }
}

export async function countAuthEvents(db: Db, type: AuthEventType, userId?: string): Promise<number> {
  const rows = userId
    ? await dbQuery<{ n: string }>(
        db,
        "SELECT count(*)::text AS n FROM auth_events WHERE type = $1 AND user_id = $2",
        [type, userId],
      )
    : await dbQuery<{ n: string }>(db, "SELECT count(*)::text AS n FROM auth_events WHERE type = $1", [
        type,
      ]);
  return Number(rows[0]?.n ?? "0");
}
