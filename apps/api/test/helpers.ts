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
    rateLimits: {
      loginPerIp: { ...defaultRateLimits.loginPerIp },
      loginPerUsername: { ...defaultRateLimits.loginPerUsername },
      registerPerIp: { ...defaultRateLimits.registerPerIp },
      usernameAvailablePerIp: { ...defaultRateLimits.usernameAvailablePerIp },
      domainApplyPerIp: { ...defaultRateLimits.domainApplyPerIp },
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
): Promise<TestApp> {
  const config = testConfig(overrides);
  const pool = createPool(config.databaseUrl, { max: config.dbPoolMax, ...poolOptions });
  const invitePool = createPool(config.databaseUrl, { max: config.invitePoolMax, ...invitePoolOptions });
  const deps = createDeps(config, pool, invitePool, siteWorker);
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
              account_capabilities, auth_events, settings, user_domains RESTART IDENTITY CASCADE`,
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
