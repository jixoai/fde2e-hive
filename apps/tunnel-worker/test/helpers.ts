import { signServiceRequest, type TargetKind } from "@fde2e-hive/shared";
import { Pool } from "pg";
import type { TunnelWorkerConfig } from "../src/config.ts";
import { createPool } from "../src/db/pool.ts";
import type { SiteRoute, SiteWorkerClient, UpsertRouteInput } from "../src/domain/siteWorker.ts";
import { SiteWorkerRequestError, ServiceNotConfiguredError } from "../src/domain/siteWorker.ts";
import { createTunnelWorkerApp, type TunnelWorkerDeps } from "../src/http/app.ts";
import { TUNNEL_TEST_DATABASE_URL } from "./global-setup.ts";

export { TUNNEL_TEST_DATABASE_URL };

export const TEST_SERVICE_SECRET = "{{SECRET_tunnel_service_secret_0001}}";
export const TEST_SITE_WORKER_SECRET = "{{SECRET_tunnel_site_secret_0002}}";
export const TEST_PLUGIN_SECRET = "{{SECRET_pluginPathSecret0123456789}}";

export function testConfig(overrides: Partial<TunnelWorkerConfig> = {}): TunnelWorkerConfig {
  return {
    databaseUrl: TUNNEL_TEST_DATABASE_URL,
    port: 15470,
    host: "127.0.0.1",
    serviceSecret: TEST_SERVICE_SECRET,
    siteWorkerUrl: "http://127.0.0.1:15440",
    siteWorkerTimeoutMs: 1000,
    siteWorkerSecret: TEST_SITE_WORKER_SECRET,
    frpsVhostUrl: "http://127.0.0.1:18080",
    frpsPluginSecret: TEST_PLUGIN_SECRET,
    maxActiveChannels: 5,
    dailyCreateLimit: 10,
    defaultExpiresDays: 30,
    reapIntervalMs: 0,
    ...overrides,
  };
}

/** 测试用 fake site.worker：记录调用、可注入失败，不触网 */
export class FakeSiteWorkerClient implements SiteWorkerClient {
  readonly routes = new Map<string, SiteRoute>();
  readonly upserts: UpsertRouteInput[] = [];
  readonly revokes: string[] = [];
  failNextUpsert: "unavailable" | "conflict" | null = null;
  failNextRevoke = false;

  async upsertRoute(input: UpsertRouteInput): Promise<SiteRoute> {
    if (this.failNextUpsert === "unavailable") {
      this.failNextUpsert = null;
      throw new SiteWorkerRequestError(0, "E_UNAVAILABLE", "fake site.worker 不可用");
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
      throw new SiteWorkerRequestError(0, "E_UNAVAILABLE", "fake site.worker 不可用");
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

export type TestContext = {
  app: ReturnType<typeof createTunnelWorkerApp>;
  pool: Pool;
  deps: TunnelWorkerDeps;
  siteWorker: FakeSiteWorkerClient;
  config: TunnelWorkerConfig;
  close(): Promise<void>;
};

export function createTestContext(overrides: Partial<TunnelWorkerConfig> = {}): TestContext {
  const config = testConfig(overrides);
  const pool = createPool(config.databaseUrl, { max: 5 });
  const siteWorker = new FakeSiteWorkerClient();
  const deps: TunnelWorkerDeps = { config, pool, siteWorker };
  const app = createTunnelWorkerApp(deps);
  return {
    app,
    pool,
    deps,
    siteWorker,
    config,
    close: async () => {
      await pool.end();
    },
  };
}

export async function resetTunnelDatabase(pool: Pool): Promise<void> {
  await pool.query("TRUNCATE tunnel_channels, tunnel_events RESTART IDENTITY CASCADE");
}

export function signedHeaders(
  method: string,
  path: string,
  body: string,
  options: { secret?: string; timestampMs?: number } = {},
): Record<string, string> {
  const secret = options.secret ?? TEST_SERVICE_SECRET;
  const timestampMs = options.timestampMs ?? Date.now();
  const signature = signServiceRequest({ secret, method, path, body, timestampMs });
  return {
    "x-hive-ts": String(signature.timestampMs),
    "x-hive-sign": signature.signature,
    ...(body ? { "content-type": "application/json" } : {}),
  };
}

export async function adminRequest(
  context: TestContext,
  method: "GET" | "POST" | "DELETE",
  path: string,
  body?: unknown,
  options: { secret?: string; timestampMs?: number } = {},
): Promise<Response> {
  const rawBody = body === undefined ? "" : JSON.stringify(body);
  return context.app.request(`http://127.0.0.1:15470${path}`, {
    method,
    headers: signedHeaders(method, path, rawBody, options),
    body: body === undefined ? undefined : rawBody,
  });
}

export async function pluginRequest(
  context: TestContext,
  op: "Login" | "NewProxy",
  content: Record<string, unknown>,
  options: { secret?: string } = {},
): Promise<Response> {
  const path = `/frps/plugin/${options.secret ?? TEST_PLUGIN_SECRET}`;
  return await context.app.request(`http://127.0.0.1:15470${path}`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ version: "0.1.0", op, content }),
  });
}

export { ServiceNotConfiguredError, type TargetKind };
