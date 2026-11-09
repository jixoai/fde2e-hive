import { Pool, type PoolClient } from "pg";

/** better-auth（Kysely 适配器）与域查询共用同一个连接池 */
export function createPool(databaseUrl: string): Pool {
  return new Pool({
    connectionString: databaseUrl,
    max: 10,
    idleTimeoutMillis: 30_000,
    connectionTimeoutMillis: 10_000,
  });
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
