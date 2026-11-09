import { Pool, type PoolConfig } from "pg";

/** 应用共享池默认语句上限（防长锁/挂死请求无边等待） */
export const DEFAULT_STATEMENT_TIMEOUT_MS = 10_000;

export function createPool(
  databaseUrl: string,
  options: {
    max?: number;
    connectionTimeoutMs?: number;
    statementTimeoutMs?: number | null;
  } = {},
): Pool {
  const config: PoolConfig = {
    connectionString: databaseUrl,
    max: options.max ?? 10,
    idleTimeoutMillis: 30_000,
    connectionTimeoutMillis: options.connectionTimeoutMs ?? 5_000,
  };
  if (options.statementTimeoutMs !== undefined && options.statementTimeoutMs !== null) {
    config.statement_timeout = options.statementTimeoutMs;
  }
  return new Pool(config);
}

/** 域层可接受的最小查询面（Pool / PoolClient 均满足；事务内传 client 即同事务）。 */
export type Db = {
  query<R extends Record<string, unknown> = Record<string, unknown>>(
    text: string,
    values?: unknown[],
  ): Promise<{ rows: R[]; rowCount: number | null }>;
};

export async function dbQuery<R extends Record<string, unknown>>(
  db: Db,
  text: string,
  values?: unknown[],
): Promise<R[]> {
  const res = await db.query<R>(text, values);
  return res.rows;
}

/** 瞬态数据库/连接故障（GET /healthz 与 503 映射共用） */
const TRANSIENT_DB_ERROR_CODES: ReadonlySet<string> = new Set([
  "55P03",
  "57014",
  "53300",
  "57P01",
  "57P02",
  "57P03",
  "08000",
  "08001",
  "08003",
  "08004",
  "08006",
  "ECONNREFUSED",
  "ECONNRESET",
  "ETIMEDOUT",
]);

export function isTransientDbError(err: unknown): boolean {
  if (!(err instanceof Error)) return false;
  const code = (err as { code?: unknown }).code;
  if (typeof code === "string" && TRANSIENT_DB_ERROR_CODES.has(code)) return true;
  return /timeout exceeded when trying to connect/i.test(err.message);
}

export function isTransientDbErrorDeep(err: unknown): boolean {
  let current: unknown = err;
  for (let depth = 0; depth < 8 && current; depth += 1) {
    if (current instanceof Error && isTransientDbError(current)) return true;
    current = (current as { cause?: unknown }).cause;
  }
  return false;
}
