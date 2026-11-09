import { dbQuery, type Db } from "../db/pool.ts";

/**
 * tunnel_events 审计（append-only；无价格字段）。
 * 事件类型：tunnel.channel.create/revoke/expire/reject、tunnel.plugin.reject。
 * meta 只允许放 channelId/fqdn/op/reason/actorId 等非敏感事实——
 * **绝不允许**放通道令牌明文或 frps 全局 token。
 */
export const TUNNEL_EVENT_TYPES = [
  "tunnel.channel.create",
  "tunnel.channel.revoke",
  "tunnel.channel.expire",
  "tunnel.channel.reject",
  "tunnel.plugin.reject",
] as const;

export type TunnelEventType = (typeof TUNNEL_EVENT_TYPES)[number];

export type TunnelEventInput = {
  type: TunnelEventType;
  channelId?: string | null;
  userId?: string | null;
  meta?: Record<string, unknown>;
};

function stripNul(value: string): string {
  return value.includes("\u0000") ? value.replaceAll("\u0000", "") : value;
}

function sanitizeMeta(value: unknown, depth = 0): unknown {
  if (typeof value === "string") return stripNul(value);
  if (depth >= 6 || value === null || typeof value !== "object") return value;
  if (value instanceof Date) return value;
  if (Array.isArray(value)) return value.map((item) => sanitizeMeta(item, depth + 1));
  const out: Record<string, unknown> = {};
  for (const [key, item] of Object.entries(value as Record<string, unknown>)) {
    out[stripNul(key)] = sanitizeMeta(item, depth + 1);
  }
  return out;
}

/** 审计写入（fail-closed：调用方决定失败语义；本函数只负责落库） */
export async function writeTunnelEvent(db: Db, event: TunnelEventInput): Promise<void> {
  await dbQuery(
    db,
    `INSERT INTO tunnel_events (channel_id, user_id, type, meta) VALUES ($1, $2, $3, $4)`,
    [
      event.channelId ?? null,
      event.userId ?? null,
      event.type,
      JSON.stringify(sanitizeMeta(event.meta ?? {})),
    ],
  );
}

export async function countTunnelEvents(
  db: Db,
  type: TunnelEventType,
  channelId?: string,
): Promise<number> {
  const rows = channelId
    ? await dbQuery<{ n: string }>(
        db,
        "SELECT count(*)::text AS n FROM tunnel_events WHERE type = $1 AND channel_id = $2",
        [type, channelId],
      )
    : await dbQuery<{ n: string }>(db, "SELECT count(*)::text AS n FROM tunnel_events WHERE type = $1", [
        type,
      ]);
  return Number(rows[0]?.n ?? "0");
}
