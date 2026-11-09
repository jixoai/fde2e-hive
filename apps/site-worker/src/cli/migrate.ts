import { runSiteMigrations } from "../db/migrations.ts";
import { createPool } from "../db/pool.ts";
import { loadConfig } from "../config.ts";

const config = loadConfig();
const pool = createPool(config.databaseUrl);
try {
  const result = await runSiteMigrations(pool);
  for (const file of result.applied) console.log(`[site-worker migrate] 已应用：${file}`);
  for (const file of result.skipped) console.log(`[site-worker migrate] 跳过（已应用）：${file}`);
  console.log(
    `[site-worker migrate] 完成：新增 ${result.applied.length} 个，跳过 ${result.skipped.length} 个`,
  );
} finally {
  await pool.end();
}
