import type { Pool } from "pg";
import { dbQuery, type Db } from "../db/pool.ts";

/** 引擎 `user` 表 + additionalFields 扩展列的账户视图（设计与引擎同库直读） */
export type AccountRow = {
  id: string;
  username: string | null;
  name: string;
  email: string;
  emailVerified: boolean;
  role: string | null;
  banned: boolean | null;
  banReason: string | null;
  banExpires: Date | null;
  kind: string | null;
  parentAccountId: string | null;
  createdVia: string | null;
  createdBy: string | null;
  mustChangePassword: boolean | null;
  initialPasswordExpiresAt: Date | null;
  createdAt: Date;
};

export const ACCOUNT_COLUMNS = `id, username, name, email, "emailVerified", role, banned,
  "banReason", "banExpires", kind, "parentAccountId", "createdVia", "createdBy",
  "mustChangePassword", "initialPasswordExpiresAt", "createdAt"`;

export async function getAccountById(db: Db, id: string): Promise<AccountRow | null> {
  const rows = await dbQuery<AccountRow>(db, `SELECT ${ACCOUNT_COLUMNS} FROM "user" WHERE id = $1`, [id]);
  return rows[0] ?? null;
}

export async function getAccountByUsername(db: Db, username: string): Promise<AccountRow | null> {
  const rows = await dbQuery<AccountRow>(
    db,
    `SELECT ${ACCOUNT_COLUMNS} FROM "user" WHERE username = lower($1::text)`,
    [username],
  );
  return rows[0] ?? null;
}

export async function usernameExists(db: Db, username: string): Promise<boolean> {
  const rows = await dbQuery<{ n: string }>(
    db,
    `SELECT count(*)::text AS n FROM "user" WHERE username = lower($1::text)`,
    [username],
  );
  return Number(rows[0]?.n ?? "0") > 0;
}

/**
 * 凭证密码哈希（引擎 account 表，providerId='credential'）。
 * 用于改密「新旧相同」检查（复核 F5）；返回 null 表示无凭证记录（异常态，交由引擎报错）。
 */
export async function getCredentialPasswordHash(db: Db, userId: string): Promise<string | null> {
  const rows = await dbQuery<{ password: string | null }>(
    db,
    `SELECT password FROM account WHERE "userId" = $1 AND "providerId" = 'credential' LIMIT 1`,
    [userId],
  );
  return rows[0]?.password ?? null;
}

export type AccountListPage = { total: number; items: AccountRow[] };

export async function listAccounts(
  db: Db,
  opts: { page: number; pageSize: number; search?: string },
): Promise<AccountListPage> {
  const page = Math.max(1, opts.page);
  const pageSize = Math.min(100, Math.max(1, opts.pageSize));
  const search = opts.search?.trim() ?? "";
  const where = search
    ? `WHERE username ILIKE $1 OR name ILIKE $1 OR email ILIKE $1`
    : "";
  const params = search ? [`%${search}%`] : [];
  const totalRows = await dbQuery<{ n: string }>(db, `SELECT count(*)::text AS n FROM "user" ${where}`, params);
  const rows = await dbQuery<AccountRow>(
    db,
    `SELECT ${ACCOUNT_COLUMNS} FROM "user" ${where} ORDER BY "createdAt" DESC, id DESC LIMIT $${params.length + 1} OFFSET $${params.length + 2}`,
    [...params, pageSize, (page - 1) * pageSize],
  );
  return { total: Number(totalRows[0]?.n ?? "0"), items: rows };
}

export type AccountFlagsUpdate = {
  mustChangePassword?: boolean;
  initialPasswordExpiresAt?: Date | null;
  createdVia?: string;
  createdBy?: string | null;
  kind?: string;
  parentAccountId?: string | null;
  role?: string;
};

export async function updateAccountFlags(db: Db, id: string, flags: AccountFlagsUpdate): Promise<void> {
  const sets: string[] = [];
  const params: unknown[] = [];
  const push = (column: string, value: unknown) => {
    params.push(value);
    sets.push(`${column} = $${params.length}`);
  };
  if (flags.mustChangePassword !== undefined) push(`"mustChangePassword"`, flags.mustChangePassword);
  if (flags.initialPasswordExpiresAt !== undefined)
    push(`"initialPasswordExpiresAt"`, flags.initialPasswordExpiresAt);
  if (flags.createdVia !== undefined) push(`"createdVia"`, flags.createdVia);
  if (flags.createdBy !== undefined) push(`"createdBy"`, flags.createdBy);
  if (flags.kind !== undefined) push(`kind`, flags.kind);
  if (flags.parentAccountId !== undefined) push(`"parentAccountId"`, flags.parentAccountId);
  if (flags.role !== undefined) push(`role`, flags.role);
  if (sets.length === 0) return;
  params.push(id);
  await dbQuery(db, `UPDATE "user" SET ${sets.join(", ")}, "updatedAt" = now() WHERE id = $${params.length}`, params);
}

/** 改密/重置时吊销该账户全部会话（引擎 session 表；design §5「改密全吊销他端」） */
export async function revokeAccountSessions(db: Db, userId: string): Promise<number> {
  const res = await db.query(`DELETE FROM session WHERE "userId" = $1`, [userId]);
  // DELETE 无 RETURNING 时 rows 恒空：吊销数量必须取 rowCount（复核 F7-5，返回值曾恒 0）
  return res.rowCount ?? 0;
}

/**
 * 建号收尾失败补偿（复核 F1/N4，fail-closed，单事务）：
 * 1. 撤销账号（session/account 由 FK ON DELETE CASCADE 连带删除）；
 * 2. **回滚邀请预占**：摘出该 user 的核销行（DELETE … RETURNING 即行级独占）→
 *    对应邀请 `used_count-1`（`GREATEST(…,0)` 守卫；先删行再减计数，重跑不双降，幂等）；
 * 3. **清理孤儿行**：`invite_redemptions` / `account_capabilities` 的 `user_id` 无 FK，
 *    删号不级联，必须按 `user_id` 显式删除（否则统计口径失真、孤儿长期积累）。
 * 语义目标「账号存在 ⇒ 核销已提交」（all-or-nothing，spec 邀请注册核销 Scenario）：
 * 核销/审计收尾失败时必须调用；异常向上抛（调用方可重试，彻底失败走 ban 兜底）。
 */
export async function compensateFailedRegistration(pool: Pool, userId: string): Promise<void> {
  const client = await pool.connect();
  try {
    await client.query("BEGIN");
    // 回滚邀请侧：核销行存在 ⇒ 该邀请被本用户消耗过 ⇒ used_count-1（≥0 守卫）
    const removed = await client.query<{ inviteId: string }>(
      `DELETE FROM invite_redemptions WHERE user_id = $1 RETURNING invite_id AS "inviteId"`,
      [userId],
    );
    for (const row of removed.rows) {
      await client.query(
        `UPDATE invites SET used_count = GREATEST(used_count - 1, 0) WHERE id = $1`,
        [row.inviteId],
      );
    }
    // 无 FK 的孤儿行显式清理
    await client.query(`DELETE FROM account_capabilities WHERE user_id = $1`, [userId]);
    // 租户域名行同样无 FK：删号补偿必须显式清理（避免 active 域名指向幽灵账号）
    await client.query(`DELETE FROM user_domains WHERE user_id = $1`, [userId]);
    await client.query(`DELETE FROM "user" WHERE id = $1`, [userId]);
    await client.query("COMMIT");
  } catch (err) {
    await client.query("ROLLBACK").catch(() => undefined);
    throw err;
  } finally {
    client.release();
  }
}

/**
 * 封禁（复核 F4）：`user.banned` 旗标更新与会话吊销**同一事务原子**——
 * 不存在「ban 已提交而会话未吊销」的中间态（引擎 banUser 是两条独立语句，故不走引擎）。
 * 语义与引擎对齐：banned=true、banExpires=null、banReason 缺省 "No reason"。
 */
export async function banAccount(
  pool: Pool,
  input: { userId: string; banReason?: string | null },
): Promise<{ revokedSessions: number }> {
  const client = await pool.connect();
  try {
    await client.query("BEGIN");
    await client.query(
      `UPDATE "user" SET banned = true, "banReason" = $2, "banExpires" = NULL, "updatedAt" = now()
       WHERE id = $1`,
      [input.userId, input.banReason ?? "No reason"],
    );
    const revoked = await client.query(`DELETE FROM session WHERE "userId" = $1`, [input.userId]);
    await client.query("COMMIT");
    return { revokedSessions: revoked.rowCount ?? 0 };
  } catch (err) {
    await client.query("ROLLBACK").catch(() => undefined);
    throw err;
  } finally {
    client.release();
  }
}

/** 解禁（复核 F4）：与引擎语义对齐——banned=false 且清空 banReason/banExpires（单语句即原子） */
export async function unbanAccount(db: Db, userId: string): Promise<void> {
  await db.query(
    `UPDATE "user" SET banned = false, "banReason" = NULL, "banExpires" = NULL, "updatedAt" = now()
     WHERE id = $1`,
    [userId],
  );
}
