import { describe, expect, it } from "vitest";
import {
  buildIceServers,
  mintTurnCredential,
  turnCredentialPassword,
} from "../src/turn/credential.ts";
import { TEST_TURN_SECRET } from "./helpers.ts";

describe("T2.2 凭证数学（coturn REST / use-auth-secret）", () => {
  it("冻结向量：username=expiry:sub 且 password 与独立 HMAC 一致", () => {
    const minted = mintTurnCredential({
      turnSecret: TEST_TURN_SECRET,
      sub: "u_demo",
      ttlSeconds: 3600,
      nowMs: 1_760_000_000_000,
    });
    expect(minted.username).toBe("1760003600:u_demo");
    expect(minted.credential).toBe("oL0ycWIIrOt6YuDRnBlI8PfBeQw=");
    expect(minted.expiresAt.toISOString()).toBe("2025-10-09T09:53:20.000Z");
    // 独立重算（防实现与向量同源漂移）
    expect(turnCredentialPassword(TEST_TURN_SECRET, minted.username)).toBe(minted.credential);
  });

  it("TTL 边界：300/86400 合法，越界拒绝", () => {
    const min = mintTurnCredential({
      turnSecret: TEST_TURN_SECRET,
      sub: "u1",
      ttlSeconds: 300,
      nowMs: 0,
    });
    expect(min.username).toBe("300:u1");
    expect(() =>
      mintTurnCredential({ turnSecret: TEST_TURN_SECRET, sub: "u1", ttlSeconds: 299 }),
    ).toThrow();
    expect(() =>
      mintTurnCredential({ turnSecret: TEST_TURN_SECRET, sub: "u1", ttlSeconds: 86_401 }),
    ).toThrow();
  });

  it("sub 约束：只允许 [A-Za-z0-9._-]{1,64}", () => {
    expect(() =>
      mintTurnCredential({ turnSecret: TEST_TURN_SECRET, sub: "bad:sub", ttlSeconds: 600 }),
    ).toThrow();
    expect(() =>
      mintTurnCredential({ turnSecret: TEST_TURN_SECRET, sub: "", ttlSeconds: 600 }),
    ).toThrow();
    expect(() =>
      mintTurnCredential({ turnSecret: TEST_TURN_SECRET, sub: "a".repeat(65), ttlSeconds: 600 }),
    ).toThrow();
  });

  it("iceServers：STUN 恒给；凭证存在时追加 TURN UDP/TCP 两条 URL", () => {
    expect(
      buildIceServers({
        stunUrl: "stun:webrtc.fde2e.com:3478",
        turnHost: "webrtc.fde2e.com",
        turnPort: 3479,
      }),
    ).toEqual([{ urls: ["stun:webrtc.fde2e.com:3478"] }]);

    expect(
      buildIceServers({
        stunUrl: "stun:webrtc.fde2e.com:3478",
        turnHost: "webrtc.fde2e.com",
        turnPort: 3479,
        username: "1760003600:u_demo",
        credential: "secret-value",
      }),
    ).toEqual([
      { urls: ["stun:webrtc.fde2e.com:3478"] },
      {
        urls: [
          "turn:webrtc.fde2e.com:3479?transport=udp",
          "turn:webrtc.fde2e.com:3479?transport=tcp",
        ],
        username: "1760003600:u_demo",
        credential: "secret-value",
      },
    ]);
  });
});
