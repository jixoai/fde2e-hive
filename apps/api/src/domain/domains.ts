import { dbQuery, type Db } from "../db/pool.ts";

/** 租户域名行（user_domains；价格永不入 schema） */
export type DomainRow = {
  id: string;
  userId: string;
  username: string | null;
  serviceSlug: string;
  fqdn: string;
  targetKind: "channel" | "upstream";
  target: string;
  status: "active" | "released";
  createdBy: string | null;
  createdAt: Date;
  releasedAt: Date | null;
  releasedBy: string | null;
};

const DOMAIN_COLUMNS = `d.id, d.user_id AS "userId", u.username, d.service_slug AS "serviceSlug",
  d.fqdn, d.target_kind AS "targetKind", d.target, d.status, d.created_by AS "createdBy",
  d.created_at AS "createdAt", d.released_at AS "releasedAt", d.released_by AS "releasedBy"`;

const DOMAIN_FROM = `FROM user_domains d LEFT JOIN "user" u ON u.id = d.user_id`;

export async function getDomainById(db: Db, id: string): Promise<DomainRow | null> {
  const rows = await dbQuery<DomainRow>(db, `SELECT ${DOMAIN_COLUMNS} ${DOMAIN_FROM} WHERE d.id = $1`, [
    id,
  ]);
  return rows[0] ?? null;
}

export async function findActiveDomainByFqdn(db: Db, fqdn: string): Promise<DomainRow | null> {
  const rows = await dbQuery<DomainRow>(
    db,
    `SELECT ${DOMAIN_COLUMNS} ${DOMAIN_FROM} WHERE d.fqdn = $1 AND d.status = 'active'`,
    [fqdn],
  );
  return rows[0] ?? null;
}

/** 最近一次释放（冷却期判定用；无释放历史返回 null） */
export async function findLatestReleasedDomain(
  db: Db,
  fqdn: string,
): Promise<DomainRow | null> {
  const rows = await dbQuery<DomainRow>(
    db,
    `SELECT ${DOMAIN_COLUMNS} ${DOMAIN_FROM}
     WHERE d.fqdn = $1 AND d.status = 'released' AND d.released_at IS NOT NULL
     ORDER BY d.released_at DESC LIMIT 1`,
    [fqdn],
  );
  return rows[0] ?? null;
}

export type DomainListPage = { total: number; items: DomainRow[] };

export async function listDomains(
  db: Db,
  opts: {
    page: number;
    pageSize: number;
    /** 普通账号强制自身；admin 不传＝全库 */
    userId?: string | null;
    status?: "active" | "released" | null;
  },
): Promise<DomainListPage> {
  const page = Math.max(1, opts.page);
  const pageSize = Math.min(100, Math.max(1, opts.pageSize));
  const where: string[] = [];
  const params: unknown[] = [];
  if (opts.userId) {
    params.push(opts.userId);
    where.push(`d.user_id = $${params.length}`);
  }
  if (opts.status) {
    params.push(opts.status);
    where.push(`d.status = $${params.length}`);
  }
  const whereSql = where.length > 0 ? `WHERE ${where.join(" AND ")}` : "";
  const totalRows = await dbQuery<{ n: string }>(
    db,
    `SELECT count(*)::text AS n FROM user_domains d ${whereSql}`,
    params,
  );
  const rows = await dbQuery<DomainRow>(
    db,
    `SELECT ${DOMAIN_COLUMNS} ${DOMAIN_FROM} ${whereSql}
     ORDER BY d.created_at DESC, d.id DESC
     LIMIT $${params.length + 1} OFFSET $${params.length + 2}`,
    [...params, pageSize, (page - 1) * pageSize],
  );
  return { total: Number(totalRows[0]?.n ?? "0"), items: rows };
}

export async function insertDomain(
  db: Db,
  input: {
    userId: string;
    serviceSlug: string;
    fqdn: string;
    targetKind: "channel" | "upstream";
    target: string;
    createdBy: string;
  },
): Promise<DomainRow> {
  const rows = await dbQuery<{ id: string }>(
    db,
    `INSERT INTO user_domains (user_id, service_slug, fqdn, target_kind, target, created_by)
     VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
    [input.userId, input.serviceSlug, input.fqdn, input.targetKind, input.target, input.createdBy],
  );
  const id = rows[0]?.id;
  if (!id) throw new Error("域名写入失败");
  const created = await getDomainById(db, id);
  if (!created) throw new Error("域名写入后读取失败");
  return created;
}

/** 标记释放（仅 active → released；返回更新后的行，并发下已被释放返回 null） */
export async function markDomainReleased(
  db: Db,
  input: { id: string; releasedBy: string },
): Promise<DomainRow | null> {
  const rows = await dbQuery<{ id: string }>(
    db,
    `UPDATE user_domains SET status = 'released', released_at = now(), released_by = $2
     WHERE id = $1 AND status = 'active' RETURNING id`,
    [input.id, input.releasedBy],
  );
  if (rows.length === 0) return null;
  return getDomainById(db, input.id);
}

/** 释放回滚（同步/审计失败时恢复 active，清释放字段） */
export async function revertDomainRelease(db: Db, id: string): Promise<void> {
  await dbQuery(
    db,
    `UPDATE user_domains SET status = 'active', released_at = NULL, released_by = NULL
     WHERE id = $1 AND status = 'released'`,
    [id],
  );
}

export async function deleteDomain(db: Db, id: string): Promise<void> {
  await dbQuery(db, `DELETE FROM user_domains WHERE id = $1`, [id]);
}

/** 冷却截止时间（releasedAt + cooldownDays；已过冷却返回 null） */
export function domainCooldownUntil(
  releasedAt: Date | null,
  cooldownDays: number,
  now: Date = new Date(),
): Date | null {
  if (!releasedAt || cooldownDays <= 0) return null;
  const until = new Date(releasedAt.getTime() + cooldownDays * 24 * 60 * 60 * 1000);
  return until.getTime() > now.getTime() ? until : null;
}

export type DomainDto = {
  id: string;
  userId: string;
  username: string | null;
  serviceSlug: string;
  fqdn: string;
  url: string;
  targetKind: "channel" | "upstream";
  target: string;
  status: "active" | "released";
  createdAt: string;
  releasedAt: string | null;
  cooldownUntil: string | null;
};

export function toDomainDto(row: DomainRow, cooldownDays: number): DomainDto {
  return {
    id: row.id,
    userId: row.userId,
    username: row.username,
    serviceSlug: row.serviceSlug,
    fqdn: row.fqdn,
    url: `https://${row.fqdn}`,
    targetKind: row.targetKind,
    target: row.target,
    status: row.status,
    createdAt: row.createdAt.toISOString(),
    releasedAt: row.releasedAt ? row.releasedAt.toISOString() : null,
    cooldownUntil: domainCooldownUntil(row.releasedAt, cooldownDays)?.toISOString() ?? null,
  };
}
