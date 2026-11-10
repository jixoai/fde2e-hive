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
  /** 码不可用四态统一拒绝事实（F7-7）：`meta.reason` = not_found|revoked|expired|exhausted */
  "invite.reject",
  "account.ban",
  "account.unban",
  "account.create",
  "account.sub.create",
  "capability.grant",
  "capability.revoke",
  "settings.update",
  "authz.denied",
  // 域名体系（change tenant-domains-and-site-worker）：无价格字段，只记事实与拒绝原因
  "domain.apply",
  "domain.release",
  "domain.reject",
  // 网络传输服务（change tunnel-worker-service）：通道创建/吊销事实；无价格字段
  "tunnel.channel.create",
  "tunnel.channel.revoke",
  // 公共 TURN 自助凭证（change feat-hive-turn-selfservice）：只记签发事实，无密码/明文
  "webrtc.credential.issue",
  /**
   * 我的 WebRTC 按用户限流拒绝事实（change fix-webrtc-ice-hardening）：
   * 口径对齐既有 login 限流 gate（`login.rate_limited`，meta 记 scope 等事实，无明文）。
   */
  "webrtc.credential.rate_limited",
  /**
   * API 令牌生命周期（change hive-cli §A）：只记事实与元数据（tokenId/name/scopes/expiresAt），
   * **绝不含明文 key 或其可逆片段**（design §5.2；审计 fail-closed）。
   */
  "token.create",
  "token.revoke",
  /**
   * CLI 浏览器授权（change hive-cli §5.3 路径 A）：批准/拒绝事实。meta 只含设备名/回跳主机/
   * scope 等非凭据字段；一次性 code 明文与其哈希 MUST NOT 入审计。
   */
  "cli.authorize",
  /** CLI 授权码换票事实（对象＝签发的 API 令牌元数据；无明文 token/code） */
  "cli.token.exchange",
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

/** 剔除 U+0000：JSONB/text 均拒绝 NUL（22P05）——来源＝攻击者可控的 username 等（复核 N3） */
function stripNul(value: string): string {
  return value.includes("\u0000") ? value.replaceAll("\u0000", "") : value;
}

/** meta 深度净化（NUL 剔除；深度有界防循环结构——超界原样保留，复杂对象由 JSON.stringify 定夺） */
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

/**
 * 审计写入（fail-closed，复核 F2；降级阶梯，复核 N3）：
 * - 一级：ip 经 sanitizeIp、meta/user_agent 剔除 U+0000 后写入；
 * - 二级：仍失败 → `ip=NULL` 重试一次（宁可少一个字段，不可丢整行）；
 * - 三级：再失败 → 只保「事实行」（type/user_id，丢弃 meta/UA/ip）再试一次——
 *   攻击者可控内容绝不允许让审计**整行**消失（N3：NUL username 曾致 login.fail 0 行）；
 * - 三级仍失败 → **抛出**：调用方必须 fail-closed，禁止「审计失败仍 200」。
 */
export async function writeAuthEvent(db: Db, event: AuthEventInput): Promise<void> {
  const ip = sanitizeIp(event.ip);
  const normalized: AuthEventInput = {
    type: event.type,
    userId: event.userId,
    userAgent: typeof event.userAgent === "string" ? stripNul(event.userAgent) : event.userAgent,
    meta: sanitizeMeta(event.meta ?? {}) as Record<string, unknown>,
  };
  try {
    await insertAuthEvent(db, normalized, ip);
    return;
  } catch (firstErr) {
    console.error("[auth_events] 审计写入失败（尝试降级重试）：", firstErr);
  }
  if (ip !== null) {
    try {
      await insertAuthEvent(db, normalized, null);
      return;
    } catch (retryErr) {
      console.error("[auth_events] 审计写入失败（降级 ip=NULL 后仍失败）：", retryErr);
    }
  }
  try {
    // 三级降级：丢弃全部攻击者可控字段，只保证「事实行」落库
    await insertAuthEvent(db, { type: normalized.type, userId: normalized.userId, meta: {} }, null);
    console.error("[auth_events] 审计写入已降级为仅事实行：", { type: normalized.type, userId: normalized.userId ?? null });
  } catch (factsErr) {
    console.error("[auth_events] 审计写入失败（仅事实行仍失败）：", factsErr);
    throw factsErr;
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
