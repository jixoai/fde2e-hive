/**
 * HTTP 运行时（design §2 唯一请求路径；§6.5 退出码/错误映射）。
 *
 * - base URL 解析：`HIVE_API_URL` → `HIVE_API_BASE_URL` → 项目配置 → 全局配置 → 内置默认；
 * - Bearer token（`Authorization: Bearer hive_…`，与波 A 机器面中间件对齐）；
 * - JSON 响应直出（信封 unwrap：API 无包裹信封，错误面为 `{code, message}`）；
 * - 错误映射：network/timeout/401/403/429 特化（hint 由 error-block 渲染层给）。
 */
import { ConfigError } from "./errors.ts";
import type { ApiMethod } from "./runtime/types.ts";

export const DEFAULT_API_BASE_URL = "https://hive.fde2e.com";

export type ApiErrorKind = "http" | "network" | "timeout" | "protocol";

export class ApiError extends Error {
  readonly kind: ApiErrorKind;
  readonly status: number | undefined;
  /** 后端错误码（原样透出；CLI MUST NOT 自造 E_*） */
  readonly code: string | undefined;
  readonly retryAfterSec: number | undefined;

  constructor(
    message: string,
    options: { kind: ApiErrorKind; status?: number; code?: string; retryAfterSec?: number },
  ) {
    super(message);
    this.name = "ApiError";
    this.kind = options.kind;
    this.status = options.status;
    this.code = options.code;
    this.retryAfterSec = options.retryAfterSec;
  }
}

export function normalizeBaseUrl(raw: string): string {
  return raw.trim().replace(/\/+$/, "");
}

function assertHttpUrl(value: string, source: string): string {
  const normalized = normalizeBaseUrl(value);
  if (!/^https?:\/\/[^\s]+$/i.test(normalized)) {
    throw new ConfigError(`${source} 不是合法的 http(s) URL：${value}`);
  }
  return normalized;
}

export type ApiBaseUrls = {
  env: Record<string, string | undefined>;
  projectConfigApiBaseUrl?: string;
  globalConfigApiBaseUrl?: string;
};

/** 解析优先级：HIVE_API_URL → HIVE_API_BASE_URL → 项目配置 → 全局配置 → 默认 */
export function resolveApiBaseUrl(input: ApiBaseUrls): string {
  const fromEnv = input.env.HIVE_API_URL?.trim();
  if (fromEnv !== undefined && fromEnv.length > 0) return assertHttpUrl(fromEnv, "HIVE_API_URL");
  const fromEnvAlias = input.env.HIVE_API_BASE_URL?.trim();
  if (fromEnvAlias !== undefined && fromEnvAlias.length > 0) {
    return assertHttpUrl(fromEnvAlias, "HIVE_API_BASE_URL");
  }
  const fromProject = input.projectConfigApiBaseUrl?.trim();
  if (fromProject !== undefined && fromProject.length > 0) {
    return assertHttpUrl(fromProject, "项目配置 api.baseUrl");
  }
  const fromGlobal = input.globalConfigApiBaseUrl?.trim();
  if (fromGlobal !== undefined && fromGlobal.length > 0) {
    return assertHttpUrl(fromGlobal, "全局配置 apiBaseUrl");
  }
  return DEFAULT_API_BASE_URL;
}

export type QueryValue = string | readonly string[] | undefined;

/** 拼 URL（path 已含前导 /；query 只收非 undefined 值） */
export function buildUrl(baseUrl: string, path: string, query?: Record<string, QueryValue>): string {
  const url = new URL(normalizeBaseUrl(baseUrl) + path);
  if (query !== undefined) {
    for (const [key, value] of Object.entries(query)) {
      if (value === undefined) continue;
      if (typeof value === "string") {
        url.searchParams.set(key, value);
      } else {
        for (const item of value) url.searchParams.append(key, item);
      }
    }
  }
  return url.toString();
}

export type ApiRequestInput = {
  method: ApiMethod;
  path: string;
  query?: Record<string, QueryValue>;
  body?: unknown;
  /** 附加请求头（服务级签名等；与内置头合并，内置头优先防覆盖） */
  headers?: Record<string, string>;
};

export type ApiClientOptions = {
  baseUrl: string;
  token?: string | undefined;
  fetchImpl?: typeof fetch | undefined;
  timeoutMs?: number;
  userAgent?: string;
  /** 脱敏调试行（method/path/status/耗时；绝不含头与令牌） */
  debug?: (line: string) => void;
};

export class ApiClient {
  readonly baseUrl: string;
  readonly token: string | undefined;
  private readonly fetchImpl: typeof fetch;
  private readonly timeoutMs: number;
  private readonly userAgent: string;
  private readonly debug: ((line: string) => void) | undefined;

  constructor(options: ApiClientOptions) {
    this.baseUrl = normalizeBaseUrl(options.baseUrl);
    this.token = options.token;
    this.fetchImpl = options.fetchImpl ?? globalThis.fetch;
    this.timeoutMs = options.timeoutMs ?? 30_000;
    this.userAgent = options.userAgent ?? "hive-cli";
    this.debug = options.debug;
  }

  async request(input: ApiRequestInput): Promise<{ status: number; payload: unknown }> {
    const url = buildUrl(this.baseUrl, input.path, input.query);
    const headers: Record<string, string> = {
      accept: "application/json",
      "user-agent": this.userAgent,
    };
    // 附加头（服务级签名等）；内置头优先——附加头不得覆盖凭据/内容类型纪律
    const protectedHeaders = new Set(["accept", "user-agent", "authorization", "content-type"]);
    for (const [key, value] of Object.entries(input.headers ?? {})) {
      if (!protectedHeaders.has(key.toLowerCase())) headers[key] = value;
    }
    if (this.token !== undefined && this.token.length > 0) {
      headers.authorization = `Bearer ${this.token}`;
    }
    let bodyText: string | undefined;
    if (input.body !== undefined) {
      headers["content-type"] = "application/json";
      bodyText = JSON.stringify(input.body);
    }

    const controller = new AbortController();
    const timer = setTimeout(() => {
      controller.abort();
    }, this.timeoutMs);
    const startedAt = Date.now();
    let response: Response;
    try {
      response = await this.fetchImpl(url, {
        method: input.method,
        headers,
        body: bodyText,
        signal: controller.signal,
      });
    } catch (err) {
      const timedOut = controller.signal.aborted;
      const detail = err instanceof Error ? err.message : String(err);
      this.debug?.(`[debug] ${input.method} ${input.path} → ${timedOut ? "timeout" : "network-error"} (${Date.now() - startedAt}ms)`);
      if (timedOut) {
        throw new ApiError(`请求超时（${Math.round(this.timeoutMs / 1000)}s）：${input.method} ${input.path}`, {
          kind: "timeout",
        });
      }
      throw new ApiError(`网络请求失败：${detail}`, { kind: "network" });
    } finally {
      clearTimeout(timer);
    }

    this.debug?.(`[debug] ${input.method} ${input.path} → ${response.status} (${Date.now() - startedAt}ms)`);

    const text = await response.text();
    let payload: unknown = null;
    let parseFailed = false;
    if (text.length > 0) {
      try {
        payload = JSON.parse(text);
      } catch {
        parseFailed = true;
      }
    }

    if (!response.ok) {
      const record =
        payload !== null && typeof payload === "object" ? (payload as Record<string, unknown>) : {};
      const code = typeof record.code === "string" ? record.code : undefined;
      const message =
        typeof record.message === "string" && record.message.length > 0
          ? record.message
          : `请求失败（HTTP ${response.status}）`;
      const retryAfterRaw = response.headers.get("retry-after");
      const retryAfterSec =
        retryAfterRaw !== null && /^\d+$/.test(retryAfterRaw.trim())
          ? Number(retryAfterRaw.trim())
          : undefined;
      throw new ApiError(message, { kind: "http", status: response.status, code, retryAfterSec });
    }

    if (parseFailed) {
      throw new ApiError(`响应不是合法 JSON（HTTP ${response.status}）`, {
        kind: "protocol",
        status: response.status,
      });
    }
    return { status: response.status, payload: text.length === 0 ? null : payload };
  }
}
