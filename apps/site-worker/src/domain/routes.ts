import type { Pool } from "pg";
import { withTransaction, type Db } from "../db/pool.ts";
import type { TargetKind } from "@fde2e-hive/shared";

export type SiteRouteRow = {
  host: string;
  targetKind: TargetKind;
  target: string;
  status: "active" | "revoked";
  version: number;
  domainId: string | null;
  createdAt: Date;
  updatedAt: Date;
  revokedAt: Date | null;
};

export type SiteRouteDto = {
  host: string;
  targetKind: TargetKind;
  target: string;
  status: "active" | "revoked";
  version: number;
  domainId: string | null;
  createdAt: string;
  updatedAt: string;
  revokedAt: string | null;
};

const ROUTE_COLUMNS = `host, target_kind AS "targetKind", target, status, version,
  domain_id AS "domainId", created_at AS "createdAt", updated_at AS "updatedAt",
  revoked_at AS "revokedAt"`;

export function toRouteDto(row: SiteRouteRow): SiteRouteDto {
  return {
    host: row.host,
    targetKind: row.targetKind,
    target: row.target,
    status: row.status,
    version: Number(row.version),
    domainId: row.domainId,
    createdAt: row.createdAt.toISOString(),
    updatedAt: row.updatedAt.toISOString(),
    revokedAt: row.revokedAt ? row.revokedAt.toISOString() : null,
  };
}

export class RouteConflictError extends Error {
  readonly host: string;
  readonly existingDomainId: string | null;

  constructor(host: string, existingDomainId: string | null) {
    super("路由与已有注册冲突");
    this.name = "RouteConflictError";
    this.host = host;
    this.existingDomainId = existingDomainId;
  }
}

export type UpsertRouteInput = {
  host: string;
  targetKind: TargetKind;
  target: string;
  domainId: string | null;
  replace?: boolean;
};

export type MutateContext = { ip: string | null };

type CacheEntry = { value: SiteRouteRow | null; expiresAt: number };

/**
 * 路由存储 + 内存缓存（热更新语义：本实例写后立即失效；其他实例最迟 TTL 生效）。
 * 负缓存（null）与正缓存同 TTL，避免未注册域名每个请求都打库。
 */
export class RouteStore {
  private readonly cache = new Map<string, CacheEntry>();
  private readonly pool: Pool;
  private readonly ttlMs: number;

  constructor(pool: Pool, ttlMs: number) {
    this.pool = pool;
    this.ttlMs = ttlMs;
  }

  private cacheGet(host: string): { hit: true; value: SiteRouteRow | null } | { hit: false } {
    if (this.ttlMs <= 0) return { hit: false };
    const entry = this.cache.get(host);
    if (!entry) return { hit: false };
    if (entry.expiresAt <= Date.now()) {
      this.cache.delete(host);
      return { hit: false };
    }
    return { hit: true, value: entry.value };
  }

  private cacheSet(host: string, value: SiteRouteRow | null): void {
    if (this.ttlMs <= 0) return;
    this.cache.set(host, { value, expiresAt: Date.now() + this.ttlMs });
  }

  invalidate(host: string): void {
    this.cache.delete(host);
  }

  async getActive(host: string): Promise<SiteRouteRow | null> {
    const cached = this.cacheGet(host);
    if (cached.hit) return cached.value;
    const rows = await this.queryRoutes(
      this.pool,
      `SELECT ${ROUTE_COLUMNS} FROM site_routes WHERE host = $1 AND status = 'active'`,
      [host],
    );
    const route = rows[0] ?? null;
    this.cacheSet(host, route);
    return route;
  }

  async upsert(
    input: UpsertRouteInput,
    context: MutateContext,
  ): Promise<{ route: SiteRouteRow; created: boolean; changed: boolean }> {
    let result: { route: SiteRouteRow; created: boolean; changed: boolean };
    try {
      result = await this.upsertInTransaction(input, context);
    } catch (err) {
      if (err instanceof RouteConflictError) {
        // 冲突会回滚事务：审计必须在事务外落（否则随回滚丢失）
        await this.recordEvent({
          host: input.host,
          type: "route.conflict",
          ip: context.ip,
          meta: { existingDomainId: err.existingDomainId, domainId: input.domainId },
        });
      }
      throw err;
    }
    this.invalidate(input.host);
    return result;
  }

  private async upsertInTransaction(
    input: UpsertRouteInput,
    context: MutateContext,
  ): Promise<{ route: SiteRouteRow; created: boolean; changed: boolean }> {
    return withTransaction(this.pool, async (client) => {
      const existingRows = await this.queryRoutes(
        client,
        `SELECT ${ROUTE_COLUMNS} FROM site_routes WHERE host = $1 FOR UPDATE`,
        [input.host],
      );
      const existing = existingRows[0] ?? null;

      if (existing) {
        const conflict =
          existing.status === "active" &&
          existing.domainId !== null &&
          input.domainId !== null &&
          existing.domainId !== input.domainId;
        if (conflict && !input.replace) {
          throw new RouteConflictError(input.host, existing.domainId);
        }
        const unchanged =
          existing.status === "active" &&
          existing.targetKind === input.targetKind &&
          existing.target === input.target &&
          existing.domainId === input.domainId;
        if (unchanged) {
          return { route: existing, created: false, changed: false };
        }
        const updatedRows = await this.queryRoutes(
          client,
          `UPDATE site_routes
           SET target_kind = $2, target = $3, domain_id = $4, status = 'active',
               version = version + 1, updated_at = now(), revoked_at = NULL
           WHERE host = $1
           RETURNING ${ROUTE_COLUMNS}`,
          [input.host, input.targetKind, input.target, input.domainId],
        );
        const route = updatedRows[0];
        if (!route) throw new Error("路由更新失败");
        await this.insertEvent(client, {
          host: input.host,
          type: "route.update",
          ip: context.ip,
          meta: {
            version: route.version,
            targetKind: route.targetKind,
            domainId: route.domainId,
          },
        });
        return { route, created: false, changed: true };
      }

      const insertedRows = await this.queryRoutes(
        client,
        `INSERT INTO site_routes (host, target_kind, target, domain_id)
         VALUES ($1, $2, $3, $4) RETURNING ${ROUTE_COLUMNS}`,
        [input.host, input.targetKind, input.target, input.domainId],
      );
      const route = insertedRows[0];
      if (!route) throw new Error("路由写入失败");
      await this.insertEvent(client, {
        host: input.host,
        type: "route.create",
        ip: context.ip,
        meta: { version: route.version, targetKind: route.targetKind, domainId: route.domainId },
      });
      return { route, created: true, changed: true };
    });
  }

  async revoke(
    host: string,
    context: MutateContext,
  ): Promise<{ route: SiteRouteRow | null; revoked: boolean }> {
    const result = await withTransaction(this.pool, async (client) => {
      const rows = await this.queryRoutes(
        client,
        `SELECT ${ROUTE_COLUMNS} FROM site_routes WHERE host = $1 FOR UPDATE`,
        [host],
      );
      const existing = rows[0] ?? null;
      if (!existing) return { route: null, revoked: false };
      if (existing.status === "revoked") return { route: existing, revoked: false };
      const updatedRows = await this.queryRoutes(
        client,
        `UPDATE site_routes SET status = 'revoked', version = version + 1,
                updated_at = now(), revoked_at = now()
         WHERE host = $1 RETURNING ${ROUTE_COLUMNS}`,
        [host],
      );
      const route = updatedRows[0];
      if (!route) throw new Error("路由吊销失败");
      await this.insertEvent(client, {
        host,
        type: "route.revoke",
        ip: context.ip,
        meta: { version: route.version, domainId: route.domainId },
      });
      return { route, revoked: true };
    });
    this.invalidate(host);
    return result;
  }

  async list(filters: {
    status?: "active" | "revoked";
    host?: string;
    domainId?: string;
    limit: number;
    offset: number;
  }): Promise<{ total: number; items: SiteRouteRow[] }> {
    const where: string[] = [];
    const params: unknown[] = [];
    if (filters.status) {
      params.push(filters.status);
      where.push(`status = $${params.length}`);
    }
    if (filters.host) {
      params.push(filters.host);
      where.push(`host = $${params.length}`);
    }
    if (filters.domainId) {
      params.push(filters.domainId);
      where.push(`domain_id = $${params.length}`);
    }
    const whereSql = where.length > 0 ? `WHERE ${where.join(" AND ")}` : "";
    const totalRows = await this.pool.query<{ n: string }>(
      `SELECT count(*)::text AS n FROM site_routes ${whereSql}`,
      params,
    );
    const rows = await this.queryRoutes(
      this.pool,
      `SELECT ${ROUTE_COLUMNS} FROM site_routes ${whereSql}
       ORDER BY updated_at DESC, host LIMIT $${params.length + 1} OFFSET $${params.length + 2}`,
      [...params, filters.limit, filters.offset],
    );
    return { total: Number(totalRows.rows[0]?.n ?? "0"), items: rows };
  }

  /** 网关错误审计（best-effort：写失败只告警，不阻断请求） */
  async recordEvent(event: {
    host: string | null;
    type: string;
    ip: string | null;
    meta?: Record<string, unknown>;
  }): Promise<void> {
    try {
      await this.insertEvent(this.pool, event);
    } catch (err) {
      console.error("[site-worker] 事件审计写入失败：", err);
    }
  }

  private async queryRoutes(db: Db, text: string, values: unknown[]): Promise<SiteRouteRow[]> {
    const result = await db.query<SiteRouteRow>(text, values);
    return result.rows;
  }

  private async insertEvent(
    db: Db,
    event: { host: string | null; type: string; ip: string | null; meta?: Record<string, unknown> },
  ): Promise<void> {
    await db.query(
      `INSERT INTO site_route_events (host, type, ip, meta) VALUES ($1, $2, $3, $4)`,
      [event.host, event.type, event.ip, JSON.stringify(event.meta ?? {})],
    );
  }
}
