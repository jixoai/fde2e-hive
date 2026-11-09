import type { Hono } from "hono";
import type { Pool } from "pg";
import { signServiceRequest } from "../src/auth/serviceToken.ts";
import type { WorkerConfig } from "../src/config.ts";
import { createPool } from "../src/db/pool.ts";
import { createApp } from "../src/http/app.ts";
import { createDeps, type AppDeps, type CoturnProbe } from "../src/http/deps.ts";
import type { WorkerEnv } from "../src/http/serviceAuth.ts";

/** 测试库：与开发库同实例、独立 database（global-setup 建库并跑迁移） */
export const TEST_DATABASE_URL =
  process.env.TEST_DATABASE_URL ?? "postgres://hive:hive@127.0.0.1:15432/hive_test_webrtc";

/** 测试向量专用假值（与 design §2.4 一致；生产禁用） */
export const TEST_SERVICE_SECRET = "hive-test-service-secret-0123456789abcdef";
export const TEST_TURN_SECRET = "turn-test-secret-0123456789abcdef";
export const TEST_SERVICE_ID = "webrtc-test";

export function testConfig(overrides: Partial<WorkerConfig> = {}): WorkerConfig {
  return {
    databaseUrl: TEST_DATABASE_URL,
    serviceSecret: TEST_SERVICE_SECRET,
    turnSecret: TEST_TURN_SECRET,
    turnRealm: "fde2e.com",
    turnHost: "webrtc.fde2e.com",
    turnPort: 3479,
    stunUrl: "stun:webrtc.fde2e.com:3478",
    turnTtlSeconds: 3600,
    defaultConcurrentLimit: 8,
    defaultDailyLimit: 200,
    signatureWindowSeconds: 300,
    probeHost: "127.0.0.1",
    probePort: 3479,
    probeTimeoutMs: 500,
    port: 15450,
    host: "127.0.0.1",
    trustProxy: true,
    dbPoolMax: 10,
    isProduction: false,
    ...overrides,
  };
}

export type TestApp = {
  app: Hono<WorkerEnv>;
  pool: Pool;
  deps: AppDeps;
  close(): Promise<void>;
};

export async function createTestApp(
  overrides: Partial<WorkerConfig> = {},
  probe: CoturnProbe = async () => ({ reachable: true, rttMs: 1 }),
): Promise<TestApp> {
  const config = testConfig(overrides);
  const pool = createPool(config.databaseUrl, { max: config.dbPoolMax });
  const deps = createDeps(config, pool, probe);
  return {
    app: createApp(deps),
    pool,
    deps,
    close: async () => {
      await pool.end();
    },
  };
}

/** 每个用例前重置域表 */
export async function resetTestDatabase(pool: Pool): Promise<void> {
  await pool.query("TRUNCATE turn_credentials, usage_quotas, webrtc_events RESTART IDENTITY");
}

export function signedHeaders(input: {
  method: string;
  pathWithQuery: string;
  body?: string;
  service?: string;
  timestamp?: number;
  nonce?: string;
}): Record<string, string> {
  const signed = signServiceRequest({
    secret: TEST_SERVICE_SECRET,
    method: input.method,
    pathWithQuery: input.pathWithQuery,
    body: input.body ?? null,
    service: input.service ?? TEST_SERVICE_ID,
    ...(input.timestamp !== undefined ? { timestamp: input.timestamp } : {}),
    ...(input.nonce !== undefined ? { nonce: input.nonce } : {}),
  });
  const headers: Record<string, string> = {
    "x-fde2e-service": signed.service,
    "x-fde2e-timestamp": signed.timestamp,
    "x-fde2e-nonce": signed.nonce,
    "x-fde2e-signature": signed.signature,
  };
  if (input.body !== undefined) headers["content-type"] = "application/json";
  return headers;
}

export async function requestJson(
  app: Hono<WorkerEnv>,
  method: string,
  path: string,
  options: { body?: unknown; headers?: Record<string, string> } = {},
): Promise<{ status: number; body: unknown; headers: Headers }> {
  const rawBody = options.body === undefined ? undefined : JSON.stringify(options.body);
  const res = await app.request(path, {
    method,
    headers: options.headers,
    ...(rawBody !== undefined ? { body: rawBody } : {}),
  });
  const text = await res.text();
  let body: unknown = null;
  if (text.length > 0) {
    try {
      body = JSON.parse(text);
    } catch {
      body = text;
    }
  }
  return { status: res.status, body, headers: res.headers };
}

/** 便捷：带签名发 JSON 请求（body 序列化必须与签名时一致） */
export function signedRequest(
  app: Hono<WorkerEnv>,
  method: string,
  pathWithQuery: string,
  options: { body?: unknown; service?: string } = {},
): Promise<{ status: number; body: unknown; headers: Headers }> {
  const rawBody = options.body === undefined ? undefined : JSON.stringify(options.body);
  const headers = signedHeaders({
    method,
    pathWithQuery,
    ...(rawBody !== undefined ? { body: rawBody } : {}),
    ...(options.service !== undefined ? { service: options.service } : {}),
  });
  return requestJson(app, method, pathWithQuery, {
    ...(options.body !== undefined ? { body: options.body } : {}),
    headers,
  });
}

export type ApiErrorBody = { code: string; message: string; reason?: string };

export function errorOf(body: unknown): ApiErrorBody {
  const candidate = body as Partial<ApiErrorBody> | null;
  if (!candidate || typeof candidate.code !== "string") {
    throw new Error(`非错误响应体：${JSON.stringify(body)}`);
  }
  return candidate as ApiErrorBody;
}
