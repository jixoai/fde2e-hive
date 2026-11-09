-- 0001_ba_core.sql — better-auth 引擎核心表（username + admin 插件列 + Hive additionalFields）
--
-- 来源：`pnpm dlx @better-auth/cli@1.4.21 generate --config scripts/auth-cli.config.ts`
--       （对 better-auth@1.7.18 实例生成）→ 人工审读 → 固化本文件（design §2.2）。
-- 审读记录（2026-11-09）：
--   - user 表含 username/displayUsername（username 插件，username 列 UNIQUE——应用层一律小写
--     归一后写入，等价大小写不敏感唯一）、role/banned/banReason/banExpires（admin 插件）；
--   - user 表含 Hive 扩展列 kind/parentAccountId/createdVia/createdBy/mustChangePassword/
--     initialPasswordExpiresAt（additionalFields；全部 input:false，仅服务端写入）；
--   - session/account/verification 为标准核心表；session.token UNIQUE（不透明令牌本体，§8-6）；
--   - 索引：session_userId_idx / account_userId_idx / verification_identifier_idx。
-- 纪律：引擎升级＝显式动作（跑官方 upgrade 指南 → 生成新 SQL → 审读 → 新增编号迁移），
--       禁止运行时自动 migrate（本仓迁移只走 db/migrations + src/db/migrations.ts runner）。

create table "user" ("id" text not null primary key, "name" text not null, "email" text not null unique, "emailVerified" boolean not null, "image" text, "createdAt" timestamptz default CURRENT_TIMESTAMP not null, "updatedAt" timestamptz default CURRENT_TIMESTAMP not null, "username" text unique, "displayUsername" text, "role" text, "banned" boolean, "banReason" text, "banExpires" timestamptz, "kind" text, "parentAccountId" text, "createdVia" text, "createdBy" text, "mustChangePassword" boolean, "initialPasswordExpiresAt" timestamptz);

create table "session" ("id" text not null primary key, "expiresAt" timestamptz not null, "token" text not null unique, "createdAt" timestamptz default CURRENT_TIMESTAMP not null, "updatedAt" timestamptz not null, "ipAddress" text, "userAgent" text, "userId" text not null references "user" ("id") on delete cascade, "impersonatedBy" text);

create table "account" ("id" text not null primary key, "accountId" text not null, "providerId" text not null, "userId" text not null references "user" ("id") on delete cascade, "accessToken" text, "refreshToken" text, "idToken" text, "accessTokenExpiresAt" timestamptz, "refreshTokenExpiresAt" timestamptz, "scope" text, "password" text, "createdAt" timestamptz default CURRENT_TIMESTAMP not null, "updatedAt" timestamptz not null);

create table "verification" ("id" text not null primary key, "identifier" text not null, "value" text not null, "expiresAt" timestamptz not null, "createdAt" timestamptz default CURRENT_TIMESTAMP not null, "updatedAt" timestamptz default CURRENT_TIMESTAMP not null);

create index "session_userId_idx" on "session" ("userId");

create index "account_userId_idx" on "account" ("userId");

create index "verification_identifier_idx" on "verification" ("identifier");
