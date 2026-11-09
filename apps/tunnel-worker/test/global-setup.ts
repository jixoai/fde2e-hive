import { Pool } from "pg";

/** 测试库：独立 database（hive_test_tunnel；多会话并行时可用 env 覆盖） */
export const TUNNEL_TEST_DATABASE_URL =
  process.env.TUNNEL_WORKER_TEST_DATABASE_URL ??
  process.env.TEST_DATABASE_URL ??
  "postgres://hive:hive@127.0.0.1:15432/hive_test_tunnel";

function databaseNameOf(url: string): string {
  const path = new URL(url).pathname.replace(/^\//, "");
  if (!/^[A-Za-z0-9_]+$/.test(path)) throw new Error(`测试库名非法：${path}`);
  return path;
}

/** 建库（若不存在）+ 跑 tunnel 自有迁移（tunnel_schema_migrations） */
export default async function globalSetup(): Promise<void> {
  const databaseName = databaseNameOf(TUNNEL_TEST_DATABASE_URL);
  const maintenanceUrl = TUNNEL_TEST_DATABASE_URL.replace(/\/[^/]+(:[^/]*)?$/, "/hive");
  const maintenance = new Pool({ connectionString: maintenanceUrl });
  try {
    const existing = await maintenance.query("SELECT 1 FROM pg_database WHERE datname = $1", [
      databaseName,
    ]);
    if (existing.rowCount === 0) {
      await maintenance.query(`CREATE DATABASE "${databaseName}"`);
      console.log(`[tunnel-worker test] 已创建测试库 ${databaseName}`);
    }
  } finally {
    await maintenance.end();
  }

  const { runTunnelMigrations } = await import("../src/db/migrations.ts");
  const pool = new Pool({ connectionString: TUNNEL_TEST_DATABASE_URL });
  try {
    const result = await runTunnelMigrations(pool);
    if (result.applied.length > 0) {
      console.log(`[tunnel-worker test] 迁移：${result.applied.join(", ")}`);
    }
  } finally {
    await pool.end();
  }
}
