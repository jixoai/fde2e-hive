import {
  SERVICE_SIGN_HEADER,
  SERVICE_TS_HEADER,
  signServiceRequest,
  type TargetKind,
} from "@fde2e-hive/shared";
import type { AppConfig } from "../config.ts";

/**
 * hive → site-worker 服务客户端（HMAC 服务令牌，design §4）。
 * - 每次请求现签（method + path/query + body hash + ts），不缓存签名；
 * - 超时/网络/非 2xx 统一抛 SiteWorkerRequestError，由域名路由映射为 5xx（fail-closed）；
 * - 未配置 SERVICE_SECRET → ServiceNotConfiguredError（域名 API 映射 503）。
 */
export type SiteRoute = {
  host: string;
  targetKind: TargetKind;
  target: string;
  status: "active" | "revoked";
  version: number;
  domainId: string | null;
  createdAt: string;
  updatedAt: string;
  revokedAt: string | null;
};

export type UpsertRouteInput = {
  host: string;
  targetKind: TargetKind;
  target: string;
  domainId?: string | null;
};

export type SiteWorkerClient = {
  upsertRoute(input: UpsertRouteInput): Promise<SiteRoute>;
  revokeRoute(host: string): Promise<{ revoked: boolean; route: SiteRoute | null }>;
  listRoutes(params?: { status?: "active" | "revoked"; host?: string }): Promise<SiteRoute[]>;
};

export class ServiceNotConfiguredError extends Error {
  constructor() {
    super("服务互联未配置（SERVICE_SECRET）");
    this.name = "ServiceNotConfiguredError";
  }
}

export class SiteWorkerRequestError extends Error {
  readonly status: number;
  readonly code: string;
  readonly body: unknown;

  constructor(status: number, code: string, message: string, body: unknown = null) {
    super(message);
    this.name = "SiteWorkerRequestError";
    this.status = status;
    this.code = code;
    this.body = body;
  }
}

export type SiteWorkerConfig = Pick<
  AppConfig,
  "serviceSecret" | "siteWorkerUrl" | "siteWorkerTimeoutMs"
>;

type RouteResponse = { route: SiteRoute };
type RevokeResponse = { ok: true; revoked: boolean; route: SiteRoute | null };
type ListResponse = { items: SiteRoute[] };

export function createSiteWorkerClient(
  config: SiteWorkerConfig,
  fetchImpl: typeof fetch = fetch,
): SiteWorkerClient {
  const baseUrl = config.siteWorkerUrl.replace(/\/+$/, "");

  async function signedRequest<T>(
    method: "GET" | "POST" | "DELETE",
    path: string,
    body?: unknown,
  ): Promise<T> {
    const secret = config.serviceSecret;
    if (!secret) throw new ServiceNotConfiguredError();
    const rawBody = body === undefined ? "" : JSON.stringify(body);
    const timestampMs = Date.now();
    const signature = signServiceRequest({
      secret,
      method,
      path,
      body: rawBody,
      timestampMs,
    });
    let response: Response;
    try {
      response = await fetchImpl(`${baseUrl}${path}`, {
        method,
        headers: {
          accept: "application/json",
          ...(body === undefined ? {} : { "content-type": "application/json" }),
          [SERVICE_TS_HEADER]: String(signature.timestampMs),
          [SERVICE_SIGN_HEADER]: signature.signature,
        },
        body: body === undefined ? undefined : rawBody,
        signal: AbortSignal.timeout(config.siteWorkerTimeoutMs),
      });
    } catch (err) {
      throw new SiteWorkerRequestError(0, "E_UNAVAILABLE", `site-worker 不可达：${(err as Error).message}`);
    }
    const text = await response.text();
    let payload: unknown = null;
    if (text) {
      try {
        payload = JSON.parse(text);
      } catch {
        payload = text;
      }
    }
    if (!response.ok) {
      const record = (payload ?? {}) as { code?: unknown; message?: unknown };
      const code = typeof record.code === "string" ? record.code : "E_UNAVAILABLE";
      const message =
        typeof record.message === "string" ? record.message : `site-worker 返回 ${response.status}`;
      throw new SiteWorkerRequestError(response.status, code, message, payload);
    }
    return payload as T;
  }

  return {
    async upsertRoute(input) {
      const result = await signedRequest<RouteResponse>("POST", "/api/routes", {
        host: input.host,
        targetKind: input.targetKind,
        target: input.target,
        domainId: input.domainId ?? null,
      });
      return result.route;
    },

    async revokeRoute(host) {
      const path = `/api/routes/${encodeURIComponent(host)}`;
      return signedRequest<RevokeResponse>("DELETE", path);
    },

    async listRoutes(params = {}) {
      const query = new URLSearchParams();
      if (params.status) query.set("status", params.status);
      if (params.host) query.set("host", params.host);
      const suffix = query.size > 0 ? `?${query.toString()}` : "";
      const result = await signedRequest<ListResponse>("GET", `/api/routes${suffix}`);
      return result.items;
    },
  };
}
