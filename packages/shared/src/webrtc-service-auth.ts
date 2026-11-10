import { createHash, createHmac, randomBytes } from "node:crypto";

/**
 * hive → webrtc-worker 服务令牌（`POST /v1/turn-credentials` 等）的签名规范。
 *
 * **规范单源**：与 `apps/webrtc-worker/src/auth/serviceToken.ts` 的 canonical string 逐字一致
 * （该文件为服务端验签实现；本文件为调用方签名实现）。两端由 API 集成测试用固定向量对拍，
 * 任何一侧改动 MUST 让对拍用例失败。
 *
 * canonical string（LF 连接）：
 *   METHOD\nPATH_WITH_QUERY\nTIMESTAMP_SECONDS\nNONCE\nBODY_SHA256_HEX\nSERVICE_ID
 * signature = hex(HMAC-SHA256(SERVICE_SECRET, canonical))
 *
 * 请求头：`X-FDE2E-Service` / `X-FDE2E-Timestamp` / `X-FDE2E-Nonce` / `X-FDE2E-Signature`。
 * 时间戳为**秒**（不是毫秒）；nonce 为 16 字节随机数的 base64url。
 */
export const WEBRTC_SERVICE_HEADER_NAMES = {
  service: "x-fde2e-service",
  timestamp: "x-fde2e-timestamp",
  nonce: "x-fde2e-nonce",
  signature: "x-fde2e-signature",
} as const;

export const WEBRTC_SERVICE_ID_PATTERN = /^[a-z][a-z0-9._-]{1,31}$/;
export const WEBRTC_NONCE_PATTERN = /^[A-Za-z0-9_-]{16,64}$/;

export function webrtcBodySha256(
  body: string | Uint8Array | ArrayBuffer | null | undefined,
): string {
  const hash = createHash("sha256");
  if (typeof body === "string" || body instanceof Uint8Array) {
    hash.update(body);
  } else if (body instanceof ArrayBuffer) {
    hash.update(new Uint8Array(body));
  }
  return hash.digest("hex");
}

export function buildWebrtcCanonicalString(input: {
  method: string;
  pathWithQuery: string;
  timestamp: string;
  nonce: string;
  bodyHash: string;
  service: string;
}): string {
  return [
    input.method.toUpperCase(),
    input.pathWithQuery,
    input.timestamp,
    input.nonce,
    input.bodyHash,
    input.service,
  ].join("\n");
}

export function randomWebrtcNonce(): string {
  return randomBytes(16).toString("base64url");
}

export type WebrtcServiceSignature = {
  service: string;
  timestamp: string;
  nonce: string;
  signature: string;
};

/**
 * 生成完整签名头（timestamp 缺省取当前秒；nonce 缺省随机）。
 * `service` 必须是稳定的调用方标识（webrtc-worker 只校验形状，并写入签发审计 `issued_by`）。
 */
export function signWebrtcServiceRequest(input: {
  secret: string;
  method: string;
  pathWithQuery: string;
  body?: string | Uint8Array | null;
  service: string;
  timestamp?: number;
  nonce?: string;
}): WebrtcServiceSignature {
  if (!WEBRTC_SERVICE_ID_PATTERN.test(input.service)) {
    throw new Error("service 需匹配 ^[a-z][a-z0-9._-]{1,31}$");
  }
  const timestamp = String(input.timestamp ?? Math.floor(Date.now() / 1000));
  const nonce = input.nonce ?? randomWebrtcNonce();
  if (!WEBRTC_NONCE_PATTERN.test(nonce)) {
    throw new Error("nonce 需匹配 ^[A-Za-z0-9_-]{16,64}$");
  }
  const canonical = buildWebrtcCanonicalString({
    method: input.method,
    pathWithQuery: input.pathWithQuery,
    timestamp,
    nonce,
    bodyHash: webrtcBodySha256(input.body ?? null),
    service: input.service,
  });
  return {
    service: input.service,
    timestamp,
    nonce,
    signature: createHmac("sha256", input.secret).update(canonical).digest("hex"),
  };
}
