import { dbQuery, type Db } from "../db/pool.ts";

export type InviteRow = {
  id: string;
  code: string;
  createdBy: string | null;
  note: string | null;
  maxUses: number;
  usedCount: number;
  grants: string[];
  expiresAt: Date | null;
  revokedAt: Date | null;
  createdAt: Date;
};

const INVITE_COLUMNS = `id, code, created_by AS "createdBy", note, max_uses AS "maxUses",
  used_count AS "usedCount", grants, expires_at AS "expiresAt", revoked_at AS "revokedAt",
  created_at AS "createdAt"`;

export async function createInvite(
  db: Db,
  input: {
    code: string;
    createdBy: string | null;
    note: string | null;
    maxUses: number;
    grants: string[];
    expiresAt: Date | null;
  },
): Promise<InviteRow> {
  const rows = await dbQuery<InviteRow>(
    db,
    `INSERT INTO invites (code, created_by, note, max_uses, grants, expires_at)
     VALUES ($1, $2, $3, $4, $5::jsonb, $6)
     RETURNING ${INVITE_COLUMNS}`,
    [
      input.code,
      input.createdBy,
      input.note,
      input.maxUses,
      JSON.stringify(input.grants),
      input.expiresAt,
    ],
  );
  const row = rows[0];
  if (!row) throw new Error("invite 创建失败");
  return row;
}

export async function listInvites(
  db: Db,
  opts: { page: number; pageSize: number },
): Promise<{ total: number; items: InviteRow[] }> {
  const page = Math.max(1, opts.page);
  const pageSize = Math.min(100, Math.max(1, opts.pageSize));
  const totalRows = await dbQuery<{ n: string }>(db, "SELECT count(*)::text AS n FROM invites");
  const rows = await dbQuery<InviteRow>(
    db,
    `SELECT ${INVITE_COLUMNS} FROM invites ORDER BY created_at DESC, id DESC LIMIT $1 OFFSET $2`,
    [pageSize, (page - 1) * pageSize],
  );
  return { total: Number(totalRows[0]?.n ?? "0"), items: rows };
}

export async function getInviteById(db: Db, id: string): Promise<InviteRow | null> {
  const rows = await dbQuery<InviteRow>(db, `SELECT ${INVITE_COLUMNS} FROM invites WHERE id = $1`, [id]);
  return rows[0] ?? null;
}

export async function revokeInvite(db: Db, id: string): Promise<InviteRow | null> {
  const rows = await dbQuery<InviteRow>(
    db,
    `UPDATE invites SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL RETURNING ${INVITE_COLUMNS}`,
    [id],
  );
  return rows[0] ?? null;
}
