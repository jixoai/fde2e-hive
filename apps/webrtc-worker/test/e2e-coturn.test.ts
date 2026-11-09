import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { allocateTurn } from "./support/turnClient.ts";
import {
  createTestApp,
  resetTestDatabase,
  signedRequest,
  type TestApp,
} from "./helpers.ts";

const HOST = process.env.E2E_TURN_HOST;
const PORT = Number(process.env.E2E_TURN_PORT ?? "0");
const SECRET = process.env.E2E_TURN_SECRET;
const RELAY_MIN = Number(process.env.E2E_TURN_RELAY_MIN ?? "49310");
const RELAY_MAX = Number(process.env.E2E_TURN_RELAY_MAX ?? "49350");
const ENABLED = HOST !== undefined && HOST !== "" && PORT > 0 && SECRET !== undefined && SECRET !== "";

describe.skipIf(!ENABLED)("T5.3 本地真 coturn E2E（凭证 → Allocate → relay 实分端口）", () => {
  let t: TestApp;

  beforeAll(async () => {
    t = await createTestApp({
      turnSecret: SECRET,
      turnHost: "127.0.0.1",
      turnPort: PORT,
    });
    await resetTestDatabase(t.pool);
  });
  afterAll(async () => {
    if (t) await t.close();
  });

  it("签发凭证后 TURN Allocate 成功，relay 端口落在公共段", async () => {
    const res = await signedRequest(t.app, "POST", "/v1/turn-credentials", {
      body: { account: "e2e_demo", sub: "e2e_sub", ttlSeconds: 600 },
    });
    expect(res.status).toBe(200);
    const body = res.body as { username: string; credential: string };
    expect(body.username).toMatch(/^\d+:e2e_sub$/);

    const allocation = await allocateTurn({
      host: HOST as string,
      port: PORT,
      username: body.username,
      credential: body.credential,
      timeoutMs: 3_000,
    });
    expect(allocation.realm).toBe("fde2e.com");
    expect(allocation.relayAddress.length).toBeGreaterThan(0);
    expect(allocation.relayPort).toBeGreaterThanOrEqual(RELAY_MIN);
    expect(allocation.relayPort).toBeLessThanOrEqual(RELAY_MAX);
    console.log(
      `[e2e] TURN Allocate PASS: relay=${allocation.relayAddress}:${allocation.relayPort} (${RELAY_MIN}-${RELAY_MAX})`,
    );
  }, 20_000);
});
