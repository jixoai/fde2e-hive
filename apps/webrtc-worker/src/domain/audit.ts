import { isIP } from "node:net";
import { dbQuery, type Db } from "../db/pool.ts";

/**
 * WebRTC 控制面审计（`webrtc_events`，append-only）。
 * 纪律：绝不写 password / credential / TURN_SECRET / SERVICE_SECRET / 签名原文。
 */
export const WEBRTC_EVENT_TYPES = [
  "turn.credential.issue",
  "turn.credential.denied",
  "turn.quota.update",
  "turn.account.ban",
  "turn.account.unban",
] as const;

export type WebrtcEventType = (typeof WEBRTC_EVENT_TYPES)[number];

export type WebrtcEventInput = {
  type: WebrtcEventType;
  accountId?: string | null;
  service?: string | null;
  ip?: string | null;
  meta?: Record<string, unknown>;
};

/** IP 收口：只接受合法 IPv4/IPv6；畸形值一律 NULL（同 hive 纪律，防 inet 写入炸事务）。 */
export function sanitizeIp(ip: string | null | undefined): string | null {
  if (ip === null || ip === undefined) return null;
  const candidate = ip.trim();
  if (candidate.length === 0) return null;
  return isIP(candidate) === 0 ? null : candidate;
}

/** 剔除 U+0000（JSONB 拒绝 NUL） */
function stripNul(value: string): string {
  return value.includes("\u0000") ? value.replaceAll("\u0000", "") : value;
}

function sanitizeMeta(value: unknown, depth = 0): unknown {
  if (typeof value === "string") return stripNul(value);
  if (depth >= 8 || value === null || typeof value !== "object") return value;
  if (value instanceof Date) return value;
  if (Array.isArray(value)) return value.map((item) => sanitizeMeta(item, depth + 1));
  const out: Record<string, unknown> = {};
  for (const [key, item] of Object.entries(value as Record<string, unknown>)) {
    out[stripNul(key)] = sanitizeMeta(item, depth + 1);
  }
  return out;
}

export async function insertWebrtcEvent(
  db: Db,
  event: WebrtcEventInput,
  ip: string | null,
): Promise<void> {
  await dbQuery(
    db,
    `INSERT INTO webrtc_events (type, account_id, service, ip, meta)
     VALUES ($1, $2, $3, $4, $5)`,
    [
      event.type,
      event.accountId ?? null,
      event.service ?? null,
      ip,
      JSON.stringify(sanitizeMeta(event.meta ?? {})),
    ],
  );
}

/** 事务内审计（fail-closed；拒绝事件喜欢用 best-effort 版本见下） */
export async function writeWebrtcEvent(db: Db, event: WebrtcEventInput): Promise<void> {
  await insertWebrtcEvent(db, event, sanitizeIp(event.ip));
}

/** 拒绝/观测事件：失败只告警，不把 429/403 变成 500。 */
export async function writeWebrtcEventBestEffort(
  db: Db,
  event: WebrtcEventInput,
): Promise<void> {
  try {
    await writeWebrtcEvent(db, event);
  } catch (err) {
    console.error("[webrtc_events] 审计写入失败（best-effort）：", err);
  }
}
