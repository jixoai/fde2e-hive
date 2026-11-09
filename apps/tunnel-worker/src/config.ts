/** tunnel.worker 配置（环境变量；无价格/计费字段） */
export type TunnelWorkerConfig = {
  databaseUrl: string;
  port: number;
  host: string;
  /** hive → tunnel.worker 的 HMAC 密钥；缺失则服务 API 503（plugin/health 仍可用） */
  serviceSecret: string | null;
  /** site.worker 内网地址与超时 */
  siteWorkerUrl: string;
  siteWorkerTimeoutMs: number;
  /** tunnel.worker → site.worker 的 HMAC 密钥；缺失则建路由 503 */
  siteWorkerSecret: string | null;
  /** channel 路由 target（frps vhost 回环口，如 http://127.0.0.1:18080） */
  frpsVhostUrl: string;
  /** frps plugin 路径秘密段（生产必填；空则路径无保护，启动告警） */
  frpsPluginSecret: string | null;
  /** 每账号 active 通道上限 */
  maxActiveChannels: number;
  /** 每账号 24h 创建上限 */
  dailyCreateLimit: number;
  /** 默认通道有效期（天） */
  defaultExpiresDays: number;
  /** 过期回收扫描间隔（毫秒；0=只在启动/list 时回收） */
  reapIntervalMs: number;
};

export const DEFAULT_TUNNEL_WORKER_PORT = 15470;
export const DEFAULT_SITE_WORKER_URL = "http://127.0.0.1:15440";
export const DEFAULT_SITE_WORKER_TIMEOUT_MS = 5000;
export const DEFAULT_FRPS_VHOST_URL = "http://127.0.0.1:18080";
export const DEFAULT_MAX_ACTIVE_CHANNELS = 5;
export const DEFAULT_DAILY_CREATE_LIMIT = 10;
export const DEFAULT_EXPIRES_DAYS = 30;
export const DEFAULT_REAP_INTERVAL_MS = 60_000;

function readInt(raw: string | undefined, fallback: number, min: number, max: number): number {
  const value = Number.parseInt((raw ?? "").trim(), 10);
  if (!Number.isFinite(value)) return fallback;
  return Math.min(max, Math.max(min, value));
}

function readSecret(raw: string | undefined, name: string, minLength: number): string | null {
  const value = raw?.trim() || null;
  if (value !== null && value.length < minLength) {
    throw new Error(`${name} 长度须 ≥${minLength}`);
  }
  return value;
}

function readHttpUrl(raw: string | undefined, fallback: string): string {
  const value = (raw?.trim() || fallback).replace(/\/+$/, "");
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    throw new Error(`FRPS_VHOST_URL 非法：${value}`);
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") {
    throw new Error("FRPS_VHOST_URL 须为 http(s) URL");
  }
  return value;
}

export function loadConfig(env: NodeJS.ProcessEnv = process.env): TunnelWorkerConfig {
  const databaseUrl = env.DATABASE_URL?.trim();
  if (!databaseUrl) {
    throw new Error("DATABASE_URL 未设置（复制 apps/tunnel-worker/.env.example 为 .env）");
  }
  return {
    databaseUrl,
    port: readInt(env.PORT, DEFAULT_TUNNEL_WORKER_PORT, 1024, 65_535),
    host: env.HOST?.trim() || "127.0.0.1",
    serviceSecret: readSecret(env.TUNNEL_SERVICE_SECRET, "TUNNEL_SERVICE_SECRET", 32),
    siteWorkerUrl: (env.SITE_WORKER_BASE_URL?.trim() || DEFAULT_SITE_WORKER_URL).replace(/\/+$/, ""),
    siteWorkerTimeoutMs: readInt(
      env.SITE_WORKER_TIMEOUT_MS,
      DEFAULT_SITE_WORKER_TIMEOUT_MS,
      500,
      60_000,
    ),
    siteWorkerSecret: readSecret(env.SITE_WORKER_SERVICE_SECRET, "SITE_WORKER_SERVICE_SECRET", 32),
    frpsVhostUrl: readHttpUrl(env.FRPS_VHOST_URL, DEFAULT_FRPS_VHOST_URL),
    frpsPluginSecret: readSecret(env.FRPS_PLUGIN_SECRET, "FRPS_PLUGIN_SECRET", 16),
    maxActiveChannels: readInt(
      env.TUNNEL_MAX_ACTIVE_CHANNELS,
      DEFAULT_MAX_ACTIVE_CHANNELS,
      1,
      100,
    ),
    dailyCreateLimit: readInt(env.TUNNEL_DAILY_CREATE_LIMIT, DEFAULT_DAILY_CREATE_LIMIT, 1, 100),
    defaultExpiresDays: readInt(env.TUNNEL_DEFAULT_EXPIRES_DAYS, DEFAULT_EXPIRES_DAYS, 1, 365),
    reapIntervalMs: readInt(env.TUNNEL_REAP_INTERVAL_MS, DEFAULT_REAP_INTERVAL_MS, 0, 3_600_000),
  };
}

/** 启动告警（缺失关键配置显式可见，禁止静默降级） */
export function configWarnings(config: TunnelWorkerConfig): string[] {
  const warnings: string[] = [];
  if (!config.serviceSecret) {
    warnings.push("TUNNEL_SERVICE_SECRET 未设置：hive 通道 API 将 503");
  }
  if (!config.siteWorkerSecret) {
    warnings.push("SITE_WORKER_SERVICE_SECRET 未设置：通道创建无法同步 site.worker（503）");
  }
  if (!config.frpsPluginSecret) {
    warnings.push("FRPS_PLUGIN_SECRET 未设置：frps plugin 路径无秘密段，仅应在本机回环/E2E 使用");
  }
  return warnings;
}
