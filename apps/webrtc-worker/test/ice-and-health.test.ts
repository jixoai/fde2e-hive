import { afterAll, beforeAll, beforeEach, describe, expect, it } from "vitest";
import {
  createTestApp,
  errorOf,
  requestJson,
  resetTestDatabase,
  signedHeaders,
  signedRequest,
  type TestApp,
} from "./helpers.ts";

type Json = Record<string, unknown>;

describe("T3.2 /v1/ice 与 T3.3 /healthz", () => {
  let t: TestApp;
  const extraApps: TestApp[] = [];

  beforeAll(async () => {
    t = await createTestApp();
  });
  afterAll(async () => {
    await t.close();
    for (const app of extraApps.splice(0)) await app.close();
  });
  beforeEach(async () => {
    await resetTestDatabase(t.pool);
  });

  it("匿名 /v1/ice：与一期逐字一致，仅 STUN，max-age=300、CORS *", async () => {
    const res = await requestJson(t.app, "GET", "/v1/ice");
    expect(res.status).toBe(200);
    expect(res.body).toEqual({ iceServers: [{ urls: ["stun:webrtc.fde2e.com:3478"] }] });
    expect(res.headers.get("cache-control")).toBe("public, max-age=300");
    expect(res.headers.get("access-control-allow-origin")).toBe("*");
  });

  it("签名 /v1/ice?account=：返回 STUN + TURN，签发入库 via=ice，no-store", async () => {
    const res = await signedRequest(t.app, "GET", "/v1/ice?account=u_ice");
    expect(res.status).toBe(200);
    const body = res.body as { iceServers: Json[]; expiresAt: string };
    expect(body.iceServers).toHaveLength(2);
    expect(body.iceServers[1]).toMatchObject({
      urls: [
        "turn:webrtc.fde2e.com:3479?transport=udp",
        "turn:webrtc.fde2e.com:3479?transport=tcp",
      ],
    });
    expect(body.iceServers[1]?.username).toMatch(/^\d+:u_ice$/);
    expect(res.headers.get("cache-control")).toBe("no-store");

    const rows = await t.pool.query(`SELECT account_id, via FROM turn_credentials`);
    expect(rows.rowCount).toBe(1);
    expect(rows.rows[0]).toMatchObject({ account_id: "u_ice", via: "ice" });
  });

  it("半套签名头 / 非法签名 → 401（不降级为匿名 STUN）", async () => {
    const partial = await requestJson(t.app, "GET", "/v1/ice", {
      headers: { "x-fde2e-service": "webrtc-test" },
    });
    expect(partial.status).toBe(401);
    expect(errorOf(partial.body).code).toBe("E_SERVICE_UNAUTHENTICATED");
    expect(errorOf(partial.body).reason).toBe("missing");

    const headers = signedHeaders({ method: "GET", pathWithQuery: "/v1/ice?account=u_ice" });
    headers["x-fde2e-signature"] = "f".repeat(64);
    const bad = await requestJson(t.app, "GET", "/v1/ice?account=u_ice", { headers });
    expect(bad.status).toBe(401);
    expect(errorOf(bad.body).reason).toBe("invalid");
  });

  it("签名缺 account → 400；封禁账号 → 403；非 GET/HEAD → 405", async () => {
    const missing = await signedRequest(t.app, "GET", "/v1/ice");
    expect(missing.status).toBe(400);
    expect(errorOf(missing.body).code).toBe("E_VALIDATION");

    await signedRequest(t.app, "POST", "/v1/admin/accounts/u_ice_ban/ban", { body: {} });
    const banned = await signedRequest(t.app, "GET", "/v1/ice?account=u_ice_ban");
    expect(banned.status).toBe(403);
    expect(errorOf(banned.body).code).toBe("E_TURN_BANNED");

    const post = await requestJson(t.app, "POST", "/v1/ice");
    expect(post.status).toBe(405);
  });

  it("healthz：DB 与探针均成功 → 200", async () => {
    const res = await requestJson(t.app, "GET", "/healthz");
    expect(res.status).toBe(200);
    expect(res.body).toMatchObject({
      ok: true,
      db: "ok",
      coturn: { reachable: true, rttMs: 1 },
    });
  });

  it("healthz：coturn 不可达 → 503（无 secret 泄漏）", async () => {
    const app = await createTestApp({}, async () => ({ reachable: false, error: "timeout" }));
    extraApps.push(app);
    const res = await requestJson(app.app, "GET", "/healthz");
    expect(res.status).toBe(503);
    expect(res.body).toMatchObject({
      ok: false,
      db: "ok",
      coturn: { reachable: false, error: "timeout" },
    });
    expect(JSON.stringify(res.body)).not.toContain("SERVICE_SECRET");
    expect(JSON.stringify(res.body)).not.toContain("TURN_SECRET");
  });
});
