import { createHash, createHmac, randomBytes, timingSafeEqual } from "node:crypto";

/**
 * 服务令牌 HMAC 签名规范（design §2，规范单源；hive/omni 等调用方必须逐字一致）。
 *
 * canonical string（LF 连接）：
 *   METHOD\nPATH_WITH_QUERY\nTIMESTAMP\nNONCE\nBODY_SHA256_HEX\nSERVICE_ID
 * signature = hex(HMAC-SHA256(SERVICE_SECRET, canonical))
 */
export const SERVICE_ID_PATTERN = /^[a-z][a-z0-9._-]{1,31}$/;
export const NONCE_PATTERN = /^[A-Za-z0-9_-]{16,64}$/;
const SIGNATURE_PATTERN = /^[0-9a-f]{64}$/;

export const SERVICE_HEADER_NAMES = {
  service: "x-fde2e-service",
  timestamp: "x-fde2e-timestamp",
  nonce: "x-fde2e-nonce",
  signature: "x-fde2e-signature",
} as const;

export type ServiceHeaders = {
  service?: string | undefined;
  timestamp?: string | undefined;
  nonce?: string | undefined;
  signature?: string | undefined;
};

export type ServiceVerifyResult =
  | { ok: true; service: string; timestamp: number; nonce: string }
  | {
      ok: false;
      reason: "missing" | "invalid" | "timestamp_out_of_window" | "nonce_replayed";
    };

/** nonce 重放缓存（单进程内存；多实例部署需改共享存储——design §2.3） */
export class NonceCache {
  private readonly entries = new Map<string, number>();
  private readonly ttlSeconds: number;
  private readonly maxEntries: number;

  constructor(ttlSeconds = 600, maxEntries = 100_000) {
    this.ttlSeconds = ttlSeconds;
    this.maxEntries = maxEntries;
  }

  get size(): number {
    return this.entries.size;
  }

  /** 首次使用返回 true；窗口内重复使用返回 false。 */
  checkAndSet(service: string, nonce: string, nowSeconds: number): boolean {
    this.prune(nowSeconds);
    const key = `${service}\u0000${nonce}`;
    const existing = this.entries.get(key);
    if (existing !== undefined && existing > nowSeconds) return false;
    this.entries.set(key, nowSeconds + this.ttlSeconds);
    return true;
  }

  private prune(nowSeconds: number): void {
    if (this.entries.size < this.maxEntries) {
      // 低频清理：每约 256 次调用顺带扫一遍（避免每次全量遍历）
      if ((nowSeconds & 0xff) !== 0) return;
    }
    for (const [key, expiresAt] of this.entries) {
      if (expiresAt <= nowSeconds) this.entries.delete(key);
    }
    if (this.entries.size <= this.maxEntries) return;
    const overflow = this.entries.size - this.maxEntries;
    let removed = 0;
    for (const key of this.entries.keys()) {
      this.entries.delete(key);
      removed += 1;
      if (removed >= overflow) break;
    }
  }
}

export function bodySha256(body: string | Uint8Array | ArrayBuffer | null | undefined): string {
  const hash = createHash("sha256");
  if (typeof body === "string" || body instanceof Uint8Array) {
    hash.update(body);
  } else if (body instanceof ArrayBuffer) {
    hash.update(new Uint8Array(body));
  }
  return hash.digest("hex");
}

export function canonicalString(input: {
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

export function signServiceRequest(input: {
  secret: string;
  method: string;
  pathWithQuery: string;
  body?: string | Uint8Array | null;
  service: string;
  timestamp?: number;
  nonce?: string;
}): {
  service: string;
  timestamp: string;
  nonce: string;
  signature: string;
} {
  const timestamp = input.timestamp ?? Math.floor(Date.now() / 1000);
  const nonce = input.nonce ?? randomNonce();
  const canonical = canonicalString({
    method: input.method,
    pathWithQuery: input.pathWithQuery,
    timestamp: String(timestamp),
    nonce,
    bodyHash: bodySha256(input.body ?? null),
    service: input.service,
  });
  const signature = createHmac("sha256", input.secret).update(canonical).digest("hex");
  return { service: input.service, timestamp: String(timestamp), nonce, signature };
}

export function randomNonce(): string {
  // 16 字节随机数 → 22 位 base64url 字符（满足 NONCE_PATTERN）
  return randomBytes(16).toString("base64url");
}

export function verifyServiceToken(input: {
  secret: string;
  headers: ServiceHeaders;
  method: string;
  pathWithQuery: string;
  body: string | Uint8Array | ArrayBuffer | null | undefined;
  nowSeconds: number;
  windowSeconds: number;
  nonceCache: NonceCache;
}): ServiceVerifyResult {
  const { service, timestamp, nonce, signature } = input.headers;
  if (!service || !timestamp || !nonce || !signature) return { ok: false, reason: "missing" };
  if (!SERVICE_ID_PATTERN.test(service)) return { ok: false, reason: "invalid" };
  if (!NONCE_PATTERN.test(nonce)) return { ok: false, reason: "invalid" };
  if (!SIGNATURE_PATTERN.test(signature)) return { ok: false, reason: "invalid" };
  if (!/^\d{1,12}$/.test(timestamp)) return { ok: false, reason: "invalid" };
  const timestampSeconds = Number(timestamp);
  if (
    !Number.isSafeInteger(timestampSeconds) ||
    Math.abs(input.nowSeconds - timestampSeconds) > input.windowSeconds
  ) {
    return { ok: false, reason: "timestamp_out_of_window" };
  }

  const canonical = canonicalString({
    method: input.method,
    pathWithQuery: input.pathWithQuery,
    timestamp,
    nonce,
    bodyHash: bodySha256(input.body ?? null),
    service,
  });
  const expected = createHmac("sha256", input.secret).update(canonical).digest("hex");
  const expectedBuf = Buffer.from(expected, "hex");
  const actualBuf = Buffer.from(signature, "hex");
  if (expectedBuf.length !== actualBuf.length || !timingSafeEqual(expectedBuf, actualBuf)) {
    return { ok: false, reason: "invalid" };
  }
  if (!input.nonceCache.checkAndSet(service, nonce, input.nowSeconds)) {
    return { ok: false, reason: "nonce_replayed" };
  }
  return { ok: true, service, timestamp: timestampSeconds, nonce };
}
