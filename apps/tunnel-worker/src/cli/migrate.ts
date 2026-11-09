import { loadConfig } from "../config.ts";
import { createPool } from "../db/pool.ts";
import { defaultMigrationsDir, runTunnelMigrations } from "../db/migrations.ts";

const config = loadConfig();
const pool = createPool(config.databaseUrl);
try {
  console.log(`[tunnel-worker migrate] 迁移目录：${defaultMigrationsDir()}`);
  const result = await runTunnelMigrations(pool);
  for (const file of result.applied) console.log(`[tunnel-worker migrate] 已应用：${file}`);
  for (const file of result.skipped) console.log(`[tunnel-worker migrate] 跳过（已应用）：${file}`);
  console.log(
    `[tunnel-worker migrate] 完成：新增 ${result.applied.length} 个，跳过 ${result.skipped.length} 个`,
  );
} finally {
  await pool.end();
}
