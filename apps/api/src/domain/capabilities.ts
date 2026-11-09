import { dbQuery, type Db } from "../db/pool.ts";

/** 功能分配（design §2.3：价格永不入 schema；来源 manual/invite/plan） */
export type CapabilitySource = "manual" | "invite" | "plan";

export type CapabilityRow = {
  userId: string;
  capability: string;
  source: CapabilitySource;
  grantedBy: string | null;
  grantedAt: Date;
  expiresAt: Date | null;
};

const CAPABILITY_COLUMNS = `user_id AS "userId", capability, source, granted_by AS "grantedBy",
  granted_at AS "grantedAt", expires_at AS "expiresAt"`;

/** 有效能力（未过期；expires_at 为 NULL 视为永久） */
export async function listCapabilitiesForUser(db: Db, userId: string): Promise<CapabilityRow[]> {
  return dbQuery<CapabilityRow>(
    db,
    `SELECT ${CAPABILITY_COLUMNS} FROM account_capabilities
     WHERE user_id = $1 AND (expires_at IS NULL OR expires_at > now())
     ORDER BY capability`,
    [userId],
  );
}

export async function listCapabilitiesForUsers(
  db: Db,
  userIds: string[],
): Promise<Map<string, CapabilityRow[]>> {
  const result = new Map<string, CapabilityRow[]>();
  if (userIds.length === 0) return result;
  const rows = await dbQuery<CapabilityRow>(
    db,
    `SELECT ${CAPABILITY_COLUMNS} FROM account_capabilities
     WHERE user_id = ANY($1::text[]) AND (expires_at IS NULL OR expires_at > now())
     ORDER BY user_id, capability`,
    [userIds],
  );
  for (const row of rows) {
    const list = result.get(row.userId) ?? [];
    list.push(row);
    result.set(row.userId, list);
  }
  return result;
}

/** 全量（管理面含过期项） */
export async function listCapabilitiesForUserAdmin(db: Db, userId: string): Promise<CapabilityRow[]> {
  return dbQuery<CapabilityRow>(
    db,
    `SELECT ${CAPABILITY_COLUMNS} FROM account_capabilities WHERE user_id = $1 ORDER BY capability`,
    [userId],
  );
}

export async function grantCapability(
  db: Db,
  input: {
    userId: string;
    capability: string;
    source: CapabilitySource;
    grantedBy: string | null;
    expiresAt?: Date | null;
  },
): Promise<CapabilityRow> {
  const rows = await dbQuery<CapabilityRow>(
    db,
    `INSERT INTO account_capabilities (user_id, capability, source, granted_by, expires_at)
     VALUES ($1, $2, $3, $4, $5)
     ON CONFLICT (user_id, capability) DO UPDATE
       SET source = EXCLUDED.source, granted_by = EXCLUDED.granted_by,
           granted_at = now(), expires_at = EXCLUDED.expires_at
     RETURNING ${CAPABILITY_COLUMNS}`,
    [input.userId, input.capability, input.source, input.grantedBy, input.expiresAt ?? null],
  );
  const row = rows[0];
  if (!row) throw new Error("capability 写入失败");
  return row;
}

export async function revokeCapability(db: Db, userId: string, capability: string): Promise<boolean> {
  const rows = await dbQuery(
    db,
    `DELETE FROM account_capabilities WHERE user_id = $1 AND capability = $2 RETURNING capability`,
    [userId, capability],
  );
  return rows.length > 0;
}
