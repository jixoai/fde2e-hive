import { describe, expect, it } from "vitest";
import {
  NonceCache,
  bodySha256,
  canonicalString,
  signServiceRequest,
  verifyServiceToken,
} from "../src/auth/serviceToken.ts";
import { TEST_SERVICE_SECRET } from "./helpers.ts";

const VECTOR = {
  method: "POST",
  pathWithQuery: "/v1/turn-credentials?account=u_demo",
  body: '{"account":"u_demo"}',
  timestamp: 1_760_000_000,
  nonce: "abcdef0123456789",
  service: "webrtc-test",
  bodyHash: "2fb5853d2582486ce4bbf66eca3060a0efa57a333db9eb543689ee331242f6e1",
  signature: "0c8e9d8af66ef536d4862aa4f5c654700d64ec1612d4f0175acb15695351de8b",
} as const;

function headersOf(overrides: Partial<Record<"service" | "timestamp" | "nonce" | "signature", string>> = {}) {
  return {
    service: overrides.service ?? VECTOR.service,
    timestamp: overrides.timestamp ?? String(VECTOR.timestamp),
    nonce: overrides.nonce ?? VECTOR.nonce,
    signature: overrides.signature ?? VECTOR.signature,
  };
}

function verify(
  overrides: {
    secret?: string;
    headers?: ReturnType<typeof headersOf>;
    method?: string;
    pathWithQuery?: string;
    body?: string;
    nowSeconds?: number;
    nonceCache?: NonceCache;
  } = {},
) {
  return verifyServiceToken({
    secret: overrides.secret ?? TEST_SERVICE_SECRET,
    headers: overrides.headers ?? headersOf(),
    method: overrides.method ?? VECTOR.method,
    pathWithQuery: overrides.pathWithQuery ?? VECTOR.pathWithQuery,
    body: overrides.body ?? VECTOR.body,
    nowSeconds: overrides.nowSeconds ?? VECTOR.timestamp,
    windowSeconds: 300,
    nonceCache: overrides.nonceCache ?? new NonceCache(),
  });
}

describe("T2.1 服务令牌签名规范", () => {
  it("design §2.4 冻结向量：canonical string 与 signature 逐字一致", () => {
    expect(bodySha256(VECTOR.body)).toBe(VECTOR.bodyHash);
    expect(
      canonicalString({
        method: VECTOR.method,
        pathWithQuery: VECTOR.pathWithQuery,
        timestamp: String(VECTOR.timestamp),
        nonce: VECTOR.nonce,
        bodyHash: VECTOR.bodyHash,
        service: VECTOR.service,
      }),
    ).toBe(
      `POST\n${VECTOR.pathWithQuery}\n${VECTOR.timestamp}\n${VECTOR.nonce}\n${VECTOR.bodyHash}\n${VECTOR.service}`,
    );
    expect(
      signServiceRequest({
        secret: TEST_SERVICE_SECRET,
        method: VECTOR.method,
        pathWithQuery: VECTOR.pathWithQuery,
        body: VECTOR.body,
        service: VECTOR.service,
        timestamp: VECTOR.timestamp,
        nonce: VECTOR.nonce,
      }).signature,
    ).toBe(VECTOR.signature);
  });

  it("合法签名通过", () => {
    expect(verify()).toEqual({
      ok: true,
      service: VECTOR.service,
      timestamp: VECTOR.timestamp,
      nonce: VECTOR.nonce,
    });
  });

  it("错误 secret / 签名被篡改 → invalid", () => {
    expect(verify({ secret: "x".repeat(32) })).toEqual({ ok: false, reason: "invalid" });
    expect(
      verify({ headers: headersOf({ signature: `f${VECTOR.signature.slice(1)}` }) }),
    ).toEqual({ ok: false, reason: "invalid" });
  });

  it("body / path 篡改 → invalid", () => {
    expect(verify({ body: '{"account":"u_evil"}' })).toEqual({ ok: false, reason: "invalid" });
    expect(verify({ pathWithQuery: "/v1/turn-credentials?account=u_evil" })).toEqual({
      ok: false,
      reason: "invalid",
    });
    expect(verify({ method: "PUT" })).toEqual({ ok: false, reason: "invalid" });
  });

  it("时间窗：±300s 内通过，越界拒绝", () => {
    expect(verify({ nowSeconds: VECTOR.timestamp + 300 }).ok).toBe(true);
    expect(verify({ nowSeconds: VECTOR.timestamp + 301 })).toEqual({
      ok: false,
      reason: "timestamp_out_of_window",
    });
    expect(verify({ nowSeconds: VECTOR.timestamp - 301 })).toEqual({
      ok: false,
      reason: "timestamp_out_of_window",
    });
  });

  it("nonce 重放：同一 nonce 第二次 → nonce_replayed", () => {
    const cache = new NonceCache();
    expect(verify({ nonceCache: cache }).ok).toBe(true);
    expect(verify({ nonceCache: cache })).toEqual({ ok: false, reason: "nonce_replayed" });
  });

  it("缺头 / 畸形头 → missing / invalid", () => {
    expect(
      verifyServiceToken({
        secret: TEST_SERVICE_SECRET,
        headers: {},
        method: VECTOR.method,
        pathWithQuery: VECTOR.pathWithQuery,
        body: VECTOR.body,
        nowSeconds: VECTOR.timestamp,
        windowSeconds: 300,
        nonceCache: new NonceCache(),
      }),
    ).toEqual({ ok: false, reason: "missing" });
    expect(verify({ headers: headersOf({ nonce: "short" }) })).toEqual({
      ok: false,
      reason: "invalid",
    });
    expect(verify({ headers: headersOf({ service: "Bad Service" }) })).toEqual({
      ok: false,
      reason: "invalid",
    });
  });

  it("NonceCache 过期后可复用同一 nonce", () => {
    const cache = new NonceCache(10);
    expect(cache.checkAndSet("svc", "abcdef0123456789", 100)).toBe(true);
    expect(cache.checkAndSet("svc", "abcdef0123456789", 105)).toBe(false);
    expect(cache.checkAndSet("svc", "abcdef0123456789", 111)).toBe(true);
  });
});
