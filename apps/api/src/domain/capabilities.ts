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

export type EffectiveCapabilityRow = CapabilityRow & {
  /** true＝来自父账号（子账号继承）；false＝账号自身直接分配 */
  inheritedFromParent: boolean;
  inheritedFromUserId: string | null;
};

/**
 * 有效能力（can 语义，design §3.3）：
 * - 主账号：= 自身生效能力；
 * - 子账号：= 父账号生效能力 ∪ 自身生效能力；同名 capability 以子账号自身行为准
 *   （自身行存在且未过期即覆盖父行；自身行过期则不覆盖，父行继续生效）。
 *
 * 只返回未过期行（`expires_at IS NULL OR > now()`）；父账号封禁/不存在时自然无继承
 * （父能力行仍在表里——封禁语义只禁止父账号登录，不收回已授予能力；若要随封禁收回，
 * 属另一个「能力失效策略」决策，本 change 不引入）。
 */
export async function listEffectiveCapabilities(
  db: Db,
  input: { userId: string; kind?: string | null; parentAccountId?: string | null },
): Promise<EffectiveCapabilityRow[]> {
  const own = await listCapabilitiesForUser(db, input.userId);
  if (input.kind !== "sub" || !input.parentAccountId) {
    return own.map((row) => ({ ...row, inheritedFromParent: false, inheritedFromUserId: null }));
  }
  const inherited = await listCapabilitiesForUser(db, input.parentAccountId);
  const merged = new Map<string, EffectiveCapabilityRow>();
  for (const row of inherited) {
    merged.set(row.capability, {
      ...row,
      inheritedFromParent: true,
      inheritedFromUserId: input.parentAccountId,
    });
  }
  // 自身行优先覆盖同名父行
  for (const row of own) {
    merged.set(row.capability, {
      ...row,
      inheritedFromParent: false,
      inheritedFromUserId: null,
    });
  }
  return [...merged.values()].sort((a, b) => a.capability.localeCompare(b.capability));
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
