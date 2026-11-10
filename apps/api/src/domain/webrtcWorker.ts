import {
  WEBRTC_SERVICE_HEADER_NAMES,
  signWebrtcServiceRequest,
} from "@fde2e-hive/shared";
import type { AppConfig } from "../config.ts";

/**
 * hive → webrtc-worker 服务客户端（`POST /v1/turn-credentials`）。
 *
 * - 签名规范单源：`packages/shared/src/webrtc-service-auth.ts`（与 worker 验签逐字一致）；
 * - 每次请求现签（method + path + body hash + ts + nonce），不缓存签名；
 * - `SERVICE_SECRET` 未配置 → `WebrtcServiceNotConfiguredError`（接口 503）。
 *
 * 安全边界：本客户端只在服务端使用；返回的 `credential` 只经 HTTP 响应交给当前登录用户，
 * 绝不落库、不写日志、不进审计。
 */

export type WebrtcIceServer = {
  urls: string[];
  username?: string;
  credential?: string;
};

export type WebrtcQuotaSnapshot = {
  concurrentLimit: number;
  concurrentUsed: number;
  dailyLimit: number;
  dailyUsed: number;
};

export type IssuedTurnCredential = {
  username: string;
  credential: string;
  expiresAt: string;
  ttlSeconds: number;
  iceServers: WebrtcIceServer[];
  quota: WebrtcQuotaSnapshot;
};

export type IssueTurnCredentialInput = {
  /** 配额归属账号（Hive username） */
  account: string;
  /** coturn username 的 sub 段（`<expiry>:<sub>`） */
  sub: string;
  ttlSeconds?: number;
  /** 审计来源（worker `issued_by`/`via`），默认 webrtc-api */
  via?: string;
};

export type WebrtcWorkerClient = {
  issueTurnCredential(input: IssueTurnCredentialInput): Promise<IssuedTurnCredential>;
};

export class WebrtcServiceNotConfiguredError extends Error {
  constructor() {
    super("WebRTC 服务互联未配置（SERVICE_SECRET）");
    this.name = "WebrtcServiceNotConfiguredError";
  }
}

export class WebrtcWorkerRequestError extends Error {
  readonly status: number;
  readonly code: string;
  readonly body: unknown;
  /** worker 的 429 建议退避秒数（`Retry-After` 头）；缺省 0 */
  readonly retryAfterSec: number;

  constructor(
    status: number,
    code: string,
    message: string,
    body: unknown = null,
    retryAfterSec = 0,
  ) {
    super(message);
    this.name = "WebrtcWorkerRequestError";
    this.status = status;
    this.code = code;
    this.body = body;
    this.retryAfterSec = retryAfterSec;
  }
}

export type WebrtcWorkerConfig = Pick<
  AppConfig,
  "serviceSecret" | "webrtcWorkerUrl" | "webrtcWorkerTimeoutMs"
>;

/** 调用方服务标识（worker 校验形状并写入签发审计 `issued_by`） */
export const WEBRTC_CALLER_SERVICE = "hive-api";

export function createWebrtcWorkerClient(
  config: WebrtcWorkerConfig,
  fetchImpl: typeof fetch = fetch,
): WebrtcWorkerClient {
  const baseUrl = config.webrtcWorkerUrl.replace(/\/+$/, "");

  return {
    async issueTurnCredential(input) {
      const secret = config.serviceSecret;
      if (!secret) throw new WebrtcServiceNotConfiguredError();

      const path = "/v1/turn-credentials";
      const rawBody = JSON.stringify({
        account: input.account,
        sub: input.sub,
        ...(input.ttlSeconds === undefined ? {} : { ttlSeconds: input.ttlSeconds }),
        ...(input.via === undefined ? {} : { via: input.via }),
      });
      const signature = signWebrtcServiceRequest({
        secret,
        method: "POST",
        pathWithQuery: path,
        body: rawBody,
        service: WEBRTC_CALLER_SERVICE,
      });

      let response: Response;
      try {
        response = await fetchImpl(`${baseUrl}${path}`, {
          method: "POST",
          headers: {
            accept: "application/json",
            "content-type": "application/json",
            [WEBRTC_SERVICE_HEADER_NAMES.service]: signature.service,
            [WEBRTC_SERVICE_HEADER_NAMES.timestamp]: signature.timestamp,
            [WEBRTC_SERVICE_HEADER_NAMES.nonce]: signature.nonce,
            [WEBRTC_SERVICE_HEADER_NAMES.signature]: signature.signature,
          },
          body: rawBody,
          signal: AbortSignal.timeout(config.webrtcWorkerTimeoutMs),
        });
      } catch (err) {
        throw new WebrtcWorkerRequestError(
          0,
          "E_UNAVAILABLE",
          `webrtc.worker 不可达：${(err as Error).message}`,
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
          typeof record.message === "string"
            ? record.message
            : `webrtc.worker 返回 ${response.status}`;
        const retryAfter = Number(response.headers.get("Retry-After"));
        throw new WebrtcWorkerRequestError(
          response.status,
          code,
          message,
          payload,
          Number.isFinite(retryAfter) && retryAfter > 0 ? retryAfter : 0,
        );
      }

      const record = (payload ?? {}) as Partial<IssuedTurnCredential>;
      if (
        !Array.isArray(record.iceServers) ||
        typeof record.credential !== "string" ||
        typeof record.username !== "string" ||
        typeof record.expiresAt !== "string" ||
        typeof record.ttlSeconds !== "number" ||
        typeof record.quota !== "object" ||
        record.quota === null
      ) {
        throw new WebrtcWorkerRequestError(
          response.status,
          "E_UNAVAILABLE",
          "webrtc.worker 响应格式不符合契约",
          payload,
        );
      }
      return record as IssuedTurnCredential;
    },
  };
}
