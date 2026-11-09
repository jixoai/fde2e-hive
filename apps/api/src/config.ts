import { fileURLToPath } from "node:url";

/** 限流档（内存滑动窗口，见 http/rateLimit.ts） */
export type RateLimitPolicy = { limit: number; windowMs: number };

export type AppConfig = {
  databaseUrl: string;
  secret: string;
  port: number;
  host: string;
  /** 允许的跨源来源（Origin 校验白名单；同源请求另行放行） */
  webOrigins: string[];
  /** 引擎动态 baseURL 的允许主机（防 Host 头注入；支持 `host:port` 与 `*.domain` 模式） */
  allowedHosts: string[];
  /** 无匹配 Host 时的兜底 baseURL（引擎动态解析 fallback） */
  baseUrlFallback: string;
  isProduction: boolean;
  /**
   * 是否信任反代注入的 X-Forwarded-For（默认 false＝只信 socket 地址）。
   * 仅当本服务**只经受信反代暴露**（生产 OpenResty 边缘）时才置 true；
   * 置 true 后取 XFF 最后一段（反代追加段），客户端可写的前缀段永不采信。
   */
  trustProxy: boolean;
  /** 引擎/域查询共享连接池上限（邀请核销走独立小池，见 invitePoolMax） */
  dbPoolMax: number;
  /** 邀请核销专用池上限：核销持行锁串行化，独立池避免与引擎事务连接互等（复核 F6） */
  invitePoolMax: number;
  /**
   * 建号并发闸（复核 F6）：单笔建号峰值占约 2 条共享池连接（引擎事务 + 事务外预检读），
   * 无闸时并发 ≥ 池上限会自锁死。默认 6，且强制 ≤ floor((dbPoolMax-4)/2) 以永留裕量。
   */
  registrationConcurrency: number;
  rateLimits: {
    loginPerIp: RateLimitPolicy;
    loginPerUsername: RateLimitPolicy;
    registerPerIp: RateLimitPolicy;
    usernameAvailablePerIp: RateLimitPolicy;
  };
};

/** 设计 §5 基线：登录 10/15min/IP + 5/15min/用户名；注册 5/h/IP；预检宽松 */
export const defaultRateLimits: AppConfig["rateLimits"] = {
  loginPerIp: { limit: 10, windowMs: 15 * 60_000 },
  loginPerUsername: { limit: 5, windowMs: 15 * 60_000 },
  registerPerIp: { limit: 5, windowMs: 60 * 60_000 },
  usernameAvailablePerIp: { limit: 60, windowMs: 60_000 },
};

export const DEFAULT_DB_POOL_MAX = 20;
export const DEFAULT_INVITE_POOL_MAX = 4;
export const DEFAULT_REGISTRATION_CONCURRENCY = 6;
/** 共享池里给非建号路径留的余量（审计写入/会话读取/管理面等） */
export const POOL_RESERVED_CONNECTIONS = 4;

function readInt(raw: string | undefined, fallback: number, min: number, max: number): number {
  const value = Number.parseInt((raw ?? "").trim(), 10);
  if (!Number.isFinite(value)) return fallback;
  return Math.min(max, Math.max(min, value));
}

/** 显式布尔开关（`true`/`1` 为真；其余一律 false——含拼写错误，绝不「猜」成信任） */
function readBool(raw: string | undefined): boolean {
  const value = (raw ?? "").trim().toLowerCase();
  return value === "true" || value === "1";
}

export function loadConfig(env: NodeJS.ProcessEnv = process.env): AppConfig {
  const databaseUrl = env.DATABASE_URL?.trim();
  if (!databaseUrl) {
    throw new Error("DATABASE_URL 未设置（复制 apps/api/.env.example 为 apps/api/.env）");
  }
  const secret = env.BETTER_AUTH_SECRET?.trim();
  if (!secret || secret.length < 32) {
    throw new Error("BETTER_AUTH_SECRET 未设置或长度 <32（openssl rand -base64 48）");
  }
  const originEnv = (env.WEB_ORIGINS ?? "http://localhost:15434,http://127.0.0.1:15434").trim();
  const webOrigins = originEnv
    .split(",")
    .map((s) => s.trim())
    .filter((s) => s.length > 0);

  const isProduction = env.NODE_ENV === "production";
  const dbPoolMax = readInt(env.DB_POOL_MAX, DEFAULT_DB_POOL_MAX, 5, 100);
  // 建号并发闸不得越过「(池上限-余量)/2」——否则并发建号会自锁死（复核 F6）
  const maxSafeConcurrency = Math.max(1, Math.floor((dbPoolMax - POOL_RESERVED_CONNECTIONS) / 2));
  const requestedConcurrency = readInt(
    env.REGISTRATION_CONCURRENCY,
    DEFAULT_REGISTRATION_CONCURRENCY,
    1,
    64,
  );
  const registrationConcurrency = Math.min(requestedConcurrency, maxSafeConcurrency);
  const hostsEnv = env.BETTER_AUTH_ALLOWED_HOSTS?.trim();
  const allowedHosts = hostsEnv
    ? hostsEnv
        .split(",")
        .map((s) => s.trim())
        .filter((s) => s.length > 0)
    : isProduction
      ? ["hive.fde2e.com", "local-*.fde2e.com"]
      : ["localhost", "localhost:*", "127.0.0.1", "127.0.0.1:*"];

  return {
    databaseUrl,
    secret,
    port: Number(env.PORT ?? 15433),
    host: env.HOST ?? "127.0.0.1",
    webOrigins,
    allowedHosts,
    baseUrlFallback:
      env.BETTER_AUTH_URL?.trim() ||
      (isProduction ? "https://hive.fde2e.com" : `http://127.0.0.1:${env.PORT ?? 15433}`),
    isProduction,
    // 默认不信任任何客户端可写的转发头；生产边缘部署必须显式 TRUST_PROXY=true
    trustProxy: readBool(env.TRUST_PROXY),
    dbPoolMax,
    invitePoolMax: readInt(env.DB_INVITE_POOL_MAX, DEFAULT_INVITE_POOL_MAX, 1, 32),
    registrationConcurrency,
    rateLimits: defaultRateLimits,
  };
}

/** 仓根路径（apps/api/src → 仓根），供迁移目录等定位 */
export function repoRoot(): string {
  return fileURLToPath(new URL("../../../", import.meta.url));
}
