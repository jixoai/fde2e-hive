import { Pool } from "pg";

export type Db = {
  query<R extends Record<string, unknown> = Record<string, unknown>>(
    text: string,
    values?: unknown[],
  ): Promise<{ rows: R[]; rowCount: number | null }>;
};

export function createPool(
  databaseUrl: string,
  options: { max?: number; statementTimeoutMs?: number } = {},
): Pool {
  return new Pool({
    connectionString: databaseUrl,
    max: options.max ?? 10,
    idleTimeoutMillis: 30_000,
    connectionTimeoutMillis: 10_000,
    ...(options.statementTimeoutMs === undefined
      ? {}
      : { statement_timeout: options.statementTimeoutMs }),
  });
}

/** 单连接事务（BEGIN/COMMIT/ROLLBACK；异常自动回滚并原样抛出） */
export async function withTransaction<T>(
  pool: Pool,
  fn: (client: import("pg").PoolClient) => Promise<T>,
): Promise<T> {
  const client = await pool.connect();
  try {
    await client.query("BEGIN");
    const result = await fn(client);
    await client.query("COMMIT");
    return result;
  } catch (err) {
    await client.query("ROLLBACK").catch(() => undefined);
    throw err;
  } finally {
    client.release();
  }
}

export async function dbQuery<R extends Record<string, unknown>>(
  db: Db,
  text: string,
  values?: unknown[],
): Promise<R[]> {
  const result = await db.query<R>(text, values);
  return result.rows;
}
