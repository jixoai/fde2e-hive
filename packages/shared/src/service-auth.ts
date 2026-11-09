import { createHash, createHmac, timingSafeEqual } from "node:crypto";

/**
 * hive ↔ site-worker 服务令牌（HMAC 请求签名，单一信源）。
 *
 * signing string：
 *   `v1\n<METHOD>\n<PATH_WITH_QUERY>\n<timestampMs>\n<sha256(body)hex>`
 *
 * 请求头：
 *   x-hive-ts   = 毫秒时间戳（十进制）
 *   x-hive-sign = HMAC-SHA256(SERVICE_SECRET, signing string) 的 hex
 *
 * 语义：method + path（含查询串）+ body 哈希 + 时间戳全部被覆盖；服务端允许
 * ±tolerance（默认 300s）的时间窗，并用常量时间比较签名。密钥只存部署环境。
 */
export const SERVICE_TS_HEADER = "x-hive-ts";
export const SERVICE_SIGN_HEADER = "x-hive-sign";
export const SERVICE_SIGNATURE_VERSION = "v1";
export const DEFAULT_SIGNATURE_TOLERANCE_MS = 5 * 60_000;

export type ServiceBody = string | Uint8Array | null | undefined;

function bodyBytes(body: ServiceBody): Uint8Array {
  if (body === null || body === undefined) return new Uint8Array();
  if (typeof body === "string") return new TextEncoder().encode(body);
  return body;
}

/** body 的 sha256 hex（空 body 也参与签名，避免「空 body 与缺 body」混淆） */
export function hashServiceBody(body: ServiceBody): string {
  return createHash("sha256").update(bodyBytes(body)).digest("hex");
}

export type ServiceSigningInput = {
  method: string;
  /** 路径＋查询串，如 `/api/routes?status=active` */
  path: string;
  timestampMs: number;
  body?: ServiceBody;
};

export function buildServiceSigningString(input: ServiceSigningInput): string {
  return [
    SERVICE_SIGNATURE_VERSION,
    input.method.toUpperCase(),
    input.path,
    String(input.timestampMs),
    hashServiceBody(input.body),
  ].join("\n");
}

function hmacHex(secret: string, signing: string): string {
  return createHmac("sha256", secret).update(signing).digest("hex");
}

export type ServiceSignature = {
  timestampMs: number;
  signature: string;
};

/** 生成请求签名（timestamp 默认取当前毫秒） */
export function signServiceRequest(
  input: Omit<ServiceSigningInput, "timestampMs"> & { secret: string; timestampMs?: number },
): ServiceSignature {
  const timestampMs = input.timestampMs ?? Date.now();
  const signing = buildServiceSigningString({ ...input, timestampMs });
  return { timestampMs, signature: hmacHex(input.secret, signing) };
}

export type VerifyServiceRequestInput = {
  secret: string;
  method: string;
  path: string;
  body?: ServiceBody;
  timestampHeader: string | null | undefined;
  signatureHeader: string | null | undefined;
  toleranceMs?: number;
  /** 测试注入；默认 Date.now() */
  nowMs?: number;
};

export type VerifyFailureReason =
  | "missing_headers"
  | "bad_timestamp"
  | "expired"
  | "bad_signature";

export type VerifyServiceRequestResult =
  | { ok: true; timestampMs: number }
  | { ok: false; reason: VerifyFailureReason };

/** 常量时间比较（长度不同也安全：先定长比较再判断） */
function safeEqualHex(expectedHex: string, providedHex: string): boolean {
  const expected = Buffer.from(expectedHex, "hex");
  let provided: Buffer;
  try {
    provided = Buffer.from(providedHex, "hex");
  } catch {
    return false;
  }
  if (provided.length !== expected.length) return false;
  return timingSafeEqual(expected, provided);
}

/**
 * 校验服务签名：缺头 → missing_headers；时间戳非法/超窗 → bad_timestamp/expired；
 * 签名不符 → bad_signature。时间窗先判，避免为过期请求做 HMAC 计算。
 */
export function verifyServiceRequest(input: VerifyServiceRequestInput): VerifyServiceRequestResult {
  const rawTs = input.timestampHeader?.trim();
  const rawSign = input.signatureHeader?.trim();
  if (!rawTs || !rawSign) return { ok: false, reason: "missing_headers" };

  if (!/^\d+$/.test(rawTs)) return { ok: false, reason: "bad_timestamp" };
  const timestampMs = Number(rawTs);
  if (!Number.isSafeInteger(timestampMs)) return { ok: false, reason: "bad_timestamp" };

  const toleranceMs = input.toleranceMs ?? DEFAULT_SIGNATURE_TOLERANCE_MS;
  const nowMs = input.nowMs ?? Date.now();
  if (Math.abs(nowMs - timestampMs) > toleranceMs) return { ok: false, reason: "expired" };

  const signing = buildServiceSigningString({
    method: input.method,
    path: input.path,
    timestampMs,
    body: input.body,
  });
  const expected = hmacHex(input.secret, signing);
  const provided = rawSign.startsWith(`${SERVICE_SIGNATURE_VERSION}=`)
    ? rawSign.slice(SERVICE_SIGNATURE_VERSION.length + 1)
    : rawSign;
  if (!safeEqualHex(expected, provided)) return { ok: false, reason: "bad_signature" };
  return { ok: true, timestampMs };
}
