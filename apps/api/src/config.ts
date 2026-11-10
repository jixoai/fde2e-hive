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
  /** hive ↔ site-worker 共享 HMAC 密钥；缺失时域名同步接口返回 503（明确未配置） */
  serviceSecret: string | null;
  /** site-worker 内网地址（服务令牌调用的 base URL） */
  siteWorkerUrl: string;
  /** 服务互联调用超时（毫秒） */
  siteWorkerTimeoutMs: number;
  /** 每个父账号可拥有的子账号上限 */
  subAccountLimit: number;
  /** 域名释放后的冷却天数（同 fqdn 防抢注） */
  domainCooldownDays: number;
  /** hive → tunnel.worker 共享 HMAC 密钥；缺失时通道 API 返回 503 */
  tunnelServiceSecret: string | null;
  /** tunnel.worker 内网地址与超时 */
  tunnelWorkerUrl: string;
  tunnelWorkerTimeoutMs: number;
  /** 给用户 frpc 的官方 frps 连接信息 */
  tunnelFrpsServerAddr: string;
  tunnelFrpsServerPort: number;
  tunnelFrpsTls: boolean;
  /** 创建表单默认本地目标（omni userPort） */
  tunnelDefaultTargetHost: string;
  tunnelDefaultTargetPort: number;
  /** 默认有效期（天）与 UI 展示的配额镜像（权威配额在 tunnel.worker） */
  tunnelDefaultExpiresDays: number;
  tunnelMaxActiveChannels: number;
  tunnelDailyCreateLimit: number;
  /** hive → webrtc-worker（TURN 凭证签发）内网地址与超时；SERVICE_SECRET 复用服务互联密钥 */
  webrtcWorkerUrl: string;
  webrtcWorkerTimeoutMs: number;
  rateLimits: {
    loginPerIp: RateLimitPolicy;
    loginPerUsername: RateLimitPolicy;
    registerPerIp: RateLimitPolicy;
    usernameAvailablePerIp: RateLimitPolicy;
    domainApplyPerIp: RateLimitPolicy;
    tunnelApplyPerIp: RateLimitPolicy;
    /** auth worker `/v1/introspect`：服务间会话核验按 IP 分桶 */
    authIntrospectPerIp: RateLimitPolicy;
    /** 我的 WebRTC `GET /api/webrtc/ice`：按**会话用户**独立桶（签发有副作用，防单账号烧配额） */
    webrtcIcePerUser: RateLimitPolicy;
    /** 令牌管理面 `POST/GET/DELETE /api/tokens`：按用户独立桶（创建/吊销有副作用，防连点） */
    tokensManagePerUser: RateLimitPolicy;
    /** CLI 授权签发（会话批准 `/api/cli/token` issue 模式）：按用户分桶，防批量刷码 */
    cliAuthorizePerUser: RateLimitPolicy;
    /** CLI 授权码换票（公开 `POST /api/cli/token` exchange 模式）：按 IP 分桶，防 code 暴力猜测 */
    cliTokenPerIp: RateLimitPolicy;
    /** 审计读面 `GET /api/audit`：按会话用户独立桶（只读但含全表扫描/分页查询开销） */
    auditReadPerUser: RateLimitPolicy;
  };
};

/**
 * 设计 §5 基线：登录 10/15min/IP + 5/15min/用户名；注册 5/h/IP；预检宽松；域名申请 10/h/IP；
 * auth worker 会话核验 60/min/IP（change feat-auth-worker-introspect，独立桶）；
 * 我的 WebRTC 凭证 20/min/用户（change fix-webrtc-ice-hardening，按会话用户独立桶——
 * 签发有副作用，须防单账号连点/脚本烧配额；未登录 401 不占桶）；
 * 令牌管理面 20/min/用户（change hive-cli §A，三端点共桶——创建含哈希开销、吊销即时生效）；
 * 审计读面 60/min/用户（change hive-console-redesign G3.1，按会话用户独立桶）。
 */
export const defaultRateLimits: AppConfig["rateLimits"] = {
  loginPerIp: { limit: 10, windowMs: 15 * 60_000 },
  loginPerUsername: { limit: 5, windowMs: 15 * 60_000 },
  registerPerIp: { limit: 5, windowMs: 60 * 60_000 },
  usernameAvailablePerIp: { limit: 60, windowMs: 60_000 },
  domainApplyPerIp: { limit: 10, windowMs: 60 * 60_000 },
  tunnelApplyPerIp: { limit: 10, windowMs: 60 * 60_000 },
  authIntrospectPerIp: { limit: 60, windowMs: 60_000 },
  webrtcIcePerUser: { limit: 20, windowMs: 60_000 },
  tokensManagePerUser: { limit: 20, windowMs: 60_000 },
  cliAuthorizePerUser: { limit: 10, windowMs: 60_000 },
  cliTokenPerIp: { limit: 20, windowMs: 60_000 },
  auditReadPerUser: { limit: 60, windowMs: 60_000 },
};

export const DEFAULT_DB_POOL_MAX = 20;
export const DEFAULT_INVITE_POOL_MAX = 4;
export const DEFAULT_REGISTRATION_CONCURRENCY = 6;
export const DEFAULT_SUB_ACCOUNT_LIMIT = 5;
export const DEFAULT_DOMAIN_COOLDOWN_DAYS = 30;
export const DEFAULT_SITE_WORKER_URL = "http://127.0.0.1:15440";
export const DEFAULT_SITE_WORKER_TIMEOUT_MS = 5000;
export const DEFAULT_TUNNEL_WORKER_URL = "http://127.0.0.1:15470";
export const DEFAULT_TUNNEL_WORKER_TIMEOUT_MS = 5000;
export const DEFAULT_TUNNEL_FRPS_SERVER_ADDR = "tunnel.fde2e.com";
export const DEFAULT_TUNNEL_FRPS_SERVER_PORT = 13790;
export const DEFAULT_TUNNEL_TARGET_HOST = "127.0.0.1";
export const DEFAULT_TUNNEL_TARGET_PORT = 8788;
export const DEFAULT_TUNNEL_EXPIRES_DAYS = 30;
export const DEFAULT_TUNNEL_MAX_ACTIVE_CHANNELS = 5;
export const DEFAULT_TUNNEL_DAILY_CREATE_LIMIT = 10;
/** 本机默认：webrtc-worker 开发监听 127.0.0.1:15450（生产容器网络为 webrtc-worker:8806） */
export const DEFAULT_WEBRTC_WORKER_URL = "http://127.0.0.1:15450";
export const DEFAULT_WEBRTC_WORKER_TIMEOUT_MS = 5000;
/** 共享池里给非建号路径留的余量（审计写入/会话读取/管理面等） */
export const POOL_RESERVED_CONNECTIONS = 4;

function readInt(raw: string | undefined, fallback: number, min: number, max: number): number {
  const value = Number.parseInt((raw ?? "").trim(), 10);
  if (!Number.isFinite(value)) return fallback;
  return Math.min(max, Math.max(min, value));
}

/** 请求值的原始形态（未夹逼）：未设＝null；不可解析＝"invalid"（复核 N5 告警用） */
function requestedInt(raw: string | undefined): number | "invalid" | null {
  if (raw === undefined || raw.trim() === "") return null;
  const value = Number.parseInt(raw.trim(), 10);
  return Number.isFinite(value) ? value : "invalid";
}

/** 回环地址判定（127.0.0.0/8、::1、localhost）——非回环＝潜在直连可达（N5 告警用） */
export function isLoopbackHost(host: string): boolean {
  const normalized = host.trim().toLowerCase();
  return (
    normalized === "localhost" ||
    normalized === "::1" ||
    normalized === "[::1]" ||
    normalized.startsWith("127.")
  );
}

/** 显式布尔开关（`true`/`1` 为真；其余一律 false——含拼写错误，绝不「猜」成信任） */
function readBool(raw: string | undefined): boolean {
  const value = (raw ?? "").trim().toLowerCase();
  return value === "true" || value === "1";
}

export function loadConfig(env: NodeJS.ProcessEnv = process.env): AppConfig {
  const databaseUrl = env.DATABASE_URL?.trim();
  if (!databaseUrl) {
    throw new Error(
      "DATABASE_URL 未设置（运行 `pnpm init:env --local` 生成 apps/api/.env，或复制 apps/api/.env.example 为 apps/api/.env 手工填写）",
    );
  }
  const secret = env.BETTER_AUTH_SECRET?.trim();
  if (!secret || secret.length < 32) {
    throw new Error(
      "BETTER_AUTH_SECRET 未设置或长度 <32（运行 `pnpm init:env --local` 生成，或 openssl rand -base64 48）",
    );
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
  const serviceSecret = env.SERVICE_SECRET?.trim() || null;
  if (serviceSecret !== null && serviceSecret.length < 32) {
    throw new Error("SERVICE_SECRET 长度须 ≥32（openssl rand -base64 48）");
  }
  const tunnelServiceSecret = env.TUNNEL_SERVICE_SECRET?.trim() || null;
  if (tunnelServiceSecret !== null && tunnelServiceSecret.length < 32) {
    throw new Error("TUNNEL_SERVICE_SECRET 长度须 ≥32（openssl rand -base64 48）");
  }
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
    serviceSecret,
    siteWorkerUrl: env.SITE_WORKER_BASE_URL?.trim() || DEFAULT_SITE_WORKER_URL,
    siteWorkerTimeoutMs: readInt(
      env.SITE_WORKER_TIMEOUT_MS,
      DEFAULT_SITE_WORKER_TIMEOUT_MS,
      500,
      60_000,
    ),
    subAccountLimit: readInt(env.SUB_ACCOUNT_LIMIT, DEFAULT_SUB_ACCOUNT_LIMIT, 1, 100),
    domainCooldownDays: readInt(
      env.DOMAIN_COOLDOWN_DAYS,
      DEFAULT_DOMAIN_COOLDOWN_DAYS,
      0,
      365,
    ),
    tunnelServiceSecret,
    tunnelWorkerUrl: env.TUNNEL_WORKER_BASE_URL?.trim() || DEFAULT_TUNNEL_WORKER_URL,
    tunnelWorkerTimeoutMs: readInt(
      env.TUNNEL_WORKER_TIMEOUT_MS,
      DEFAULT_TUNNEL_WORKER_TIMEOUT_MS,
      500,
      60_000,
    ),
    tunnelFrpsServerAddr:
      env.TUNNEL_FRPS_SERVER_ADDR?.trim() || DEFAULT_TUNNEL_FRPS_SERVER_ADDR,
    tunnelFrpsServerPort: readInt(
      env.TUNNEL_FRPS_SERVER_PORT,
      DEFAULT_TUNNEL_FRPS_SERVER_PORT,
      1,
      65_535,
    ),
    tunnelFrpsTls: env.TUNNEL_FRPS_TLS === undefined ? true : readBool(env.TUNNEL_FRPS_TLS),
    tunnelDefaultTargetHost:
      env.TUNNEL_DEFAULT_TARGET_HOST?.trim() || DEFAULT_TUNNEL_TARGET_HOST,
    tunnelDefaultTargetPort: readInt(
      env.TUNNEL_DEFAULT_TARGET_PORT,
      DEFAULT_TUNNEL_TARGET_PORT,
      1,
      65_535,
    ),
    tunnelDefaultExpiresDays: readInt(
      env.TUNNEL_DEFAULT_EXPIRES_DAYS,
      DEFAULT_TUNNEL_EXPIRES_DAYS,
      1,
      365,
    ),
    tunnelMaxActiveChannels: readInt(
      env.TUNNEL_MAX_ACTIVE_CHANNELS,
      DEFAULT_TUNNEL_MAX_ACTIVE_CHANNELS,
      1,
      100,
    ),
    tunnelDailyCreateLimit: readInt(
      env.TUNNEL_DAILY_CREATE_LIMIT,
      DEFAULT_TUNNEL_DAILY_CREATE_LIMIT,
      1,
      100,
    ),
    webrtcWorkerUrl: env.WEBRTC_WORKER_BASE_URL?.trim() || DEFAULT_WEBRTC_WORKER_URL,
    webrtcWorkerTimeoutMs: readInt(
      env.WEBRTC_WORKER_TIMEOUT_MS,
      DEFAULT_WEBRTC_WORKER_TIMEOUT_MS,
      500,
      60_000,
    ),
    rateLimits: defaultRateLimits,
  };
}

/** 仓根路径（apps/api/src → 仓根），供迁移目录等定位 */
export function repoRoot(): string {
  return fileURLToPath(new URL("../../../", import.meta.url));
}

/**
 * 启动配置告警（复核 N5；纯函数便于测试，由 index.ts 在启动时逐条 `console.warn`）：
 * - 池/闸值「请求值 ≠ 生效值」（夹逼/回退）必须显式可见，禁止静默降级；
 * - `TRUST_PROXY=true` 且 `HOST` 非回环：直连可达时限流与审计 IP 可被伪造，
 *   仅当本服务**只经受信反代暴露**时才可如此部署（README「客户端 IP 信任边界」）。
 * 配置本身非法（缺 DATABASE_URL/secret）由 `loadConfig` 抛错拒绝启动，不在此处。
 */
export function configWarnings(env: NodeJS.ProcessEnv = process.env): string[] {
  const warnings: string[] = [];
  let config: AppConfig;
  try {
    config = loadConfig(env);
  } catch {
    return warnings; // 非法配置走 loadConfig 的拒绝启动路径
  }
  const clampNote = (name: string, requested: number | "invalid" | null, effective: number, range: string) => {
    if (requested === null) return;
    if (requested === "invalid" || requested !== effective) {
      warnings.push(
        `${name}=${env[name] ?? ""} 未被采纳（合法范围/上限 ${range}），生效值 ${effective}`,
      );
    }
  };
  clampNote("DB_POOL_MAX", requestedInt(env.DB_POOL_MAX), config.dbPoolMax, "[5,100]");
  clampNote(
    "REGISTRATION_CONCURRENCY",
    requestedInt(env.REGISTRATION_CONCURRENCY),
    config.registrationConcurrency,
    "≤ (DB_POOL_MAX-4)/2",
  );
  clampNote("DB_INVITE_POOL_MAX", requestedInt(env.DB_INVITE_POOL_MAX), config.invitePoolMax, "[1,32]");
  clampNote("SUB_ACCOUNT_LIMIT", requestedInt(env.SUB_ACCOUNT_LIMIT), config.subAccountLimit, "[1,100]");
  clampNote(
    "DOMAIN_COOLDOWN_DAYS",
    requestedInt(env.DOMAIN_COOLDOWN_DAYS),
    config.domainCooldownDays,
    "[0,365]",
  );
  clampNote(
    "SITE_WORKER_TIMEOUT_MS",
    requestedInt(env.SITE_WORKER_TIMEOUT_MS),
    config.siteWorkerTimeoutMs,
    "[500,60000]",
  );
  clampNote(
    "TUNNEL_WORKER_TIMEOUT_MS",
    requestedInt(env.TUNNEL_WORKER_TIMEOUT_MS),
    config.tunnelWorkerTimeoutMs,
    "[500,60000]",
  );
  clampNote(
    "TUNNEL_FRPS_SERVER_PORT",
    requestedInt(env.TUNNEL_FRPS_SERVER_PORT),
    config.tunnelFrpsServerPort,
    "[1,65535]",
  );
  clampNote(
    "TUNNEL_DEFAULT_TARGET_PORT",
    requestedInt(env.TUNNEL_DEFAULT_TARGET_PORT),
    config.tunnelDefaultTargetPort,
    "[1,65535]",
  );
  clampNote(
    "TUNNEL_DEFAULT_EXPIRES_DAYS",
    requestedInt(env.TUNNEL_DEFAULT_EXPIRES_DAYS),
    config.tunnelDefaultExpiresDays,
    "[1,365]",
  );
  clampNote(
    "TUNNEL_MAX_ACTIVE_CHANNELS",
    requestedInt(env.TUNNEL_MAX_ACTIVE_CHANNELS),
    config.tunnelMaxActiveChannels,
    "[1,100]",
  );
  clampNote(
    "TUNNEL_DAILY_CREATE_LIMIT",
    requestedInt(env.TUNNEL_DAILY_CREATE_LIMIT),
    config.tunnelDailyCreateLimit,
    "[1,100]",
  );
  clampNote(
    "WEBRTC_WORKER_TIMEOUT_MS",
    requestedInt(env.WEBRTC_WORKER_TIMEOUT_MS),
    config.webrtcWorkerTimeoutMs,
    "[500,60000]",
  );
  if (!config.serviceSecret) {
    warnings.push("SERVICE_SECRET 未设置：/api/webrtc/ice 与域名同步将返回 503（服务互联不可用）");
  }
  if (!config.tunnelServiceSecret) {
    warnings.push("TUNNEL_SERVICE_SECRET 未设置：/api/tunnels 将返回 503（通道服务不可用）");
  }
  if (!config.tunnelFrpsServerAddr) {
    warnings.push("TUNNEL_FRPS_SERVER_ADDR 未设置：frpc 配置的 serverAddr 为空");
  }
  if (config.trustProxy && !isLoopbackHost(config.host)) {
    warnings.push(
      `TRUST_PROXY=true 且 HOST=${config.host} 非回环——仅当本服务只经受信反代暴露时才可如此配置；` +
        "直连可达时客户端可伪造 X-Forwarded-For（限流/审计 IP 失真，部署纪律见 README）",
    );
  }
  return warnings;
}
