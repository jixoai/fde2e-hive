import { Pool } from "pg";
import { defaultMigrationsDir, runMigrations } from "../src/db/migrations.ts";
import { TEST_DATABASE_URL } from "./helpers.ts";

/** 从连接串取库名（测试库由 TEST_DATABASE_URL 指定，默认 hive_test；不硬编码，便于隔离库并行验证） */
function databaseNameOf(url: string): string {
  const path = new URL(url).pathname.replace(/^\//, "");
  if (!/^[A-Za-z0-9_]+$/.test(path)) {
    throw new Error(`TEST_DATABASE_URL 库名非法：${path}`);
  }
  return path;
}

/**
 * 全局 setup：建测试库（若不存在）+ 跑迁移链（0001→0002）。
 * 连接维护库（同实例的 hive）建库，再用测试库跑迁移。
 */
export default async function globalSetup(): Promise<void> {
  const databaseName = databaseNameOf(TEST_DATABASE_URL);
  const maintenanceUrl = TEST_DATABASE_URL.replace(/\/[^/]+(:[^/]*)?$/, "/hive");
  const maintenance = new Pool({ connectionString: maintenanceUrl });
  try {
    const existing = await maintenance.query("SELECT 1 FROM pg_database WHERE datname = $1", [
      databaseName,
    ]);
    if (existing.rowCount === 0) {
      await maintenance.query(`CREATE DATABASE "${databaseName}"`);
      console.log(`[test] 已创建测试库 ${databaseName}（迁移目录 ${defaultMigrationsDir()}）`);
    }
  } finally {
    await maintenance.end();
  }

  const pool = new Pool({ connectionString: TEST_DATABASE_URL });
  try {
    const result = await runMigrations(pool);
    if (result.applied.length > 0) {
      console.log(`[test] ${databaseName} 迁移：${result.applied.join(", ")}`);
    }
  } finally {
    await pool.end();
  }
}
