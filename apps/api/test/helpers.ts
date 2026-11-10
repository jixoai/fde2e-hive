import { schemaCheckFor } from "@better-auth/core/db/internal";
import { Pool } from "pg";
import { defaultRateLimits, type AppConfig } from "../src/config.ts";
import { createPool } from "../src/db/pool.ts";
import { createApp, createDeps } from "../src/http/app.ts";
import type { AppEnv } from "../src/http/middleware.ts";
import { synthesizeEmail } from "../src/auth/index.ts";
import { updateAccountFlags } from "../src/domain/accounts.ts";
import {
  SiteWorkerRequestError,
  type SiteRoute,
  type SiteWorkerClient,
  type UpsertRouteInput,
} from "../src/domain/siteWorker.ts";
import {
  TunnelServiceNotConfiguredError,
  TunnelWorkerRequestError,
  type CreateTunnelChannelInput,
  type CreateTunnelChannelResult,
  type RevokeTunnelChannelResult,
  type TunnelChannel,
  type TunnelWorkerClient,
} from "../src/domain/tunnelWorker.ts";
import {
  WebrtcServiceNotConfiguredError,
  WebrtcWorkerRequestError,
  type IssuedTurnCredential,
  type IssueTurnCredentialInput,
  type WebrtcWorkerClient,
} from "../src/domain/webrtcWorker.ts";
import type { Hono } from "hono";
import type { AppDeps } from "../src/http/deps.ts";

/** 测试库：与开发库同实例、独立 database（global-setup 建库并跑迁移） */
export const TEST_DATABASE_URL =
  process.env.TEST_DATABASE_URL ?? "postgres://hive:hive@127.0.0.1:15432/hive_test";

export function testConfig(overrides: Partial<AppConfig> = {}): AppConfig {
  return {
    databaseUrl: TEST_DATABASE_URL,
    secret: "test-secret-0123456789abcdef0123456789abcdef",
    port: 15433,
    host: "127.0.0.1",
    webOrigins: ["http://localhost:15434"],
    allowedHosts: ["localhost", "localhost:*", "127.0.0.1", "127.0.0.1:*"],
    baseUrlFallback: "http://localhost",
    isProduction: false,
    // 测试默认模拟「受信反代边缘」姿态：XFF 末段即客户端地址（与既有用例的逐 IP 分桶一致）。
    // 信任边界专项用例显式覆盖 trustProxy=false 与畸形 XFF（见 ip-trust.test.ts）。
    trustProxy: true,
    dbPoolMax: 20,
    invitePoolMax: 4,
    registrationConcurrency: 6,
    serviceSecret: "test-service-secret-0123456789abcdef0123456789abcdef",
    siteWorkerUrl: "http://127.0.0.1:15440",
    siteWorkerTimeoutMs: 2000,
    subAccountLimit: 5,
    domainCooldownDays: 30,
    tunnelServiceSecret: "{{SECRET_tunnel_service_secret_0001}}",
    tunnelWorkerUrl: "http://127.0.0.1:15470",
    tunnelWorkerTimeoutMs: 2000,
    tunnelFrpsServerAddr: "tunnel.fde2e.com",
    tunnelFrpsServerPort: 13790,
    tunnelFrpsTls: true,
    tunnelDefaultTargetHost: "127.0.0.1",
    tunnelDefaultTargetPort: 8788,
    tunnelDefaultExpiresDays: 30,
    tunnelMaxActiveChannels: 5,
    tunnelDailyCreateLimit: 10,
    webrtcWorkerUrl: "http://127.0.0.1:15450",
    webrtcWorkerTimeoutMs: 2000,
    rateLimits: {
      loginPerIp: { ...defaultRateLimits.loginPerIp },
      loginPerUsername: { ...defaultRateLimits.loginPerUsername },
      registerPerIp: { ...defaultRateLimits.registerPerIp },
      usernameAvailablePerIp: { ...defaultRateLimits.usernameAvailablePerIp },
      domainApplyPerIp: { ...defaultRateLimits.domainApplyPerIp },
      tunnelApplyPerIp: { ...defaultRateLimits.tunnelApplyPerIp },
      authIntrospectPerIp: { ...defaultRateLimits.authIntrospectPerIp },
      webrtcIcePerUser: { ...defaultRateLimits.webrtcIcePerUser },
      tokensManagePerUser: { ...defaultRateLimits.tokensManagePerUser },
      cliAuthorizePerUser: { ...defaultRateLimits.cliAuthorizePerUser },
      cliTokenPerIp: { ...defaultRateLimits.cliTokenPerIp },
      auditReadPerUser: { ...defaultRateLimits.auditReadPerUser },
    },
    ...overrides,
  };
}

export type TestApp = {
  app: Hono<AppEnv>;
  pool: Pool;
  deps: AppDeps;
  close(): Promise<void>;
};

/**
 * 建测试 app。`poolOptions`/`invitePoolOptions` 可缩短连接等待（池超时回归）或加语句上限
 * （statement_timeout 兜底回归）；默认与生产 createPool 一致（连接等待 10s、无语句上限）。
 */
export async function createTestApp(
  overrides: Partial<AppConfig> = {},
  poolOptions: { connectionTimeoutMs?: number; statementTimeoutMs?: number | null } = {},
  invitePoolOptions: { connectionTimeoutMs?: number; statementTimeoutMs?: number | null } = {},
  siteWorker?: SiteWorkerClient,
  tunnelWorker?: TunnelWorkerClient,
  webrtcWorker?: WebrtcWorkerClient,
): Promise<TestApp> {
  const config = testConfig(overrides);
  const pool = createPool(config.databaseUrl, { max: config.dbPoolMax, ...poolOptions });
  const invitePool = createPool(config.databaseUrl, { max: config.invitePoolMax, ...invitePoolOptions });
  const deps = createDeps(config, pool, invitePool, siteWorker, tunnelWorker, webrtcWorker);
  const app = createApp(deps);
  const authContext = await deps.auth.$context;
  return {
    app,
    pool,
    deps,
    close: async () => {
      // 等引擎运行时 schema 校验跑完（引擎在实例构建时异步触发）再关池，避免掐断产生噪声错误
      try {
        await schemaCheckFor(authContext.adapter as object)?.();
      } catch {
        // 校验结果不影响关闭
      }
      await pool.end();
      await invitePool.end();
    },
  };
}

/** 每个测试文件开头重置：清空域表与引擎表，恢复 settings 初值 */
export async function resetTestDatabase(pool: Pool): Promise<void> {
  await pool.query(
    `TRUNCATE "user", session, account, verification, invites, invite_redemptions,
              account_capabilities, auth_events, settings, user_domains, apikey,
              cli_auth_codes RESTART IDENTITY CASCADE`,
  );
  await pool.query(
    `INSERT INTO settings (key, value) VALUES
       ('auth.registration_mode', '"open"'),
       ('auth.initial_password_ttl_hours', '72')`,
  );
}

export type ApiResult = {
  status: number;
  body: unknown;
  headers: Headers;
  setCookies: string[];
};

/** 带 cookie jar 的测试客户端（Origin/IP/socket 可注入；默认带 dev Origin 以通过 Origin 校验） */
export class TestClient {
  private readonly app: Hono<AppEnv>;
  private readonly defaults: { ip?: string; origin?: string | null; env?: unknown };
  private readonly cookies = new Map<string, string>();

  constructor(
    app: Hono<AppEnv>,
    defaults: { ip?: string; origin?: string | null; env?: unknown } = {},
  ) {
    this.app = app;
    this.defaults = defaults;
  }

  clearCookies(): void {
    this.cookies.clear();
  }

  async request(
    method: string,
    path: string,
    options: {
      body?: unknown;
      ip?: string;
      origin?: string | null;
      headers?: Record<string, string>;
    } = {},
  ): Promise<ApiResult> {
    const headers = new Headers(options.headers ?? {});
    headers.set("x-forwarded-for", options.ip ?? this.defaults.ip ?? "10.0.0.1");
    const origin = options.origin === undefined ? (this.defaults.origin ?? "http://localhost:15434") : options.origin;
    if (origin !== null) headers.set("origin", origin);
    const methodUpper = method.toUpperCase();
    const canHaveBody = methodUpper !== "GET" && methodUpper !== "HEAD";
    if (options.body !== undefined && canHaveBody) headers.set("content-type", "application/json");
    if (this.cookies.size > 0) {
      headers.set(
        "cookie",
        [...this.cookies.entries()].map(([name, value]) => `${name}=${value}`).join("; "),
      );
    }
    const res = await this.app.request(
      path,
      {
        method,
        headers,
        body: options.body === undefined || !canHaveBody ? undefined : JSON.stringify(options.body),
      },
      (this.defaults.env ?? undefined) as never,
    );
    const setCookies = res.headers.getSetCookie();
    for (const setCookie of setCookies) {
      const pair = setCookie.split(";")[0] ?? "";
      const eq = pair.indexOf("=");
      if (eq < 0) continue;
      const name = pair.slice(0, eq).trim();
      const value = pair.slice(eq + 1).trim();
      const expired =
        value === "" ||
        /max-age=0/i.test(setCookie) ||
        /expires=thu, 01 jan 1970/i.test(setCookie);
      if (expired) this.cookies.delete(name);
      else this.cookies.set(name, value);
    }
    const text = await res.text();
    let body: unknown = null;
    if (text) {
      try {
        body = JSON.parse(text);
      } catch {
        body = text;
      }
    }
    return { status: res.status, body, headers: res.headers, setCookies };
  }

  get(path: string, options?: Parameters<TestClient["request"]>[2]) {
    return this.request("GET", path, options);
  }

  post(path: string, body?: unknown, options?: Parameters<TestClient["request"]>[2]) {
    return this.request("POST", path, { ...options, body });
  }

  put(path: string, body?: unknown, options?: Parameters<TestClient["request"]>[2]) {
    return this.request("PUT", path, { ...options, body });
  }

  delete(path: string, options?: Parameters<TestClient["request"]>[2]) {
    return this.request("DELETE", path, options);
  }

  /** 当前 cookie 名清单（断言 Set-Cookie 行为） */
  cookieNames(): string[] {
    return [...this.cookies.keys()];
  }
}

/** 直建 admin（等价 bootstrap CLI 路径：引擎建号 + 角色/归属旗标） */
export async function createAdminAccount(
  t: TestApp,
  username: string,
  password = "admin-pass-123456",
): Promise<{ id: string; username: string; password: string }> {
  const signedUp = await t.deps.auth.api.signUpEmail({
    body: { email: synthesizeEmail(username), password, name: username, username },
  });
  await updateAccountFlags(t.pool, signedUp.user.id, {
    role: "admin",
    createdVia: "internal",
    createdBy: "test-bootstrap",
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
  });
  return { id: signedUp.user.id, username, password };
}

export async function loginAs(
  client: TestClient,
  username: string,
  password: string,
  options?: Parameters<TestClient["request"]>[2],
): Promise<ApiResult> {
  return client.post("/api/auth/login", { username, password }, options);
}

export function asRecord(value: unknown): Record<string, unknown> {
  return (value ?? {}) as Record<string, unknown>;
}

export function asArray(value: unknown): Array<Record<string, unknown>> {
  return Array.isArray(value) ? (value as Array<Record<string, unknown>>) : [];
}

/**
 * 域名 API 测试的 fake site-worker 客户端（不触网）：
 * 记录 upsert/revoke 调用，可注入下一次失败（不可用/冲突）验证 fail-closed 补偿。
 */
export class FakeSiteWorkerClient implements SiteWorkerClient {
  readonly routes = new Map<string, SiteRoute>();
  readonly upserts: UpsertRouteInput[] = [];
  readonly revokes: string[] = [];
  failNextUpsert: "unavailable" | "conflict" | null = null;
  failNextRevoke = false;

  async upsertRoute(input: UpsertRouteInput): Promise<SiteRoute> {
    if (this.failNextUpsert === "unavailable") {
      this.failNextUpsert = null;
      throw new SiteWorkerRequestError(0, "E_UNAVAILABLE", "fake site-worker 不可用");
    }
    if (this.failNextUpsert === "conflict") {
      this.failNextUpsert = null;
      throw new SiteWorkerRequestError(409, "E_ROUTE_CONFLICT", "fake 路由冲突");
    }
    this.upserts.push(input);
    const existing = this.routes.get(input.host);
    const route: SiteRoute = {
      host: input.host,
      targetKind: input.targetKind,
      target: input.target,
      status: "active",
      version: existing ? existing.version + 1 : 1,
      domainId: input.domainId ?? null,
      createdAt: existing?.createdAt ?? new Date().toISOString(),
      updatedAt: new Date().toISOString(),
      revokedAt: null,
    };
    this.routes.set(input.host, route);
    return route;
  }

  async revokeRoute(host: string): Promise<{ revoked: boolean; route: SiteRoute | null }> {
    if (this.failNextRevoke) {
      this.failNextRevoke = false;
      throw new SiteWorkerRequestError(0, "E_UNAVAILABLE", "fake site-worker 不可用");
    }
    this.revokes.push(host);
    const existing = this.routes.get(host) ?? null;
    if (!existing) return { revoked: false, route: null };
    const route: SiteRoute = {
      ...existing,
      status: "revoked",
      version: existing.version + 1,
      revokedAt: new Date().toISOString(),
    };
    this.routes.set(host, route);
    return { revoked: true, route };
  }

  async listRoutes(params: { status?: "active" | "revoked"; host?: string } = {}): Promise<SiteRoute[]> {
    return [...this.routes.values()].filter(
      (route) =>
        (!params.status || route.status === params.status) && (!params.host || route.host === params.host),
    );
  }
}

/**
 * 隧道 API 测试的 fake tunnel.worker 客户端（不触网）：
 * 记录 create/list/get/revoke 调用，可注入失败（不可用/配额/冲突/未配置）验证映射与补偿。
 */
export class FakeTunnelWorkerClient implements TunnelWorkerClient {
  readonly channels = new Map<string, TunnelChannel>();
  readonly creates: CreateTunnelChannelInput[] = [];
  readonly revokes: string[] = [];
  failNextCreate: "unavailable" | "quota" | "conflict" | "not_configured" | null = null;
  failNextRevoke = false;
  private seq = 0;

  async createChannel(input: CreateTunnelChannelInput): Promise<CreateTunnelChannelResult> {
    if (this.failNextCreate === "unavailable") {
      this.failNextCreate = null;
      throw new TunnelWorkerRequestError(0, "E_UNAVAILABLE", "fake tunnel.worker 不可用");
    }
    if (this.failNextCreate === "not_configured") {
      this.failNextCreate = null;
      throw new TunnelServiceNotConfiguredError();
    }
    if (this.failNextCreate === "quota") {
      this.failNextCreate = null;
      throw new TunnelWorkerRequestError(409, "E_TUNNEL_QUOTA", "通道数量已达上限", {
        code: "E_TUNNEL_QUOTA",
        message: "通道数量已达上限",
        quota: "active",
        limit: 5,
        used: 5,
      });
    }
    if (this.failNextCreate === "conflict") {
      this.failNextCreate = null;
      throw new TunnelWorkerRequestError(409, "E_TUNNEL_CONFLICT", "该域名已被占用", {
        code: "E_TUNNEL_CONFLICT",
        message: "该域名已被占用",
        fqdn: `${input.slug}-${input.username}.site.fde2e.com`,
      });
    }
    this.seq += 1;
    const id = `00000000-0000-4000-8000-${String(this.seq).padStart(12, "0")}`;
    const subdomain = `${input.slug}-${input.username}`;
    const channel: TunnelChannel = {
      id,
      userId: input.userId,
      username: input.username,
      slug: input.slug,
      subdomain,
      proxyName: `tunnel-${id}`,
      fqdn: `${subdomain}.site.fde2e.com`,
      url: `https://${subdomain}.site.fde2e.com`,
      targetHost: input.targetHost,
      targetPort: input.targetPort,
      status: "active",
      expiresAt: new Date(Date.now() + 30 * 24 * 60 * 60 * 1000).toISOString(),
      createdAt: new Date().toISOString(),
      revokedAt: null,
    };
    this.creates.push(input);
    this.channels.set(id, channel);
    return {
      channel,
      token: `tok_${id}`,
      frpc: {
        proxyName: channel.proxyName,
        subdomain,
        subdomainHost: "site.fde2e.com",
        targetHost: input.targetHost,
        targetPort: input.targetPort,
      },
    };
  }

  async listChannels(params: {
    userId?: string;
    all?: boolean;
    status?: "active" | "revoked" | "expired";
  } = {}): Promise<{ total: number; items: TunnelChannel[] }> {
    const items = [...this.channels.values()]
      .filter((channel) => (params.all ? !params.userId || channel.userId === params.userId : channel.userId === params.userId))
      .filter((channel) => !params.status || channel.status === params.status)
      .sort((a, b) => b.createdAt.localeCompare(a.createdAt));
    return { total: items.length, items };
  }

  async getChannel(id: string): Promise<TunnelChannel> {
    const channel = this.channels.get(id);
    if (!channel) throw new TunnelWorkerRequestError(404, "E_NOT_FOUND", "通道不存在");
    return channel;
  }

  async revokeChannel(
    id: string,
    input: { actorId: string | null; reason?: string },
  ): Promise<RevokeTunnelChannelResult> {
    if (this.failNextRevoke) {
      this.failNextRevoke = false;
      throw new TunnelWorkerRequestError(0, "E_UNAVAILABLE", "fake tunnel.worker 不可用");
    }
    this.revokes.push(id);
    const channel = this.channels.get(id);
    if (!channel) throw new TunnelWorkerRequestError(404, "E_NOT_FOUND", "通道不存在");
    const revoked = channel.status === "active";
    const updated: TunnelChannel = revoked
      ? { ...channel, status: "revoked", revokedAt: new Date().toISOString() }
      : channel;
    this.channels.set(id, updated);
    void input;
    return { ok: true, revoked, channel: updated };
  }
}

/**
 * WebRTC 凭证 API 的 fake webrtc.worker 客户端（不触网）：
 * 记录签发入参，按需注入 429（日/并发额度）、403（封禁）、503（不可用）与未配置错误。
 */
export class FakeWebrtcWorkerClient implements WebrtcWorkerClient {
  readonly issues: IssueTurnCredentialInput[] = [];
  failNext:
    | "daily_quota"
    | "concurrent_quota"
    | "banned"
    | "unavailable"
    | "not_configured"
    | null = null;
  dailyLimit = 200;
  dailyUsed = 0;
  concurrentLimit = 8;
  concurrentUsed = 0;

  async issueTurnCredential(input: IssueTurnCredentialInput): Promise<IssuedTurnCredential> {
    if (this.failNext === "daily_quota") {
      this.failNext = null;
      throw new WebrtcWorkerRequestError(
        429,
        "E_TURN_DAILY_QUOTA",
        "24 小时 TURN 凭证签发额度已用尽",
        null,
        1234,
      );
    }
    if (this.failNext === "concurrent_quota") {
      this.failNext = null;
      throw new WebrtcWorkerRequestError(
        429,
        "E_TURN_CONCURRENT_QUOTA",
        "并发 TURN 凭证数已达上限，请等待现有凭证过期",
        null,
        42,
      );
    }
    if (this.failNext === "banned") {
      this.failNext = null;
      throw new WebrtcWorkerRequestError(403, "E_TURN_BANNED", "该账号已被封禁，无法签发 TURN 凭证");
    }
    if (this.failNext === "unavailable") {
      this.failNext = null;
      throw new WebrtcWorkerRequestError(0, "E_UNAVAILABLE", "fake webrtc.worker 不可用");
    }
    if (this.failNext === "not_configured") {
      this.failNext = null;
      throw new WebrtcServiceNotConfiguredError();
    }

    this.issues.push(input);
    this.dailyUsed += 1;
    this.concurrentUsed += 1;
    const ttlSeconds = input.ttlSeconds ?? 3600;
    const expiresAt = new Date(Date.now() + ttlSeconds * 1000).toISOString();
    const username = `${Math.floor(Date.now() / 1000) + ttlSeconds}:${input.sub}`;
    const credential = `fake-turn-credential-${this.issues.length}`;
    return {
      username,
      credential,
      expiresAt,
      ttlSeconds,
      iceServers: [
        { urls: ["stun:webrtc.fde2e.com:3478"] },
        {
          urls: [
            "turn:webrtc.fde2e.com:3479?transport=udp",
            "turn:webrtc.fde2e.com:3479?transport=tcp",
          ],
          username,
          credential,
        },
      ],
      quota: {
        concurrentLimit: this.concurrentLimit,
        concurrentUsed: this.concurrentUsed,
        dailyLimit: this.dailyLimit,
        dailyUsed: this.dailyUsed,
      },
    };
  }
}
