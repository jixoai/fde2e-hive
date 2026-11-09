import {
  SERVICE_SIGN_HEADER,
  SERVICE_TS_HEADER,
  signServiceRequest,
} from "@fde2e-hive/shared";
import type { AppConfig } from "../config.ts";

/**
 * hive → tunnel.worker 服务客户端（HMAC 服务令牌，与 site.worker 同算法）。
 * - 每次请求现签（method + path/query + body hash + ts），不缓存签名；
 * - 未配置 TUNNEL_SERVICE_SECRET → ServiceNotConfiguredError（隧道 API 503）。
 */
export type TunnelChannel = {
  id: string;
  userId: string;
  username: string;
  slug: string;
  subdomain: string;
  proxyName: string;
  fqdn: string;
  url: string;
  targetHost: string;
  targetPort: number;
  status: "active" | "revoked" | "expired";
  expiresAt: string;
  createdAt: string;
  revokedAt: string | null;
};

export type TunnelFrpcInfo = {
  proxyName: string;
  subdomain: string;
  subdomainHost: string;
  targetHost: string;
  targetPort: number;
};

export type CreateTunnelChannelInput = {
  userId: string;
  username: string;
  slug: string;
  targetHost: string;
  targetPort: number;
  actorId: string | null;
  expiresInDays?: number;
};

export type CreateTunnelChannelResult = {
  channel: TunnelChannel;
  token: string;
  frpc: TunnelFrpcInfo;
};

export type RevokeTunnelChannelResult = {
  ok: true;
  revoked: boolean;
  channel: TunnelChannel;
};

export type TunnelWorkerClient = {
  createChannel(input: CreateTunnelChannelInput): Promise<CreateTunnelChannelResult>;
  listChannels(params: {
    userId?: string;
    all?: boolean;
    status?: "active" | "revoked" | "expired";
  }): Promise<{ total: number; items: TunnelChannel[] }>;
  getChannel(id: string): Promise<TunnelChannel>;
  revokeChannel(id: string, input: { actorId: string | null; reason?: string }): Promise<RevokeTunnelChannelResult>;
};

export class TunnelServiceNotConfiguredError extends Error {
  constructor() {
    super("隧道服务互联未配置（TUNNEL_SERVICE_SECRET）");
    this.name = "TunnelServiceNotConfiguredError";
  }
}

export class TunnelWorkerRequestError extends Error {
  readonly status: number;
  readonly code: string;
  readonly body: unknown;

  constructor(status: number, code: string, message: string, body: unknown = null) {
    super(message);
    this.name = "TunnelWorkerRequestError";
    this.status = status;
    this.code = code;
    this.body = body;
  }
}

export type TunnelWorkerConfig = Pick<
  AppConfig,
  "tunnelServiceSecret" | "tunnelWorkerUrl" | "tunnelWorkerTimeoutMs"
>;

type ChannelResponse = { channel: TunnelChannel };
type CreateResponse = { channel: TunnelChannel; token: string; frpc: TunnelFrpcInfo };
type ListResponse = { total: number; items: TunnelChannel[] };

export function createTunnelWorkerClient(
  config: TunnelWorkerConfig,
  fetchImpl: typeof fetch = fetch,
): TunnelWorkerClient {
  const baseUrl = config.tunnelWorkerUrl.replace(/\/+$/, "");

  async function signedRequest<T>(
    method: "GET" | "POST" | "DELETE",
    path: string,
    body?: unknown,
  ): Promise<T> {
    const secret = config.tunnelServiceSecret;
    if (!secret) throw new TunnelServiceNotConfiguredError();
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
        signal: AbortSignal.timeout(config.tunnelWorkerTimeoutMs),
      });
    } catch (err) {
      throw new TunnelWorkerRequestError(
        0,
        "E_UNAVAILABLE",
        `tunnel.worker 不可达：${(err as Error).message}`,
      );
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
        typeof record.message === "string" ? record.message : `tunnel.worker 返回 ${response.status}`;
      throw new TunnelWorkerRequestError(response.status, code, message, payload);
    }
    return payload as T;
  }

  return {
    async createChannel(input) {
      return signedRequest<CreateResponse>("POST", "/api/channels", {
        userId: input.userId,
        username: input.username,
        slug: input.slug,
        targetHost: input.targetHost,
        targetPort: input.targetPort,
        actorId: input.actorId,
        ...(input.expiresInDays === undefined ? {} : { expiresInDays: input.expiresInDays }),
      });
    },

    async listChannels(params) {
      const query = new URLSearchParams();
      if (params.all) query.set("all", "true");
      if (params.userId) query.set("userId", params.userId);
      if (params.status) query.set("status", params.status);
      const suffix = query.size > 0 ? `?${query.toString()}` : "";
      return signedRequest<ListResponse>("GET", `/api/channels${suffix}`);
    },

    async getChannel(id) {
      const result = await signedRequest<ChannelResponse>(
        "GET",
        `/api/channels/${encodeURIComponent(id)}`,
      );
      return result.channel;
    },

    async revokeChannel(id, input) {
      return signedRequest<RevokeTunnelChannelResult>(
        "DELETE",
        `/api/channels/${encodeURIComponent(id)}`,
        { actorId: input.actorId, ...(input.reason ? { reason: input.reason } : {}) },
      );
    },
  };
}
