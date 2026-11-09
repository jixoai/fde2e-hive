import { loadConfig } from "../config.ts";
import { defaultMigrationsDir, runMigrations } from "../db/migrations.ts";
import { createPool } from "../db/pool.ts";

const config = loadConfig();
const pool = createPool(config.databaseUrl);

try {
  console.log(`[migrate] 迁移目录：${defaultMigrationsDir()}`);
  const result = await runMigrations(pool);
  for (const file of result.applied) console.log(`[migrate] 已应用：${file}`);
  for (const file of result.skipped) console.log(`[migrate] 跳过（已应用）：${file}`);
  console.log(`[migrate] 完成：新增 ${result.applied.length} 个，跳过 ${result.skipped.length} 个`);
} finally {
  await pool.end();
}
