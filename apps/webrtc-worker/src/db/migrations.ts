import { readdir, readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import type { Pool } from "pg";

/**
 * 编号 SQL 迁移 runner（与 hive API 的 runner 同规则；worker 独立部署时自带一份）：
 * - 只认 `<编号>_*.sql`，按文件名升序应用；
 * - `schema_migrations` 记录已应用文件，重跑幂等；
 * - 每个文件单事务（失败整体回滚）。
 */
export type MigrationResult = { applied: string[]; skipped: string[] };

export function defaultMigrationsDir(): string {
  const override = process.env.MIGRATIONS_DIR?.trim();
  if (override) return override;
  // apps/webrtc-worker/src/db → 仓根 db/migrations
  return fileURLToPath(new URL("../../../../db/migrations", import.meta.url));
}

export async function runMigrations(
  pool: Pool,
  dir: string = defaultMigrationsDir(),
): Promise<MigrationResult> {
  const files = (await readdir(dir)).filter((f) => /^\d+.*\.sql$/.test(f)).sort();
  await pool.query(
    `CREATE TABLE IF NOT EXISTS schema_migrations (
       id text PRIMARY KEY,
       applied_at timestamptz NOT NULL DEFAULT now()
     )`,
  );
  const done = new Set(
    (await pool.query<{ id: string }>("SELECT id FROM schema_migrations")).rows.map((r) => r.id),
  );

  const applied: string[] = [];
  for (const file of files) {
    if (done.has(file)) continue;
    const sqlText = await readFile(path.join(dir, file), "utf8");
    const client = await pool.connect();
    try {
      await client.query("BEGIN");
      await client.query(sqlText);
      await client.query("INSERT INTO schema_migrations (id) VALUES ($1)", [file]);
      await client.query("COMMIT");
      applied.push(file);
    } catch (err) {
      await client.query("ROLLBACK").catch(() => undefined);
      throw new Error(`迁移 ${file} 失败：${(err as Error).message}`, { cause: err });
    } finally {
      client.release();
    }
  }
  return { applied, skipped: files.filter((f) => done.has(f)) };
}
