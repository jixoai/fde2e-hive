/** site-worker 配置（环境变量；无价格/计费字段） */
export type SiteWorkerConfig = {
  databaseUrl: string;
  port: number;
  host: string;
  /** 与 hive 共享的 HMAC 密钥；缺失则管理 API 503（网关仍可服务已有路由） */
  serviceSecret: string | null;
  /** 路由缓存 TTL（毫秒；0=每次查库；多实例最迟一个 TTL 生效） */
  routeCacheTtlMs: number;
  /** 上游代理超时（毫秒） */
  upstreamTimeoutMs: number;
};

export const DEFAULT_SITE_WORKER_PORT = 15440;
export const DEFAULT_ROUTE_CACHE_TTL_MS = 1000;
export const DEFAULT_UPSTREAM_TIMEOUT_MS = 30_000;

function readInt(raw: string | undefined, fallback: number, min: number, max: number): number {
  const value = Number.parseInt((raw ?? "").trim(), 10);
  if (!Number.isFinite(value)) return fallback;
  return Math.min(max, Math.max(min, value));
}

export function loadConfig(env: NodeJS.ProcessEnv = process.env): SiteWorkerConfig {
  const databaseUrl = env.DATABASE_URL?.trim();
  if (!databaseUrl) {
    throw new Error("DATABASE_URL 未设置（复制 apps/site-worker/.env.example 为 .env）");
  }
  const serviceSecret = env.SERVICE_SECRET?.trim() || null;
  if (serviceSecret !== null && serviceSecret.length < 32) {
    throw new Error("SERVICE_SECRET 长度须 ≥32（openssl rand -base64 48）");
  }
  return {
    databaseUrl,
    port: readInt(env.PORT, DEFAULT_SITE_WORKER_PORT, 1024, 65_535),
    host: env.HOST?.trim() || "127.0.0.1",
    serviceSecret,
    routeCacheTtlMs: readInt(
      env.SITE_ROUTES_CACHE_TTL_MS,
      DEFAULT_ROUTE_CACHE_TTL_MS,
      0,
      60_000,
    ),
    upstreamTimeoutMs: readInt(
      env.UPSTREAM_TIMEOUT_MS,
      DEFAULT_UPSTREAM_TIMEOUT_MS,
      500,
      120_000,
    ),
  };
}

/** 启动告警（缺失 SERVICE_SECRET 时管理 API 不可用——域名同步会 503） */
export function configWarnings(config: SiteWorkerConfig): string[] {
  const warnings: string[] = [];
  if (!config.serviceSecret) {
    warnings.push("SERVICE_SECRET 未设置：路由管理 API 将返回 503，hive 域名同步不可用");
  }
  return warnings;
}
