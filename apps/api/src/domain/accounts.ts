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
  const res = await dbQuery(db, `DELETE FROM session WHERE "userId" = $1`, [userId]);
  return res.length;
}
