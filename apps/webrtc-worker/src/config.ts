/**
 * webrtc.worker 配置（环境注入；secret 一律不落日志）。
 *
 * 安全基线：`SERVICE_SECRET`（服务间 HMAC）与 `TURN_SECRET`（coturn
 * static-auth-secret）均必需且长度受限——缺失直接拒绝启动，绝不静默降级。
 */

export type WorkerConfig = {
  databaseUrl: string;
  /** 服务令牌 HMAC 密钥（>=32 字符） */
  serviceSecret: string;
  /** coturn --static-auth-secret（>=16 字符） */
  turnSecret: string;
  turnRealm: string;
  /** 公共 TURN 域名（响应中 iceServers 使用） */
  turnHost: string;
  turnPort: number;
  stunUrl: string;
  turnTtlSeconds: number;
  defaultConcurrentLimit: number;
  defaultDailyLimit: number;
  signatureWindowSeconds: number;
  probeHost: string;
  probePort: number;
  probeTimeoutMs: number;
  port: number;
  host: string;
  trustProxy: boolean;
  dbPoolMax: number;
  isProduction: boolean;
};

export const DEFAULT_TURN_TTL_SECONDS = 3600;
export const DEFAULT_CONCURRENT_LIMIT = 8;
export const DEFAULT_DAILY_LIMIT = 200;
export const DEFAULT_SIGNATURE_WINDOW_SECONDS = 300;
export const DEFAULT_PROBE_TIMEOUT_MS = 1500;
export const DEFAULT_DB_POOL_MAX = 10;
export const DEFAULT_PORT = 15450;

function readInt(raw: string | undefined, fallback: number, min: number, max: number): number {
  const value = Number.parseInt((raw ?? "").trim(), 10);
  if (!Number.isFinite(value)) return fallback;
  return Math.min(max, Math.max(min, value));
}

/** 请求值的原始形态（未夹逼）：未设＝null；不可解析＝"invalid"（启动告警用） */
function requestedInt(raw: string | undefined): number | "invalid" | null {
  if (raw === undefined || raw.trim() === "") return null;
  const value = Number.parseInt(raw.trim(), 10);
  return Number.isFinite(value) ? value : "invalid";
}

function readBool(raw: string | undefined): boolean {
  const value = (raw ?? "").trim().toLowerCase();
  return value === "true" || value === "1";
}

export function isLoopbackHost(host: string): boolean {
  const normalized = host.trim().toLowerCase();
  return (
    normalized === "localhost" ||
    normalized === "::1" ||
    normalized === "[::1]" ||
    normalized.startsWith("127.")
  );
}

export function loadConfig(env: NodeJS.ProcessEnv = process.env): WorkerConfig {
  const databaseUrl = env.DATABASE_URL?.trim();
  if (!databaseUrl) {
    throw new Error("DATABASE_URL 未设置（复制 apps/webrtc-worker/.env.example 为 .env）");
  }
  const serviceSecret = env.SERVICE_SECRET?.trim();
  if (!serviceSecret || serviceSecret.length < 32) {
    throw new Error("SERVICE_SECRET 未设置或长度 <32（openssl rand -base64 48）");
  }
  const turnSecret = env.TURN_SECRET?.trim();
  if (!turnSecret || turnSecret.length < 16) {
    throw new Error("TURN_SECRET 未设置或长度 <16（coturn --static-auth-secret 同值）");
  }
  const turnTtlSeconds = readInt(env.TURN_TTL_SECONDS, DEFAULT_TURN_TTL_SECONDS, 300, 86_400);
  const defaultConcurrentLimit = readInt(
    env.TURN_DEFAULT_CONCURRENT_LIMIT,
    DEFAULT_CONCURRENT_LIMIT,
    1,
    64,
  );
  const defaultDailyLimit = readInt(env.TURN_DEFAULT_DAILY_LIMIT, DEFAULT_DAILY_LIMIT, 1, 10_000);
  const signatureWindowSeconds = readInt(
    env.SERVICE_SIGNATURE_WINDOW_SECONDS,
    DEFAULT_SIGNATURE_WINDOW_SECONDS,
    30,
    900,
  );

  return {
    databaseUrl,
    serviceSecret,
    turnSecret,
    turnRealm: env.TURN_REALM?.trim() || "fde2e.com",
    turnHost: env.TURN_HOST?.trim() || "webrtc.fde2e.com",
    turnPort: readInt(env.TURN_PORT, 3479, 1, 65_535),
    stunUrl: env.TURN_STUN_URL?.trim() || "stun:webrtc.fde2e.com:3478",
    turnTtlSeconds,
    defaultConcurrentLimit,
    defaultDailyLimit,
    signatureWindowSeconds,
    probeHost: env.TURN_PROBE_HOST?.trim() || "127.0.0.1",
    probePort: readInt(env.TURN_PROBE_PORT, 3479, 1, 65_535),
    probeTimeoutMs: readInt(env.TURN_PROBE_TIMEOUT_MS, DEFAULT_PROBE_TIMEOUT_MS, 200, 10_000),
    port: readInt(env.PORT, DEFAULT_PORT, 1, 65_535),
    host: env.HOST?.trim() || "127.0.0.1",
    trustProxy: readBool(env.TRUST_PROXY),
    dbPoolMax: readInt(env.DB_POOL_MAX, DEFAULT_DB_POOL_MAX, 2, 50),
    isProduction: env.NODE_ENV === "production",
  };
}

/**
 * 启动配置告警（纯函数，由 index.ts 逐条 console.warn）：
 * - 数值配置请求值 ≠ 生效值（夹逼/回退）必须显式可见；
 * - `TRUST_PROXY=true` 且 HOST 非回环：限流/审计 IP 可被伪造（仅受信反代前置才可）。
 * 缺少必填 secret 由 loadConfig 抛错拒绝启动。
 */
export function configWarnings(env: NodeJS.ProcessEnv = process.env): string[] {
  const warnings: string[] = [];
  let config: WorkerConfig;
  try {
    config = loadConfig(env);
  } catch {
    return warnings;
  }
  const checks: Array<[string, string | undefined, number, number, number]> = [
    ["TURN_TTL_SECONDS", env.TURN_TTL_SECONDS, config.turnTtlSeconds, 300, 86_400],
    [
      "TURN_DEFAULT_CONCURRENT_LIMIT",
      env.TURN_DEFAULT_CONCURRENT_LIMIT,
      config.defaultConcurrentLimit,
      1,
      64,
    ],
    ["TURN_DEFAULT_DAILY_LIMIT", env.TURN_DEFAULT_DAILY_LIMIT, config.defaultDailyLimit, 1, 10_000],
    [
      "SERVICE_SIGNATURE_WINDOW_SECONDS",
      env.SERVICE_SIGNATURE_WINDOW_SECONDS,
      config.signatureWindowSeconds,
      30,
      900,
    ],
    ["TURN_PROBE_TIMEOUT_MS", env.TURN_PROBE_TIMEOUT_MS, config.probeTimeoutMs, 200, 10_000],
    ["DB_POOL_MAX", env.DB_POOL_MAX, config.dbPoolMax, 2, 50],
  ];
  for (const [name, raw, effective, min, max] of checks) {
    const requested = requestedInt(raw);
    if (requested === "invalid") {
      warnings.push(`${name} 非数字，已回退默认值 ${effective}`);
    } else if (requested !== null && requested !== effective) {
      warnings.push(`${name}=${requested} 越界 [${min}, ${max}]，已夹逼为 ${effective}`);
    }
  }
  if (config.trustProxy && !isLoopbackHost(config.host)) {
    warnings.push(
      `TRUST_PROXY=true 且 HOST=${config.host} 非回环：仅当本服务只经受信反代暴露时才可如此部署`,
    );
  }
  return warnings;
}
