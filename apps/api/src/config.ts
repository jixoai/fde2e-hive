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
    rateLimits: defaultRateLimits,
  };
}

/** 仓根路径（apps/api/src → 仓根），供迁移目录等定位 */
export function repoRoot(): string {
  return fileURLToPath(new URL("../../../", import.meta.url));
}
