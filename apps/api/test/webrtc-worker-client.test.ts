import { afterEach, describe, expect, it, vi } from "vitest";
import {
  WEBRTC_SERVICE_HEADER_NAMES,
  buildWebrtcCanonicalString,
  signWebrtcServiceRequest,
  webrtcBodySha256,
} from "@fde2e-hive/shared";
import {
  canonicalString as workerCanonicalString,
  signServiceRequest as workerSignServiceRequest,
} from "../../webrtc-worker/src/auth/serviceToken.ts";
import { TEST_SERVICE_SECRET } from "../../webrtc-worker/test/helpers.ts";
import {
  WEBRTC_CALLER_SERVICE,
  WebrtcServiceNotConfiguredError,
  WebrtcWorkerRequestError,
  createWebrtcWorkerClient,
} from "../src/domain/webrtcWorker.ts";

const SECRET = "s".repeat(48);
const fetchMock = vi.fn<typeof fetch>();

/**
 * design §2.4 冻结向量：与 `apps/webrtc-worker/test/service-token.test.ts` 的 VECTOR
 * **逐字一致**（同一 secret 常量 + 同一 method/path/ts/nonce/body + 同一期望 hex）。
 * 复核指出此前 hive 侧只有「两实现输出相等」的镜像断言——两侧同时漂移仍会绿；
 * 本用例钉住绝对期望值，且 secret 直接取 worker 测试常量（单源），任一侧实现或常量漂移必红。
 */
const FROZEN_VECTOR = {
  method: "POST",
  pathWithQuery: "/v1/turn-credentials?account=u_demo",
  body: '{"account":"u_demo"}',
  timestamp: 1_760_000_000,
  nonce: "abcdef0123456789",
  service: "webrtc-test",
  bodyHash: "2fb5853d2582486ce4bbf66eca3060a0efa57a333db9eb543689ee331242f6e1",
  signature: "0c8e9d8af66ef536d4862aa4f5c654700d64ec1612d4f0175acb15695351de8b",
} as const;

function jsonResponse(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

const SUCCESS_BODY = {
  username: "1760003600:hive-webrtcuser",
  credential: "credential-value",
  expiresAt: "2026-11-09T09:00:00.000Z",
  ttlSeconds: 3600,
  iceServers: [
    { urls: ["stun:webrtc.fde2e.com:3478"] },
    {
      urls: [
        "turn:webrtc.fde2e.com:3479?transport=udp",
        "turn:webrtc.fde2e.com:3479?transport=tcp",
      ],
      username: "1760003600:hive-webrtcuser",
      credential: "credential-value",
    },
  ],
  quota: { concurrentLimit: 8, concurrentUsed: 1, dailyLimit: 200, dailyUsed: 1 },
};

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("webrtc 服务签名：与 worker 验签实现逐字一致（漂移锁）", () => {
  it("canonical string / body hash / 签名与 worker 完全一致", () => {
    const input = {
      method: "POST",
      pathWithQuery: "/v1/turn-credentials",
      body: JSON.stringify({ account: "alice", sub: "hive-alice", via: "hive" }),
      service: WEBRTC_CALLER_SERVICE,
      timestamp: 1_760_000_000,
      nonce: "abcdefghijklmnopqrstuv",
    } as const;

    expect(webrtcBodySha256(input.body)).toMatch(/^[0-9a-f]{64}$/);

    const shared = signWebrtcServiceRequest({ secret: SECRET, ...input });
    const worker = workerSignServiceRequest({ secret: SECRET, ...input });
    expect(shared).toEqual(worker);

    expect(
      buildWebrtcCanonicalString({
        method: input.method,
        pathWithQuery: input.pathWithQuery,
        timestamp: String(input.timestamp),
        nonce: input.nonce,
        bodyHash: webrtcBodySha256(input.body),
        service: input.service,
      }),
    ).toBe(
      workerCanonicalString({
        method: input.method,
        pathWithQuery: input.pathWithQuery,
        timestamp: String(input.timestamp),
        nonce: input.nonce,
        bodyHash: webrtcBodySha256(input.body),
        service: input.service,
      }),
    );
    expect(shared.signature).toMatch(/^[0-9a-f]{64}$/);
  });

  it("冻结向量（同 worker test VECTOR 逐字一致）：bodyHash 与签名 hex 钉死", () => {
    expect(webrtcBodySha256(FROZEN_VECTOR.body)).toBe(FROZEN_VECTOR.bodyHash);

    const signInput = {
      secret: TEST_SERVICE_SECRET,
      method: FROZEN_VECTOR.method,
      pathWithQuery: FROZEN_VECTOR.pathWithQuery,
      body: FROZEN_VECTOR.body,
      service: FROZEN_VECTOR.service,
      timestamp: FROZEN_VECTOR.timestamp,
      nonce: FROZEN_VECTOR.nonce,
    } as const;

    // hive 侧（shared 客户端签名）= 绝对期望值
    expect(signWebrtcServiceRequest(signInput).signature).toBe(FROZEN_VECTOR.signature);
    // worker 侧（服务端验签实现）（同 secret 同参数）也等于同一期望值 → 双端逐字一致
    expect(workerSignServiceRequest(signInput).signature).toBe(FROZEN_VECTOR.signature);
  });
});

describe("createWebrtcWorkerClient", () => {
  it("签名调用 POST /v1/turn-credentials 并解析响应", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse(SUCCESS_BODY));
    vi.stubGlobal("fetch", fetchMock);
    const client = createWebrtcWorkerClient({
      serviceSecret: SECRET,
      webrtcWorkerUrl: "http://127.0.0.1:15450/",
      webrtcWorkerTimeoutMs: 2000,
    });
    const result = await client.issueTurnCredential({
      account: "webrtcuser",
      sub: "hive-webrtcuser",
      via: "hive",
    });
    expect(result).toMatchObject({ ttlSeconds: 3600, username: SUCCESS_BODY.username });

    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("http://127.0.0.1:15450/v1/turn-credentials");
    expect(init.method).toBe("POST");
    const headers = new Headers(init.headers);
    expect(headers.get(WEBRTC_SERVICE_HEADER_NAMES.service)).toBe("hive-api");
    expect(headers.get(WEBRTC_SERVICE_HEADER_NAMES.timestamp)).toMatch(/^\d{10}$/);
    expect(headers.get(WEBRTC_SERVICE_HEADER_NAMES.nonce)).toMatch(/^[A-Za-z0-9_-]{16,64}$/);
    expect(headers.get(WEBRTC_SERVICE_HEADER_NAMES.signature)).toMatch(/^[0-9a-f]{64}$/);
    expect(JSON.parse(String(init.body))).toEqual({
      account: "webrtcuser",
      sub: "hive-webrtcuser",
      via: "hive",
    });
  });

  it("429 保留 Retry-After 秒数", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ code: "E_TURN_DAILY_QUOTA", message: "额度用尽" }, 429, {
        "Retry-After": "77",
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const client = createWebrtcWorkerClient({
      serviceSecret: SECRET,
      webrtcWorkerUrl: "http://127.0.0.1:15450",
      webrtcWorkerTimeoutMs: 2000,
    });
    await expect(
      client.issueTurnCredential({ account: "alice", sub: "hive-alice" }),
    ).rejects.toMatchObject({
      name: "WebrtcWorkerRequestError",
      status: 429,
      code: "E_TURN_DAILY_QUOTA",
      retryAfterSec: 77,
    });
  });

  it("网络失败归一为 E_UNAVAILABLE", async () => {
    fetchMock.mockRejectedValueOnce(new Error("connect ECONNREFUSED"));
    vi.stubGlobal("fetch", fetchMock);
    const client = createWebrtcWorkerClient({
      serviceSecret: SECRET,
      webrtcWorkerUrl: "http://127.0.0.1:15450",
      webrtcWorkerTimeoutMs: 2000,
    });
    await expect(
      client.issueTurnCredential({ account: "alice", sub: "hive-alice" }),
    ).rejects.toBeInstanceOf(WebrtcWorkerRequestError);
  });

  it("缺 SERVICE_SECRET → WebrtcServiceNotConfiguredError（绝不静默降级）", async () => {
    const client = createWebrtcWorkerClient({
      serviceSecret: null,
      webrtcWorkerUrl: "http://127.0.0.1:15450",
      webrtcWorkerTimeoutMs: 2000,
    });
    await expect(
      client.issueTurnCredential({ account: "alice", sub: "hive-alice" }),
    ).rejects.toBeInstanceOf(WebrtcServiceNotConfiguredError);
  });

  it("响应格式不符契约 → E_UNAVAILABLE（不透传半成品）", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ ttlSeconds: 3600 }));
    vi.stubGlobal("fetch", fetchMock);
    const client = createWebrtcWorkerClient({
      serviceSecret: SECRET,
      webrtcWorkerUrl: "http://127.0.0.1:15450",
      webrtcWorkerTimeoutMs: 2000,
    });
    await expect(
      client.issueTurnCredential({ account: "alice", sub: "hive-alice" }),
    ).rejects.toMatchObject({ code: "E_UNAVAILABLE" });
  });
});
