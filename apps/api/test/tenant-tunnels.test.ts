import { afterAll, beforeAll, describe, expect, it } from "vitest";
import {
  asArray,
  asRecord,
  createAdminAccount,
  createTestApp,
  FakeSiteWorkerClient,
  FakeTunnelWorkerClient,
  loginAs,
  resetTestDatabase,
  TestClient,
  type TestApp,
} from "./helpers.ts";

const PASSWORD = "{{SECRET_tunnel_user_password_01}}";

let t: TestApp;
let fakeTunnel: FakeTunnelWorkerClient;
let adminClient: TestClient;
let mainClient: TestClient;
let otherClient: TestClient;

beforeAll(async () => {
  fakeTunnel = new FakeTunnelWorkerClient();
  const fakeSite = new FakeSiteWorkerClient();
  t = await createTestApp({}, {}, {}, fakeSite, fakeTunnel);
  await resetTestDatabase(t.pool);

  const admin = await createAdminAccount(t, "tunneladmin");
  adminClient = new TestClient(t.app, { ip: "10.40.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);

  mainClient = new TestClient(t.app, { ip: "10.40.0.2" });
  expect(
    (await mainClient.post("/api/auth/register/open", { username: "tunneluser", password: PASSWORD }))
      .status,
  ).toBe(200);

  otherClient = new TestClient(t.app, { ip: "10.40.0.3" });
  expect(
    (await otherClient.post("/api/auth/register/open", { username: "tunnelother", password: PASSWORD }))
      .status,
  ).toBe(200);
});

afterAll(async () => {
  await t.close();
});

function createBody(overrides: Record<string, unknown> = {}) {
  return { serviceSlug: "app", targetHost: "127.0.0.1", targetPort: 8788, ...overrides };
}

describe("隧道 API（options/create/list/revoke）", () => {
  it("options 单一信源", async () => {
    const res = await mainClient.get("/api/tunnels/options");
    expect(res.status).toBe(200);
    const body = asRecord(res.body);
    expect(body.siteDomain).toBe("site.fde2e.com");
    expect(asArray(body.serviceSlugs as unknown[])).toContain("app");
    expect(body.frps).toMatchObject({ serverAddr: "tunnel.fde2e.com", serverPort: 13790, tls: true });
    expect(body.defaultTarget).toMatchObject({ host: "127.0.0.1", port: 8788 });
    expect(body.maxActiveChannels).toBe(5);
    expect(body.username).toBe("tunneluser");
    expect(body.example).toBe("app-tunneluser.site.fde2e.com");
  });

  it("创建成功：一次性 token + frpcToml + 审计；列表不回显 token", async () => {
    const res = await mainClient.post("/api/tunnels", createBody());
    expect(res.status).toBe(201);
    const body = asRecord(res.body);
    const channel = asRecord(body.channel);
    expect(channel.fqdn).toBe("app-tunneluser.site.fde2e.com");
    expect(channel.status).toBe("active");
    expect(channel.frpc).toMatchObject({
      serverAddr: "tunnel.fde2e.com",
      serverPort: 13790,
      tls: true,
      customDomain: "app-tunneluser.site.fde2e.com",
      subdomain: "app-tunneluser",
    });
    const token = body.token as string;
    expect(token).toMatch(/^tok_/);
    const toml = body.frpcToml as string;
    expect(toml).toContain(`metadatas.channelToken = "${token}"`);
    expect(toml).toContain('subdomain = "app-tunneluser"');
    expect(toml).toContain(`metadatas.channelId = "${String(channel.id)}"`);
    expect(fakeTunnel.creates.at(-1)).toMatchObject({
      userId: channel.userId,
      username: "tunneluser",
      slug: "app",
      targetHost: "127.0.0.1",
      targetPort: 8788,
      actorId: channel.userId,
    });

    const audit = await t.pool.query<{ n: number }>(
      `SELECT count(*)::int AS n FROM auth_events
       WHERE type = 'tunnel.channel.create' AND meta->>'fqdn' = $1`,
      ["app-tunneluser.site.fde2e.com"],
    );
    expect(audit.rows[0]?.n).toBe(1);

    const list = await mainClient.get("/api/tunnels?page=1&pageSize=20");
    expect(list.status).toBe(200);
    const items = asArray(asRecord(list.body).items);
    expect(items.length).toBe(1);
    expect(items[0]).not.toHaveProperty("token");
    expect(items[0]).not.toHaveProperty("frpcToml");
  });

  it("权限：普通账号只看自己的；admin all=true 看全库；userId 过滤仅 admin", async () => {
    const other = await otherClient.post("/api/tunnels", createBody({ serviceSlug: "web" }));
    expect(other.status).toBe(201);

    const own = await mainClient.get("/api/tunnels");
    expect(own.status).toBe(200);
    expect(asArray(asRecord(own.body).items).every((item) => asRecord(item).userId !== undefined)).toBe(true);
    expect(asArray(asRecord(own.body).items).length).toBe(1);

    const forbidden = await mainClient.get("/api/tunnels?userId=someoneelse");
    expect(forbidden.status).toBe(403);

    const all = await adminClient.get("/api/tunnels?all=true");
    expect(all.status).toBe(200);
    expect(asArray(asRecord(all.body).items).length).toBe(2);

    const otherMe = asRecord((await otherClient.get("/api/auth/me")).body);
    const otherId = String(asRecord(otherMe.account).id);
    const filtered = await adminClient.get(`/api/tunnels?all=true&userId=${otherId}`);
    expect(filtered.status).toBe(200);
    expect(asArray(asRecord(filtered.body).items).length).toBe(1);
  });

  it("吊销：owner 成功 + 审计；非 owner 403；admin 可吊销他人", async () => {
    const list = await mainClient.get("/api/tunnels");
    const channel = asRecord(asArray(asRecord(list.body).items)[0]);
    const id = String(channel.id);

    const forbidden = await otherClient.delete(`/api/tunnels/${id}`);
    expect(forbidden.status).toBe(403);
    expect(fakeTunnel.revokes).not.toContain(id);

    const revoked = await mainClient.delete(`/api/tunnels/${id}`);
    expect(revoked.status).toBe(200);
    expect(asRecord(revoked.body).revoked).toBe(true);
    expect(asRecord(asRecord(revoked.body).channel).status).toBe("revoked");
    expect(fakeTunnel.revokes).toContain(id);
    const audit = await t.pool.query<{ n: number }>(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'tunnel.channel.revoke' AND meta->>'channelId' = $1`,
      [id],
    );
    expect(audit.rows[0]?.n).toBe(1);

    const otherList = await otherClient.get("/api/tunnels");
    const otherChannel = asRecord(asArray(asRecord(otherList.body).items)[0]);
    const adminRevoke = await adminClient.delete(`/api/tunnels/${String(otherChannel.id)}`);
    expect(adminRevoke.status).toBe(200);
    expect(fakeTunnel.revokes).toContain(String(otherChannel.id));
  });

  it("配额/冲突/不可达/未配置 → 正确错误码", async () => {
    fakeTunnel.failNextCreate = "quota";
    const quota = await otherClient.post("/api/tunnels", createBody({ serviceSlug: "docs" }));
    expect(quota.status).toBe(409);
    expect(asRecord(quota.body)).toMatchObject({
      code: "E_TUNNEL_QUOTA",
      quota: "active",
      limit: 5,
      used: 5,
    });

    fakeTunnel.failNextCreate = "conflict";
    const conflict = await otherClient.post("/api/tunnels", createBody({ serviceSlug: "blog" }));
    expect(conflict.status).toBe(409);
    expect(asRecord(conflict.body).code).toBe("E_TUNNEL_CONFLICT");

    fakeTunnel.failNextCreate = "unavailable";
    const unavailable = await otherClient.post("/api/tunnels", createBody({ serviceSlug: "shop" }));
    expect(unavailable.status).toBe(503);
    expect(asRecord(unavailable.body).code).toBe("E_UNAVAILABLE");

    fakeTunnel.failNextCreate = "not_configured";
    const notConfigured = await otherClient.post("/api/tunnels", createBody({ serviceSlug: "status" }));
    expect(notConfigured.status).toBe(503);
    expect(asRecord(notConfigured.body).code).toBe("E_UNAVAILABLE");
  });

  it("参数校验：非法 slug/host/port → 400；未登录 401", async () => {
    expect((await mainClient.post("/api/tunnels", createBody({ serviceSlug: "unknown" }))).status).toBe(400);
    expect((await mainClient.post("/api/tunnels", createBody({ targetHost: "http://x" }))).status).toBe(400);
    expect((await mainClient.post("/api/tunnels", createBody({ targetPort: 0 }))).status).toBe(400);
    const anon = new TestClient(t.app, { ip: "10.40.1.1" });
    expect((await anon.get("/api/tunnels")).status).toBe(401);
    expect((await anon.post("/api/tunnels", createBody())).status).toBe(401);
  });
});
