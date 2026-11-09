import { randomUUID } from "node:crypto";
import { buildSiteFqdn, tunnelProxyName, tunnelSubdomain } from "@fde2e-hive/shared";
import type { Pool } from "pg";
import type { TunnelWorkerConfig } from "../config.ts";
import { dbQuery, withTransaction, type Db } from "../db/pool.ts";
import { writeTunnelEvent } from "./audit.ts";
import { SiteWorkerRequestError, type SiteWorkerClient } from "./siteWorker.ts";
import { generateChannelToken, hashChannelToken } from "./tokens.ts";

export type ChannelStatus = "active" | "revoked" | "expired";

export type ChannelRow = {
  id: string;
  userId: string;
  username: string;
  slug: string;
  subdomain: string;
  proxyName: string;
  fqdn: string;
  tokenHash: string;
  targetHost: string;
  targetPort: number;
  status: ChannelStatus;
  expiresAt: Date;
  createdAt: Date;
  revokedAt: Date | null;
  revokedBy: string | null;
};

export type ChannelDto = {
  id: string;
  userId: string;
  username: string;
  slug: string;
  subdomain: string;
  proxyName: string;
  fqdn: string;
  url: string;
  targetHost: string;
  targetPort: number;
  status: ChannelStatus;
  expiresAt: string;
  createdAt: string;
  revokedAt: string | null;
};

const CHANNEL_COLUMNS = `id, user_id AS "userId", username, slug, subdomain,
  proxy_name AS "proxyName", fqdn, token_hash AS "tokenHash",
  target_host AS "targetHost", target_port AS "targetPort", status,
  expires_at AS "expiresAt", created_at AS "createdAt",
  revoked_at AS "revokedAt", revoked_by AS "revokedBy"`;

export function toChannelDto(row: ChannelRow): ChannelDto {
  const effectiveStatus: ChannelStatus =
    row.status === "active" && row.expiresAt.getTime() <= Date.now() ? "expired" : row.status;
  return {
    id: row.id,
    userId: row.userId,
    username: row.username,
    slug: row.slug,
    subdomain: row.subdomain,
    proxyName: row.proxyName,
    fqdn: row.fqdn,
    url: `https://${row.fqdn}`,
    targetHost: row.targetHost,
    targetPort: Number(row.targetPort),
    status: effectiveStatus,
    expiresAt: row.expiresAt.toISOString(),
    createdAt: row.createdAt.toISOString(),
    revokedAt: row.revokedAt ? row.revokedAt.toISOString() : null,
  };
}

export class TunnelQuotaError extends Error {
  readonly quota: "active" | "daily";
  readonly limit: number;
  readonly used: number;

  constructor(quota: "active" | "daily", limit: number, used: number) {
    super(quota === "active" ? "通道数量已达上限" : "今日创建次数已达上限");
    this.name = "TunnelQuotaError";
    this.quota = quota;
    this.limit = limit;
    this.used = used;
  }
}

export class TunnelConflictError extends Error {
  readonly fqdn: string;

  constructor(fqdn: string, message = "该域名已被通道或其他站点占用") {
    super(message);
    this.name = "TunnelConflictError";
    this.fqdn = fqdn;
  }
}

export type CreateChannelParams = {
  userId: string;
  username: string;
  slug: string;
  targetHost: string;
  targetPort: number;
  actorId: string | null;
  expiresInDays: number;
};

export type CreateChannelResult = { channel: ChannelDto; token: string };

export type ChannelDeps = {
  pool: Pool;
  siteWorker: SiteWorkerClient;
  config: Pick<TunnelWorkerConfig, "frpsVhostUrl" | "maxActiveChannels" | "dailyCreateLimit">;
};

const DAY_MS = 24 * 60 * 60 * 1000;

async function countActive(db: Db, userId: string): Promise<number> {
  const rows = await dbQuery<{ n: string }>(
    db,
    `SELECT count(*)::text AS n FROM tunnel_channels
     WHERE user_id = $1 AND status = 'active' AND expires_at > now()`,
    [userId],
  );
  return Number(rows[0]?.n ?? "0");
}

async function countCreatedSince(db: Db, userId: string, sinceMs: number): Promise<number> {
  const rows = await dbQuery<{ n: string }>(
    db,
    `SELECT count(*)::text AS n FROM tunnel_channels
     WHERE user_id = $1 AND created_at >= $2`,
    [userId, new Date(Date.now() - sinceMs)],
  );
  return Number(rows[0]?.n ?? "0");
}

function mapSiteWorkerError(err: unknown, fqdn: string): unknown {
  if (err instanceof SiteWorkerRequestError && err.code === "E_ROUTE_CONFLICT") {
    return new TunnelConflictError(fqdn, "该域名在网关侧已存在其他路由");
  }
  return err;
}

/**
 * 创建通道（§3.2）：
 * 1) 快速预检配额；2) **先**建 site.worker channel 路由；3) 事务内 advisory lock 重查
 * 配额并插入通道行 + create 审计；任一步失败都撤销路由/行（fail-closed）。
 */
export async function createChannel(
  deps: ChannelDeps,
  params: CreateChannelParams,
): Promise<CreateChannelResult> {
  const id = randomUUID();
  const token = generateChannelToken();
  const tokenHash = hashChannelToken(token);
  const subdomain = tunnelSubdomain(params.slug, params.username);
  const fqdn = buildSiteFqdn(params.slug, params.username);
  const proxyName = tunnelProxyName(id);
  const expiresAt = new Date(Date.now() + params.expiresInDays * DAY_MS);

  const activeBefore = await countActive(deps.pool, params.userId);
  if (activeBefore >= deps.config.maxActiveChannels) {
    throw new TunnelQuotaError("active", deps.config.maxActiveChannels, activeBefore);
  }
  const dailyBefore = await countCreatedSince(deps.pool, params.userId, DAY_MS);
  if (dailyBefore >= deps.config.dailyCreateLimit) {
    throw new TunnelQuotaError("daily", deps.config.dailyCreateLimit, dailyBefore);
  }

  let routeCreated = false;
  try {
    await deps.siteWorker.upsertRoute({
      host: fqdn,
      targetKind: "channel",
      target: deps.config.frpsVhostUrl,
      // 用通道 id 作 domainId：site.worker 的冲突检测/对账都以非空 domainId 为边界，
      // 避免覆盖其他来源的 active 路由（user_domains 的 domainId 不会等于通道 id）。
      domainId: id,
    });
    routeCreated = true;
  } catch (err) {
    throw mapSiteWorkerError(err, fqdn);
  }

  try {
    const row = await withTransaction(deps.pool, async (client) => {
      await client.query("SELECT pg_advisory_xact_lock(hashtext($1::text))", [params.userId]);
      const activeNow = await countActive(client, params.userId);
      if (activeNow >= deps.config.maxActiveChannels) {
        throw new TunnelQuotaError("active", deps.config.maxActiveChannels, activeNow);
      }
      const dailyNow = await countCreatedSince(client, params.userId, DAY_MS);
      if (dailyNow >= deps.config.dailyCreateLimit) {
        throw new TunnelQuotaError("daily", deps.config.dailyCreateLimit, dailyNow);
      }
      const rows = await dbQuery<ChannelRow>(
        client,
        `INSERT INTO tunnel_channels
           (id, user_id, username, slug, subdomain, proxy_name, fqdn, token_hash,
            target_host, target_port, expires_at)
         VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
         RETURNING ${CHANNEL_COLUMNS}`,
        [
          id,
          params.userId,
          params.username,
          params.slug,
          subdomain,
          proxyName,
          fqdn,
          tokenHash,
          params.targetHost,
          params.targetPort,
          expiresAt,
        ],
      );
      const channel = rows[0];
      if (!channel) throw new Error("通道写入失败");
      await writeTunnelEvent(client, {
        type: "tunnel.channel.create",
        channelId: id,
        userId: params.userId,
        meta: {
          channelId: id,
          fqdn,
          slug: params.slug,
          username: params.username,
          proxyName,
          targetHost: params.targetHost,
          targetPort: params.targetPort,
          actorId: params.actorId,
        },
      });
      return channel;
    });
    return { channel: toChannelDto(row), token };
  } catch (err) {
    if (routeCreated) {
      await deps.siteWorker.revokeRoute(fqdn).catch((cleanupError: unknown) => {
        console.error("[tunnel-worker] 创建失败后撤销路由失败（需人工对账）：", cleanupError);
      });
    }
    if (err instanceof TunnelQuotaError) throw err;
    if ((err as { code?: unknown }).code === "23505") throw new TunnelConflictError(fqdn);
    throw err;
  }
}

export async function getChannelById(pool: Db, id: string): Promise<ChannelRow | null> {
  const rows = await dbQuery<ChannelRow>(pool, `SELECT ${CHANNEL_COLUMNS} FROM tunnel_channels WHERE id = $1`, [
    id,
  ]);
  return rows[0] ?? null;
}

export async function listChannels(
  pool: Db,
  filters: { userId?: string | null; status?: ChannelStatus | null },
): Promise<ChannelRow[]> {
  const where: string[] = [];
  const params: unknown[] = [];
  if (filters.userId) {
    params.push(filters.userId);
    where.push(`user_id = $${params.length}`);
  }
  if (filters.status === "active") {
    where.push(`status = 'active' AND expires_at > now()`);
  } else if (filters.status === "expired") {
    where.push(`(status = 'expired' OR (status = 'active' AND expires_at <= now()))`);
  } else if (filters.status === "revoked") {
    where.push(`status = 'revoked'`);
  }
  const whereSql = where.length > 0 ? `WHERE ${where.join(" AND ")}` : "";
  return dbQuery<ChannelRow>(
    pool,
    `SELECT ${CHANNEL_COLUMNS} FROM tunnel_channels ${whereSql}
     ORDER BY created_at DESC, id DESC`,
    params,
  );
}

export type RevokeResult = { channel: ChannelDto | null; revoked: boolean };

/**
 * 吊销通道（幂等）：先吊销 site.worker 路由（失败则不动 DB），再事务更新状态+审计；
 * DB 失败时尽力重建路由（不留「网关已断、DB 仍 active」）。
 */
export async function revokeChannel(
  deps: ChannelDeps,
  input: { id: string; actorId: string | null; reason?: string | null },
): Promise<RevokeResult> {
  const existing = await getChannelById(deps.pool, input.id);
  if (!existing) return { channel: null, revoked: false };
  if (existing.status !== "active") {
    return { channel: toChannelDto(existing), revoked: false };
  }

  await deps.siteWorker.revokeRoute(existing.fqdn);

  try {
    const updated = await withTransaction(deps.pool, async (client) => {
      const rows = await dbQuery<ChannelRow>(
        client,
        `UPDATE tunnel_channels
         SET status = 'revoked', revoked_at = now(), revoked_by = $2, updated_at = now()
         WHERE id = $1 AND status = 'active'
         RETURNING ${CHANNEL_COLUMNS}`,
        [input.id, input.actorId],
      );
      const channel = rows[0];
      if (!channel) return null;
      await writeTunnelEvent(client, {
        type: "tunnel.channel.revoke",
        channelId: input.id,
        userId: existing.userId,
        meta: {
          channelId: input.id,
          fqdn: existing.fqdn,
          actorId: input.actorId,
          ...(input.reason ? { reason: input.reason } : {}),
        },
      });
      return channel;
    });
    if (updated) return { channel: toChannelDto(updated), revoked: true };
    const latest = await getChannelById(deps.pool, input.id);
    return { channel: latest ? toChannelDto(latest) : null, revoked: false };
  } catch (err) {
    await deps.siteWorker
      .upsertRoute({
        host: existing.fqdn,
        targetKind: "channel",
        target: deps.config.frpsVhostUrl,
        domainId: existing.id,
      })
      .catch((restoreError: unknown) => {
        console.error("[tunnel-worker] 吊销失败后恢复路由失败（需人工对账）：", restoreError);
      });
    throw err;
  }
}

/**
 * 过期回收（§3.3）：先吊销 site.worker 路由，再置 expired + 审计；
 * 路由吊销失败保留 active 等下一轮（不制造「已过期但仍转发」）。
 */
export async function reapExpiredChannels(
  deps: ChannelDeps,
  scope: { userId?: string | null } = {},
): Promise<number> {
  const params: unknown[] = [];
  let userFilter = "";
  if (scope.userId) {
    params.push(scope.userId);
    userFilter = `AND user_id = $${params.length}`;
  }
  const rows = await dbQuery<{ id: string; fqdn: string; userId: string }>(
    deps.pool,
    `SELECT id, fqdn, user_id AS "userId" FROM tunnel_channels
     WHERE status = 'active' AND expires_at <= now() ${userFilter}
     ORDER BY expires_at ASC LIMIT 100`,
    params,
  );
  let expired = 0;
  for (const row of rows) {
    try {
      await deps.siteWorker.revokeRoute(row.fqdn);
    } catch (err) {
      console.error("[tunnel-worker] 过期回收吊销路由失败（保留 active 重试）：", row.fqdn, err);
      continue;
    }
    try {
      const changed = await withTransaction(deps.pool, async (client) => {
        const updated = await dbQuery<{ id: string }>(
          client,
          `UPDATE tunnel_channels SET status = 'expired', updated_at = now()
           WHERE id = $1 AND status = 'active' AND expires_at <= now() RETURNING id`,
          [row.id],
        );
        if (updated.length === 0) return false;
        await writeTunnelEvent(client, {
          type: "tunnel.channel.expire",
          channelId: row.id,
          userId: row.userId,
          meta: { channelId: row.id, fqdn: row.fqdn },
        });
        return true;
      });
      if (changed) expired += 1;
    } catch (err) {
      console.error("[tunnel-worker] 过期回收更新失败（需人工对账）：", row.fqdn, err);
    }
  }
  return expired;
}
