import { readdir, readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import type { Pool } from "pg";

/** tunnel.worker 编号 SQL 迁移 runner（独立记录表，与 hive/site.worker 同库共存不冲突） */
export type MigrationResult = { applied: string[]; skipped: string[] };

export function defaultMigrationsDir(): string {
  const override = process.env.TUNNEL_WORKER_MIGRATIONS_DIR?.trim();
  if (override) return override;
  // apps/tunnel-worker/src/db → apps/tunnel-worker/db/migrations
  return fileURLToPath(new URL("../../db/migrations", import.meta.url));
}

export async function runTunnelMigrations(
  pool: Pool,
  dir: string = defaultMigrationsDir(),
): Promise<MigrationResult> {
  const files = (await readdir(dir)).filter((file) => /^\d+.*\.sql$/.test(file)).sort();
  await pool.query(
    `CREATE TABLE IF NOT EXISTS tunnel_schema_migrations (
       id text PRIMARY KEY,
       applied_at timestamptz NOT NULL DEFAULT now()
     )`,
  );
  const done = new Set(
    (
      await pool.query<{ id: string }>("SELECT id FROM tunnel_schema_migrations")
    ).rows.map((row) => row.id),
  );
  const applied: string[] = [];
  for (const file of files) {
    if (done.has(file)) continue;
    const sqlText = await readFile(path.join(dir, file), "utf8");
    const client = await pool.connect();
    try {
      await client.query("BEGIN");
      await client.query(sqlText);
      await client.query("INSERT INTO tunnel_schema_migrations (id) VALUES ($1)", [file]);
      await client.query("COMMIT");
      applied.push(file);
    } catch (err) {
      await client.query("ROLLBACK").catch(() => undefined);
      throw new Error(`tunnel-worker 迁移 ${file} 失败：${(err as Error).message}`, { cause: err });
    } finally {
      client.release();
    }
  }
  return { applied, skipped: files.filter((file) => done.has(file)) };
}
