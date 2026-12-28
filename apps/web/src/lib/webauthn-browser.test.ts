// FDE2E Hive web —— WebAuthn 浏览器适配层单测
import { describe, expect, it } from "vitest";

import {
  assertionOptionsFromJSON,
  base64UrlToBytes,
  bytesToBase64Url,
  creationOptionsFromJSON,
  decodeChallenge,
  serializeAssertionCredential,
  serializeAttestationCredential,
} from "@/lib/webauthn-browser";

describe("base64url 编解码", () => {
  it("往返一致且剔除 padding", () => {
    const bytes = new Uint8Array([1, 2, 3, 250, 251, 252, 253, 254, 255]);
    const encoded = bytesToBase64Url(bytes);
    expect(encoded).not.toMatch(/[+/=]/);
    expect(Array.from(base64UrlToBytes(encoded))).toEqual(Array.from(bytes));
  });

  it("decodeChallenge 返回可用的 ArrayBuffer 视图", () => {
    const view = decodeChallenge("AQID");
    expect(Array.from(view)).toEqual([1, 2, 3]);
    expect(view.buffer.byteLength).toBe(3);
  });
});

describe("options 反序列化", () => {
  it("断言 options（外层 publicKey 包裹）", () => {
    const request = assertionOptionsFromJSON({
      publicKey: {
        challenge: "AQID",
        rpId: "hive.fde2e.com",
        allowCredentials: [{ id: "BAUG", type: "public-key", transports: ["internal", "hybrid"] }],
        userVerification: "preferred",
        timeout: 60_000,
      },
    });
    expect(request.rpId).toBe("hive.fde2e.com");
    expect(request.userVerification).toBe("preferred");
    expect(request.timeout).toBe(60_000);
    expect(Array.from(request.allowCredentials?.[0].id as Uint8Array)).toEqual([4, 5, 6]);
    expect(request.allowCredentials?.[0].transports).toEqual(["internal", "hybrid"]);
  });

  it("断言 options（直接结构、无 allowCredentials）", () => {
    const request = assertionOptionsFromJSON({ challenge: "AQID" });
    expect(request.challenge).toBeInstanceOf(Uint8Array);
    expect(request.allowCredentials).toBeUndefined();
  });

  it("缺少 challenge 时抛错", () => {
    expect(() => assertionOptionsFromJSON({})).toThrow("挑战缺失");
  });

  it("注册 options（含 user.id / excludeCredentials / pubKeyCredParams）", () => {
    const creation = creationOptionsFromJSON({
      publicKey: {
        challenge: "BAUG",
        rp: { id: "hive.fde2e.com", name: "FDE2E Hive" },
        user: { id: "dXNlcg", name: "alice", displayName: "Alice" },
        pubKeyCredParams: [
          { type: "public-key", alg: -7 },
          { type: "public-key", alg: -257 },
        ],
        excludeCredentials: [{ id: "BAUG", type: "public-key" }],
        authenticatorSelection: { residentKey: "required", userVerification: "preferred" },
      },
    });
    expect(creation.rp.id).toBe("hive.fde2e.com");
    expect(Array.from(creation.user.id as Uint8Array)).toEqual(
      Array.from(new TextEncoder().encode("user")),
    );
    expect(creation.pubKeyCredParams).toHaveLength(2);
    expect(creation.excludeCredentials).toHaveLength(1);
    expect(creation.authenticatorSelection?.residentKey).toBe("required");
  });

  it("注册 options 不完整时抛错", () => {
    expect(() => creationOptionsFromJSON({ publicKey: { challenge: "AQID" } as never })).toThrow(
      "注册参数不完整",
    );
  });
});

describe("凭据序列化", () => {
  const bytes = (arr: number[]) => new Uint8Array(arr).buffer;

  it("断言凭据序列化对齐服务端契约", () => {
    const credential = {
      id: "AQID",
      rawId: bytes([1, 2, 3]),
      type: "public-key",
      getClientExtensionResults: () => ({}),
      response: {
        clientDataJSON: bytes([4, 5]),
        authenticatorData: bytes([6, 7]),
        signature: bytes([8, 9]),
        userHandle: bytes([10]),
      },
    } as unknown as PublicKeyCredential;
    const out = serializeAssertionCredential(credential) as {
      id: string;
      rawId: string;
      response: Record<string, string>;
    };
    expect(out.id).toBe("AQID");
    expect(out.rawId).toBe("AQID");
    expect(out.response.clientDataJSON).toBe("BAU");
    expect(out.response.authenticatorData).toBe("Bgc");
    expect(out.response.signature).toBe("CAk");
    expect(out.response.userHandle).toBe("Cg");
  });

  it("注册凭据序列化带 transports", () => {
    const credential = {
      id: "AQID",
      rawId: bytes([1, 2, 3]),
      type: "public-key",
      getClientExtensionResults: () => ({}),
      response: {
        clientDataJSON: bytes([4, 5]),
        attestationObject: bytes([6, 7]),
        getTransports: () => ["internal", "hybrid"],
      },
    } as unknown as PublicKeyCredential;
    const out = serializeAttestationCredential(credential) as {
      response: { transports?: string[]; attestationObject: string };
    };
    expect(out.response.transports).toEqual(["internal", "hybrid"]);
    expect(out.response.attestationObject).toBe("Bgc");
  });
});
