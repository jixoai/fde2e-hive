import { isIP } from "node:net";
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

/**
 * IP 收口（唯一判定点，复核 F1/F2）：只接受 `node:net` 严格校验通过的合法 IPv4/IPv6；
 * 形状像 IP 但非法的值（如 `1.2.3.4.5`）一律落 null。
 * 目的：畸形值绝不允许进入 `inet` 列（否则 INSERT 抛 22P02 丢事件或炸核销事务）。
 */
export function sanitizeIp(ip: string | null | undefined): string | null {
  if (ip === null || ip === undefined) return null;
  const candidate = ip.trim();
  if (candidate.length === 0) return null;
  return isIP(candidate) === 0 ? null : candidate;
}

async function insertAuthEvent(db: Db, event: AuthEventInput, ip: string | null): Promise<void> {
  await dbQuery(
    db,
    `INSERT INTO auth_events (user_id, type, ip, user_agent, meta)
     VALUES ($1, $2, $3, $4, $5)`,
    [
      event.userId ?? null,
      event.type,
      ip,
      event.userAgent ?? null,
      JSON.stringify(event.meta ?? {}),
    ],
  );
}

/**
 * 审计写入（fail-closed，复核 F2）：
 * - ip 先经 sanitizeIp 收口；若 INSERT 仍失败，降级 `ip=NULL` 重试一次（宁可少一个字段，不可丢整行）；
 * - 重试仍失败 → **抛出**：调用方必须让该请求 fail-closed（管理员/注册路径等），
 *   禁止「审计失败仍 200」——否则攻击者可用审计故障抹掉自己的行为痕迹。
 */
export async function writeAuthEvent(db: Db, event: AuthEventInput): Promise<void> {
  const ip = sanitizeIp(event.ip);
  try {
    await insertAuthEvent(db, event, ip);
  } catch (firstErr) {
    if (ip === null) {
      console.error("[auth_events] 审计写入失败：", firstErr);
      throw firstErr;
    }
    console.error("[auth_events] 审计写入失败（降级 ip=NULL 重试一次）：", firstErr);
    try {
      await insertAuthEvent(db, event, null);
    } catch (retryErr) {
      console.error("[auth_events] 审计写入失败（重试后仍失败）：", retryErr);
      throw retryErr;
    }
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
