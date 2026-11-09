import { Pool, type PoolClient } from "pg";
import { DEFAULT_DB_POOL_MAX } from "../config.ts";

/**
 * better-auth（Kysely 适配器）与域查询共用同一个连接池。
 * max 由配置显式给出（复核 F6：默认 10 在邀请注册并发 ≥6 时连接互等 → 池耗尽 500）。
 */
export function createPool(databaseUrl: string, options: { max?: number } = {}): Pool {
  return new Pool({
    connectionString: databaseUrl,
    max: options.max ?? DEFAULT_DB_POOL_MAX,
    idleTimeoutMillis: 30_000,
    connectionTimeoutMillis: 10_000,
  });
}

/**
 * pg-pool 连接等待超时（连接预算耗尽的信号）。
 * 语义上是「服务暂时不可用」而非内部错误：路由映射为 503 + Retry-After（复核 F6）。
 */
export function isPoolTimeoutError(err: unknown): boolean {
  if (!(err instanceof Error)) return false;
  return /timeout exceeded when trying to connect/i.test(err.message);
}

/**
 * 域层可接受的最小查询面（Pool / PoolClient 均满足；事务内传 client 即同事务）。
 */
export type Db = {
  query<R extends Record<string, unknown> = Record<string, unknown>>(
    text: string,
    values?: unknown[],
  ): Promise<{ rows: R[]; rowCount: number | null }>;
};

export type TxHandle = {
  client: PoolClient;
  commit(): Promise<void>;
  rollback(): Promise<void>;
};

export async function dbQuery<R extends Record<string, unknown>>(
  db: Db,
  text: string,
  values?: unknown[],
): Promise<R[]> {
  const res = await db.query<R>(text, values);
  return res.rows;
}
