import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import { updateAccountFlags } from "../src/domain/accounts.ts";
import {
  asRecord,
  createTestApp,
  FakeSiteWorkerClient,
  FakeTunnelWorkerClient,
  FakeWebrtcWorkerClient,
  loginAs,
  resetTestDatabase,
  TestClient,
  type TestApp,
} from "./helpers.ts";

const PASSWORD = "{{SECRET_webrtc_user_password_01}}";
const ACCOUNT = "webrtcuser";

let t: TestApp;
let fakeWebrtc: FakeWebrtcWorkerClient;
let client: TestClient;

beforeAll(async () => {
  fakeWebrtc = new FakeWebrtcWorkerClient();
  t = await createTestApp(
    {},
    {},
    {},
    new FakeSiteWorkerClient(),
    new FakeTunnelWorkerClient(),
    fakeWebrtc,
  );
  await resetTestDatabase(t.pool);

  client = new TestClient(t.app, { ip: "10.50.0.2" });
  const registered = await client.post("/api/auth/register/open", {
    username: ACCOUNT,
    password: PASSWORD,
  });
  expect(registered.status).toBe(200);
  expect((await loginAs(client, ACCOUNT, PASSWORD)).status).toBe(200);
});

afterEach(() => {
  fakeWebrtc.failNext = null;
});

afterAll(async () => {
  await t.close();
});

async function issueAuditRows(): Promise<Array<Record<string, unknown>>> {
  const rows = await t.pool.query<{ meta: Record<string, unknown> }>(
    `SELECT meta FROM auth_events
      WHERE type = 'webrtc.credential.issue'
      ORDER BY created_at ASC`,
  );
  return rows.rows.map((row) => row.meta);
}

describe("我的 WebRTC：GET /api/webrtc/ice", () => {
  it("未登录 → 401，且不签发、不写审计", async () => {
    const anonymous = new TestClient(t.app, { ip: "10.50.0.9" });
    const res = await anonymous.get("/api/webrtc/ice");
    expect(res.status).toBe(401);
    expect(asRecord(res.body).code).toBe("E_UNAUTHENTICATED");
    expect(fakeWebrtc.issues.length).toBe(0);
    expect(await issueAuditRows()).toHaveLength(0);
  });

  it("登录成功：iceServers/ttl/quota 契约 + no-store + 只签自己", async () => {
    const res = await client.get("/api/webrtc/ice?account=someone-else&sub=evil&ttlSeconds=86400");
    expect(res.status).toBe(200);
    expect(res.headers.get("cache-control")).toBe("no-store");

    const body = asRecord(res.body);
    const servers = body.iceServers as Array<Record<string, unknown>>;
    expect(servers).toHaveLength(2);
    expect(servers[0]).toEqual({ urls: ["stun:webrtc.fde2e.com:3478"] });
    expect(servers[1]).toMatchObject({
      urls: [
        "turn:webrtc.fde2e.com:3479?transport=udp",
        "turn:webrtc.fde2e.com:3479?transport=tcp",
      ],
    });
    expect(String(servers[1]?.username)).toMatch(new RegExp(`:\\s*hive-${ACCOUNT}$`));
    expect(String(servers[1]?.credential)).toMatch(/^fake-turn-credential-/);

    expect(body.ttl).toBe(3600);
    expect(typeof body.expiresAt).toBe("string");
    expect(body.quota).toMatchObject({ used: 1, limit: 200, concurrentUsed: 1, concurrentLimit: 8 });

    // 客户端传入的 account/sub/ttlSeconds 被忽略：只签当前会话用户、worker 默认 TTL
    const last = fakeWebrtc.issues.at(-1);
    expect(last).toMatchObject({ account: ACCOUNT, sub: `hive-${ACCOUNT}`, via: "hive" });
    expect(last?.ttlSeconds).toBeUndefined();
  });

  it("审计 webrtc.credential.issue：只记事实/配额，无 credential/username/密码", async () => {
    const rows = await issueAuditRows();
    expect(rows).toHaveLength(1);
    const meta = rows[0] ?? {};
    expect(meta.sub).toBe(`hive-${ACCOUNT}`);
    expect(meta.ttlSeconds).toBe(3600);
    expect(typeof meta.expiresAt).toBe("string");
    expect(meta).not.toHaveProperty("credential");
    expect(meta).not.toHaveProperty("password");
    expect(meta).not.toHaveProperty("username");
    expect(JSON.stringify(meta)).not.toContain("fake-turn-credential");
  });

  it("日额度耗尽 → 429 E_TURN_DAILY_QUOTA + Retry-After 透传", async () => {
    fakeWebrtc.failNext = "daily_quota";
    const res = await client.get("/api/webrtc/ice");
    expect(res.status).toBe(429);
    expect(asRecord(res.body).code).toBe("E_TURN_DAILY_QUOTA");
    expect(res.headers.get("retry-after")).toBe("1234");
    expect(await issueAuditRows()).toHaveLength(1);
  });

  it("并发额度耗尽 → 429 E_TURN_CONCURRENT_QUOTA + Retry-After 透传", async () => {
    fakeWebrtc.failNext = "concurrent_quota";
    const res = await client.get("/api/webrtc/ice");
    expect(res.status).toBe(429);
    expect(asRecord(res.body).code).toBe("E_TURN_CONCURRENT_QUOTA");
    expect(res.headers.get("retry-after")).toBe("42");
  });

  it("账号封禁 → 403 E_TURN_BANNED", async () => {
    fakeWebrtc.failNext = "banned";
    const res = await client.get("/api/webrtc/ice");
    expect(res.status).toBe(403);
    expect(asRecord(res.body).code).toBe("E_TURN_BANNED");
  });

  it("worker 不可用 → 503 E_UNAVAILABLE + Retry-After（不透传 401）", async () => {
    fakeWebrtc.failNext = "unavailable";
    const res = await client.get("/api/webrtc/ice");
    expect(res.status).toBe(503);
    expect(asRecord(res.body).code).toBe("E_UNAVAILABLE");
    expect(res.headers.get("retry-after")).toBe("5");
    expect(await issueAuditRows()).toHaveLength(1);
  });

  it("SERVICE_SECRET 未配置 → 503 E_UNAVAILABLE", async () => {
    fakeWebrtc.failNext = "not_configured";
    const res = await client.get("/api/webrtc/ice");
    expect(res.status).toBe(503);
    expect(asRecord(res.body).code).toBe("E_UNAVAILABLE");
  });

  it("强改密门：必须改密前 403 E_PASSWORD_CHANGE_REQUIRED", async () => {
    const account = await t.pool.query<{ id: string }>(
      `SELECT id FROM "user" WHERE username = $1`,
      [ACCOUNT],
    );
    const userId = account.rows[0]?.id;
    expect(userId).toBeTruthy();
    await updateAccountFlags(t.pool, userId as string, { mustChangePassword: true });
    try {
      const res = await client.get("/api/webrtc/ice");
      expect(res.status).toBe(403);
      expect(asRecord(res.body).code).toBe("E_PASSWORD_CHANGE_REQUIRED");
    } finally {
      await updateAccountFlags(t.pool, userId as string, { mustChangePassword: false });
    }
  });
});
