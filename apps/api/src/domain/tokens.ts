import { statementsToScopes, type TokenScope } from "../auth/tokenScopes.ts";
import { dbQuery, type Db } from "../db/pool.ts";

/**
 * API 令牌域访问（change hive-cli §A）。
 *
 * 表＝引擎 `apikey`（0005_apikey.sql 冻结）；**创建**走引擎 `auth.api.createApiKey`
 * （哈希/键生成/过期校验是引擎责任），**读取/吊销**在域层直读直删——与既有
 * `session`/`user` 直读口径一致（design §5.2「复用既有吊销路径模式」）。
 *
 * 安全构造：SELECT 面**恒定不含 `key` 列**（哈希也不外流）——列表/DTO 不可能带出凭据材料。
 */
export type TokenRow = {
  id: string;
  name: string | null;
  start: string | null;
  permissions: string | null;
  expiresAt: Date | null;
  createdAt: Date;
  lastRequest: Date | null;
};

const TOKEN_COLUMNS = `id, name, start, permissions, "expiresAt", "createdAt", "lastRequest"`;

/** 令牌 DTO（list/create/revoke 响应面统一形态）；永不含 key/哈希 */
export type TokenDto = {
  id: string;
  name: string | null;
  start: string | null;
  scopes: TokenScope[];
  expiresAt: string | null;
  createdAt: string;
  lastRequest: string | null;
};

function toIso(value: unknown): string | null {
  if (value === null || value === undefined) return null;
  if (value instanceof Date) return value.toISOString();
  const date = new Date(String(value));
  return Number.isNaN(date.getTime()) ? null : date.toISOString();
}

export function parseTokenScopes(permissions: unknown): TokenScope[] {
  if (typeof permissions !== "string" || permissions.length === 0) return [];
  try {
    return statementsToScopes(JSON.parse(permissions));
  } catch {
    return [];
  }
}

export function toTokenDto(row: TokenRow): TokenDto {
  return {
    id: row.id,
    name: row.name,
    start: row.start,
    scopes: parseTokenScopes(row.permissions),
    expiresAt: toIso(row.expiresAt),
    createdAt: toIso(row.createdAt) ?? new Date(0).toISOString(),
    lastRequest: toIso(row.lastRequest),
  };
}

export async function listTokensForUser(db: Db, userId: string): Promise<TokenRow[]> {
  return dbQuery<TokenRow>(
    db,
    `SELECT ${TOKEN_COLUMNS} FROM apikey WHERE "referenceId" = $1
     ORDER BY "createdAt" DESC, id DESC`,
    [userId],
  );
}

/**
 * 按属主吊销（DELETE … WHERE id AND referenceId）：**幂等**——不存在/非属主/已吊销
 * 一律 `revoked: false`（不区分「别人的 id」与「不存在」，不泄露存在性；不报 5xx）。
 */
export async function revokeApiKey(
  db: Db,
  input: { id: string; userId: string },
): Promise<{ revoked: boolean; row: TokenRow | null }> {
  const rows = await dbQuery<TokenRow>(
    db,
    `DELETE FROM apikey WHERE id = $1 AND "referenceId" = $2 RETURNING ${TOKEN_COLUMNS}`,
    [input.id, input.userId],
  );
  const row = rows[0] ?? null;
  return { revoked: row !== null, row };
}

/**
 * 改密全吊销（design §5.2「改密即吊销」；与 revokeAccountSessions 同款单语句口径）：
 * 吊销该账号**全部** API 令牌，防止「改密后旧机器凭据仍可用」。
 */
export async function revokeUserApiKeys(db: Db, userId: string): Promise<number> {
  const res = await db.query(`DELETE FROM apikey WHERE "referenceId" = $1`, [userId]);
  return res.rowCount ?? 0;
}
