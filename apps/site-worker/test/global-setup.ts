import { Pool } from "pg";

/** 测试库：默认与 hive 共用实例的独立 database（hive_test_site），表名由 site 自身迁移建 */
export const SITE_TEST_DATABASE_URL =
  process.env.SITE_WORKER_TEST_DATABASE_URL ??
  process.env.TEST_DATABASE_URL ??
  "postgres://hive:hive@127.0.0.1:15432/hive_test_site";

function databaseNameOf(url: string): string {
  const path = new URL(url).pathname.replace(/^\//, "");
  if (!/^[A-Za-z0-9_]+$/.test(path)) throw new Error(`测试库名非法：${path}`);
  return path;
}

/**
 * 测试库准备：建库（若不存在）+ 跑 site-worker 迁移。
 * 与 hive 的 global-setup 使用同一库名但各自独立的迁移记录表（site_schema_migrations）。
 */
export default async function globalSetup(): Promise<void> {
  const databaseName = databaseNameOf(SITE_TEST_DATABASE_URL);
  const maintenanceUrl = SITE_TEST_DATABASE_URL.replace(/\/[^/]+(:[^/]*)?$/, "/hive");
  const maintenance = new Pool({ connectionString: maintenanceUrl });
  try {
    const existing = await maintenance.query("SELECT 1 FROM pg_database WHERE datname = $1", [
      databaseName,
    ]);
    if (existing.rowCount === 0) {
      await maintenance.query(`CREATE DATABASE "${databaseName}"`);
      console.log(`[site-worker test] 已创建测试库 ${databaseName}`);
    }
  } finally {
    await maintenance.end();
  }

  const { runSiteMigrations } = await import("../src/db/migrations.ts");
  const pool = new Pool({ connectionString: SITE_TEST_DATABASE_URL });
  try {
    const result = await runSiteMigrations(pool);
    if (result.applied.length > 0) {
      console.log(`[site-worker test] 迁移：${result.applied.join(", ")}`);
    }
  } finally {
    await pool.end();
  }
}
