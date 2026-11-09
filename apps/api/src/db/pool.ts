import { Pool, type PoolClient, type PoolConfig } from "pg";
import { DEFAULT_DB_POOL_MAX } from "../config.ts";

/** 应用共享池默认语句上限（复核 N1 附注：长锁/挂死不得让请求无边挂起；迁移/CLI 池不受影响） */
export const DEFAULT_STATEMENT_TIMEOUT_MS = 30_000;

/**
 * better-auth（Kysely 适配器）与域查询共用同一个连接池。
 * max 由配置显式给出（复核 F6：默认 10 在邀请注册并发 ≥6 时连接互等 → 池耗尽 500）。
 * `statementTimeoutMs` 显式给出时为所有语句设上限（应用共享池用；CLI/迁移不传＝不设限）。
 */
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
    max: options.max ?? DEFAULT_DB_POOL_MAX,
    idleTimeoutMillis: 30_000,
    connectionTimeoutMillis: options.connectionTimeoutMs ?? 10_000,
  };
  if (options.statementTimeoutMs !== undefined && options.statementTimeoutMs !== null) {
    config.statement_timeout = options.statementTimeoutMs;
  }
  return new Pool(config);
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
 * 瞬态数据库/连接故障的错误码（PostgreSQL SQLSTATE + Node 连接错误，复核 N2）：
 * 语义是「依赖暂时不可用，可退避重试」，绝不允许伪装成「输入非法（4xx）」。
 */
const TRANSIENT_DB_ERROR_CODES: ReadonlySet<string> = new Set([
  "55P03", // lock_not_available：lock_timeout 到期（行锁/表锁等待超上限）
  "57014", // query_canceled：statement_timeout 到期
  "53300", // too_many_connections：库连接数上限
  "57P01", // admin_shutdown：库被关停/重启
  "57P02", // crash_shutdown
  "57P03", // cannot_connect_now：库启动中
  "08000", // connection_exception 族（连接建立/失效类）
  "08001",
  "08003",
  "08004",
  "08006",
  "ECONNREFUSED",
  "ECONNRESET",
  "ETIMEDOUT",
]);

/**
 * 瞬态数据库故障判定（复核 N2）：连接池等待超时或上述 SQLSTATE/连接错误。
 * 判定「单层」；跨层（引擎把 pg 错误包进 APIError.cause）用 helpers 的 Deep 版本。
 */
export function isTransientDbError(err: unknown): boolean {
  if (!(err instanceof Error)) return false;
  const code = (err as { code?: unknown }).code;
  if (typeof code === "string" && TRANSIENT_DB_ERROR_CODES.has(code)) return true;
  return isPoolTimeoutError(err);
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

/** 单连接事务（BEGIN/COMMIT/ROLLBACK；异常自动回滚并原样抛出） */
export async function withTransaction<T>(
  pool: Pool,
  fn: (client: PoolClient) => Promise<T>,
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
