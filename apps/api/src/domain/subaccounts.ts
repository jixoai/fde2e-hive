import type { Pool } from "pg";
import { dbQuery, withTransaction, type Db } from "../db/pool.ts";
import type { AccountRow } from "./accounts.ts";
import { ACCOUNT_COLUMNS } from "./accounts.ts";

/** 子账号列表行（引擎 user + 父账号用户名） */
export type SubAccountRow = AccountRow & { parentUsername: string | null };

export type SubAccountListPage = { total: number; items: SubAccountRow[] };

/**
 * 子账号列表（change tenant-domains-and-site-worker §3.1）：
 * admin 可看全部/按父过滤；主账号由路由强制 `parentAccountId=自己`；子账号由路由拒绝。
 */
export async function listSubAccounts(
  db: Db,
  opts: {
    page: number;
    pageSize: number;
    parentAccountId?: string | null;
    search?: string;
  },
): Promise<SubAccountListPage> {
  const page = Math.max(1, opts.page);
  const pageSize = Math.min(100, Math.max(1, opts.pageSize));
  const where: string[] = [`u.kind = 'sub'`];
  const params: unknown[] = [];
  if (opts.parentAccountId) {
    params.push(opts.parentAccountId);
    where.push(`u."parentAccountId" = $${params.length}`);
  }
  const search = opts.search?.trim();
  if (search) {
    params.push(`%${search}%`);
    where.push(`(u.username ILIKE $${params.length} OR u.name ILIKE $${params.length})`);
  }
  const whereSql = `WHERE ${where.join(" AND ")}`;
  const totalRows = await dbQuery<{ n: string }>(
    db,
    `SELECT count(*)::text AS n FROM "user" u ${whereSql}`,
    params,
  );
  const rows = await dbQuery<SubAccountRow>(
    db,
    `SELECT ${ACCOUNT_COLUMNS.split(",")
      .map((column) => `u.${column.trim()}`)
      .join(", ")}, p.username AS "parentUsername"
     FROM "user" u LEFT JOIN "user" p ON p.id = u."parentAccountId"
     ${whereSql}
     ORDER BY u."createdAt" DESC, u.id DESC
     LIMIT $${params.length + 1} OFFSET $${params.length + 2}`,
    [...params, pageSize, (page - 1) * pageSize],
  );
  return { total: Number(totalRows[0]?.n ?? "0"), items: rows };
}

export async function countSubAccounts(db: Db, parentAccountId: string): Promise<number> {
  const rows = await dbQuery<{ n: string }>(
    db,
    `SELECT count(*)::text AS n FROM "user" WHERE kind = 'sub' AND "parentAccountId" = $1`,
    [parentAccountId],
  );
  return Number(rows[0]?.n ?? "0");
}

/**
 * 父账号配额锁（严格上限）：在单连接事务里取 `pg_advisory_xact_lock(hashtext(parentId))`，
 * 再统计当前子账号数并执行回调；并发开通同一父账号的请求在此串行化，
 * 提交后才释放锁——不会因并发突破 `SUB_ACCOUNT_LIMIT`。
 *
 * 调用约定：必须先拿建号并发闸再进入本函数（与邀请注册同锁序：gate → 池 → 建号），
 * 避免与邀请核销互等。
 */
export async function withParentSubAccountLock<T>(
  pool: Pool,
  parentAccountId: string,
  fn: (currentCount: number) => Promise<T>,
): Promise<T> {
  return withTransaction(pool, async (client) => {
    await client.query("SELECT pg_advisory_xact_lock(hashtext($1::text))", [parentAccountId]);
    const rows = await client.query<{ n: string }>(
      `SELECT count(*)::text AS n FROM "user" WHERE kind = 'sub' AND "parentAccountId" = $1`,
      [parentAccountId],
    );
    return fn(Number(rows.rows[0]?.n ?? "0"));
  });
}
