/**
 * 仅供 `auth generate` CLI 加载（design §2.2 固化纪律）：不参与运行时。
 * 注意：本文件改动需重跑 auth generate 并人工审读产物，固化为 db/migrations/0001_ba_core.sql。
 */
import { createAuth } from "../src/auth/index.ts";
import {
  DEFAULT_DB_POOL_MAX,
  DEFAULT_INVITE_POOL_MAX,
  DEFAULT_REGISTRATION_CONCURRENCY,
  defaultRateLimits,
  type AppConfig,
} from "../src/config.ts";
import { createPool } from "../src/db/pool.ts";

const config: AppConfig = {
  databaseUrl: process.env.DATABASE_URL ?? "postgres://hive:hive@127.0.0.1:15432/hive",
  secret: process.env.BETTER_AUTH_SECRET ?? "cli-only-placeholder-secret-0123456789abcdef",
  port: 15433,
  host: "127.0.0.1",
  webOrigins: [],
  allowedHosts: ["localhost"],
  baseUrlFallback: "http://localhost",
  isProduction: false,
  trustProxy: false,
  dbPoolMax: DEFAULT_DB_POOL_MAX,
  invitePoolMax: DEFAULT_INVITE_POOL_MAX,
  registrationConcurrency: DEFAULT_REGISTRATION_CONCURRENCY,
  serviceSecret: null,
  siteWorkerUrl: "http://127.0.0.1:15440",
  siteWorkerTimeoutMs: 5000,
  subAccountLimit: 5,
  domainCooldownDays: 30,
  tunnelServiceSecret: null,
  tunnelWorkerUrl: "http://127.0.0.1:15470",
  tunnelWorkerTimeoutMs: 5000,
  tunnelFrpsServerAddr: "tunnel.fde2e.com",
  tunnelFrpsServerPort: 13790,
  tunnelFrpsTls: true,
  tunnelDefaultTargetHost: "127.0.0.1",
  tunnelDefaultTargetPort: 8788,
  tunnelDefaultExpiresDays: 30,
  tunnelMaxActiveChannels: 5,
  tunnelDailyCreateLimit: 10,
  webrtcWorkerUrl: "http://127.0.0.1:15450",
  webrtcWorkerTimeoutMs: 5000,
  rateLimits: defaultRateLimits,
};

export const auth = createAuth(config, createPool(config.databaseUrl));
export default auth;
