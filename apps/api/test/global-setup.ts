import { Pool } from "pg";
import { defaultMigrationsDir, runMigrations } from "../src/db/migrations.ts";
import { TEST_DATABASE_URL } from "./helpers.ts";

/**
 * 全局 setup：建 hive_test（若不存在）+ 跑迁移链（0001→0002）。
 * 连接维护库（同实例的 hive）建库，再用测试库跑迁移。
 */
export default async function globalSetup(): Promise<void> {
  const maintenanceUrl = TEST_DATABASE_URL.replace(/\/[^/]+$/, "/hive");
  const maintenance = new Pool({ connectionString: maintenanceUrl });
  try {
    const existing = await maintenance.query("SELECT 1 FROM pg_database WHERE datname = 'hive_test'");
    if (existing.rowCount === 0) {
      await maintenance.query("CREATE DATABASE hive_test");
      console.log(`[test] 已创建测试库 hive_test（迁移目录 ${defaultMigrationsDir()}）`);
    }
  } finally {
    await maintenance.end();
  }

  const pool = new Pool({ connectionString: TEST_DATABASE_URL });
  try {
    const result = await runMigrations(pool);
    if (result.applied.length > 0) {
      console.log(`[test] hive_test 迁移：${result.applied.join(", ")}`);
    }
  } finally {
    await pool.end();
  }
}
