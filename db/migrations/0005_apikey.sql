-- 0005_apikey.sql — better-auth `@better-auth/api-key` 插件表（个人 API 令牌，change hive-cli §A）
--
-- 来源：`pnpm dlx @better-auth/cli@1.4.21 generate --config scripts/auth-cli.config.ts`
--       （对 better-auth@1.7.18 + @better-auth/api-key@1.7.18 实例生成）→ 人工审读 → 固化本文件。
-- 审读记录（2026-11-09）：
--   - `apikey` 表承载个人令牌：key＝**哈希存储**（明文仅 create 响应一次性回显，绝不入库）；
--     start/prefix 为辨识用的非敏感前缀（供列表展示）；permissions 文本列承载 scope statements；
--   - referenceId＝属主（user id；v1 references="user"）；无 FK——属主行缺失时验 key 侧
--     以「账号不存在 → 401」收口（引擎表口径，随插件升级 re-generate 对齐）；
--   - 索引：configId/referenceId/key 三项目录（key 为哈希，检索用）。
-- 纪律：引擎升级＝显式动作（跑官方 upgrade 指南 → 重新 generate → 审读 → 新增编号迁移），
--       禁止运行时自动 migrate（迁移只走 db/migrations + src/db/migrations.ts runner）。

create table "apikey" ("id" text not null primary key, "configId" text not null, "name" text, "start" text, "referenceId" text not null, "prefix" text, "key" text not null, "refillInterval" integer, "refillAmount" integer, "lastRefillAt" timestamptz, "enabled" boolean, "rateLimitEnabled" boolean, "rateLimitTimeWindow" integer, "rateLimitMax" integer, "requestCount" integer, "remaining" integer, "lastRequest" timestamptz, "expiresAt" timestamptz, "createdAt" timestamptz not null, "updatedAt" timestamptz not null, "permissions" text, "metadata" text);

create index "apikey_configId_idx" on "apikey" ("configId");

create index "apikey_referenceId_idx" on "apikey" ("referenceId");

create index "apikey_key_idx" on "apikey" ("key");
