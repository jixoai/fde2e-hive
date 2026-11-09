import { createServer, type Server } from "node:http";
import { signServiceRequest } from "@fde2e-hive/shared";
import { Hono } from "hono";
import { Pool } from "pg";
import type { SiteWorkerConfig } from "../src/config.ts";
import { createPool } from "../src/db/pool.ts";
import { RouteStore } from "../src/domain/routes.ts";
import { createSiteWorkerApp } from "../src/http/app.ts";
import { SITE_TEST_DATABASE_URL } from "./global-setup.ts";

export { SITE_TEST_DATABASE_URL };

export const TEST_SERVICE_SECRET = "{{SECRET_aqwfcshx}}";

export function testConfig(overrides: Partial<SiteWorkerConfig> = {}): SiteWorkerConfig {
  return {
    databaseUrl: SITE_TEST_DATABASE_URL,
    port: 15440,
    host: "127.0.0.1",
    serviceSecret: TEST_SERVICE_SECRET,
    // 测试默认关闭缓存（TTL=0 每次查库）；热更新用例显式设置短 TTL
    routeCacheTtlMs: 0,
    upstreamTimeoutMs: 1000,
    ...overrides,
  };
}

export type TestContext = {
  app: Hono;
  pool: Pool;
  store: RouteStore;
  config: SiteWorkerConfig;
  close(): Promise<void>;
};

export function createTestContext(overrides: Partial<SiteWorkerConfig> = {}): TestContext {
  const config = testConfig(overrides);
  const pool = createPool(config.databaseUrl, { max: 5 });
  const store = new RouteStore(pool, config.routeCacheTtlMs);
  const app = createSiteWorkerApp({ config, store });
  return {
    app,
    pool,
    store,
    config,
    close: async () => {
      await pool.end();
    },
  };
}

export async function resetSiteDatabase(pool: Pool): Promise<void> {
  await pool.query("TRUNCATE site_routes, site_route_events RESTART IDENTITY CASCADE");
}

/** 生成服务令牌签名头（与 hive 客户端使用同一 shared 实现） */
export function signedHeaders(
  method: string,
  path: string,
  body: string,
  options: {
    secret?: string;
    timestampMs?: number;
  } = {},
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
  options: { host?: string; secret?: string; timestampMs?: number } = {},
): Promise<Response> {
  const rawBody = body === undefined ? "" : JSON.stringify(body);
  return context.app.request(`http://127.0.0.1:15440${path}`, {
    method,
    headers: {
      host: options.host ?? "127.0.0.1:15440",
      ...signedHeaders(method, path, rawBody, options),
    },
    body: body === undefined ? undefined : rawBody,
  });
}

export type UpstreamRequest = {
  method: string;
  url: string;
  headers: Record<string, string | string[] | undefined>;
  body: string;
};

export type UpstreamServer = {
  baseUrl: string;
  requests: UpstreamRequest[];
  close(): Promise<void>;
};

/**
 * 测试上游（回环 15445–15449；避开 15433/15434 与主仓隧道段）。
 * 行为：/slow 延迟 800ms；/status/5xx 返回对应状态；其余 200 JSON 回显。
 */
export async function startUpstream(): Promise<UpstreamServer> {
  const requests: UpstreamRequest[] = [];
  const server: Server = createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on("data", (chunk: Buffer) => chunks.push(chunk));
    req.on("end", () => {
      const body = Buffer.concat(chunks).toString("utf8");
      requests.push({ method: req.method ?? "", url: req.url ?? "", headers: req.headers, body });
      const url = req.url ?? "/";
      const send = (status: number, payload: unknown) => {
        res.writeHead(status, { "content-type": "application/json" });
        res.end(JSON.stringify(payload));
      };
      if (url.startsWith("/slow")) {
        setTimeout(() => send(200, { slow: true }), 800);
        return;
      }
      const statusMatch = /^\/status\/(\d{3})/.exec(url);
      if (statusMatch?.[1]) {
        send(Number(statusMatch[1]), { status: Number(statusMatch[1]) });
        return;
      }
      send(200, {
        method: req.method,
        url,
        body,
        host: req.headers.host,
        forwardedHost: req.headers["x-forwarded-host"],
        forwardedFor: req.headers["x-forwarded-for"],
      });
    });
  });

  const port = await new Promise<number>((resolve, reject) => {
    const tryPort = (candidate: number) => {
      server.once("error", (err: NodeJS.ErrnoException) => {
        if (err.code === "EADDRINUSE" && candidate < 15449) {
          tryPort(candidate + 1);
          return;
        }
        reject(err);
      });
      server.listen(candidate, "127.0.0.1", () => resolve(candidate));
    };
    tryPort(15445);
  });

  return {
    baseUrl: `http://127.0.0.1:${port}`,
    requests,
    close: () =>
      new Promise<void>((resolve, reject) => {
        server.close((err) => (err ? reject(err) : resolve()));
      }),
  };
}
