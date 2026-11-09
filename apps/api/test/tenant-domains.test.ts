import { afterAll, beforeAll, describe, expect, it } from "vitest";
import {
  asArray,
  asRecord,
  createAdminAccount,
  createTestApp,
  FakeSiteWorkerClient,
  loginAs,
  resetTestDatabase,
  TestClient,
  type TestApp,
} from "./helpers.ts";

const PASSWORD = "{{SECRET_f2m8q1zt}}";

let t: TestApp;
let fake: FakeSiteWorkerClient;
let adminClient: TestClient;
let mainClient: TestClient;
let otherClient: TestClient;

beforeAll(async () => {
  fake = new FakeSiteWorkerClient();
  t = await createTestApp({ domainCooldownDays: 30 }, {}, {}, fake);
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "domainadmin");
  adminClient = new TestClient(t.app, { ip: "10.30.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);

  mainClient = new TestClient(t.app, { ip: "10.30.0.2" });
  expect(
    (await mainClient.post("/api/auth/register/open", { username: "domainowner", password: PASSWORD }))
      .status,
  ).toBe(200);

  otherClient = new TestClient(t.app, { ip: "10.30.0.3" });
  expect(
    (await otherClient.post("/api/auth/register/open", { username: "otheruser", password: PASSWORD }))
      .status,
  ).toBe(200);
});

afterAll(async () => {
  await t.close();
});

async function apply(client: TestClient, body: Record<string, unknown>) {
  return client.post("/api/domains", body);
}

describe("域名申请（规则/唯一/审计）", () => {
  it("options 单一信源", async () => {
    const res = await mainClient.get("/api/domains/options");
    expect(res.status).toBe(200);
    const body = asRecord(res.body);
    expect(body.siteDomain).toBe("site.fde2e.com");
    expect(asArray(body.serviceSlugs as unknown[]).length).toBeGreaterThan(0);
    expect(body.cooldownDays).toBe(30);
    expect(body.username).toBe("domainowner");
    expect(body.example).toBe("app-domainowner.site.fde2e.com");
  });

  it("申请成功：active 落库 + 网关 upsert + domain.apply 审计", async () => {
    const res = await apply(mainClient, {
      serviceSlug: "app",
      targetKind: "upstream",
      target: "http://127.0.0.1:8080",
    });
    expect(res.status).toBe(200);
    const domain = asRecord(asRecord(res.body).domain);
    expect(domain.fqdn).toBe("app-domainowner.site.fde2e.com");
    expect(domain.url).toBe("https://app-domainowner.site.fde2e.com");
    expect(domain.status).toBe("active");
    expect(fake.upserts.at(-1)?.host).toBe("app-domainowner.site.fde2e.com");

    const row = await t.pool.query(
      `SELECT status, target_kind AS "targetKind", target FROM user_domains WHERE fqdn = $1`,
      ["app-domainowner.site.fde2e.com"],
    );
    expect(row.rows[0]).toMatchObject({
      status: "active",
      targetKind: "upstream",
      target: "http://127.0.0.1:8080",
    });
    const audit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'domain.apply' AND meta->>'fqdn' = $1`,
      ["app-domainowner.site.fde2e.com"],
    );
    expect(audit.rows[0]?.n).toBe(1);
  });

  it("重复申请 → 409 E_DOMAIN_CONFLICT + domain.reject 审计", async () => {
    const res = await apply(mainClient, {
      serviceSlug: "app",
      targetKind: "upstream",
      target: "http://127.0.0.1:8080",
    });
    expect(res.status).toBe(409);
    expect(asRecord(res.body).code).toBe("E_DOMAIN_CONFLICT");
    const audit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'domain.reject' AND meta->>'reason' = 'already_active'`,
    );
    expect(Number(audit.rows[0]?.n)).toBeGreaterThanOrEqual(1);
  });

  it("服务不在白名单 / 非法目标 → 400，且不落库、有 domain.reject", async () => {
    const badSlug = await apply(mainClient, {
      serviceSlug: "unknown",
      targetKind: "upstream",
      target: "http://127.0.0.1:8080",
    });
    expect(badSlug.status).toBe(400);
    const badTarget = await apply(mainClient, {
      serviceSlug: "web",
      targetKind: "upstream",
      target: "file:///etc/passwd",
    });
    expect(badTarget.status).toBe(400);
    const userinfo = await apply(mainClient, {
      serviceSlug: "web",
      targetKind: "channel",
      target: "http://user:pass@127.0.0.1:8080",
    });
    expect(userinfo.status).toBe(400);
    const count = await t.pool.query<{ n: string }>(
      `SELECT count(*)::text AS n FROM user_domains WHERE fqdn LIKE '%-domainowner.site.fde2e.com'`,
    );
    expect(count.rows[0]?.n).toBe("1");
    const rejects = await t.pool.query<{ n: string }>(
      `SELECT count(*)::text AS n FROM auth_events WHERE type = 'domain.reject'`,
    );
    expect(Number(rejects.rows[0]?.n)).toBeGreaterThanOrEqual(3);
  });

  it("未登录 → 401", async () => {
    const anon = new TestClient(t.app, { ip: "10.30.1.1" });
    const res = await anon.get("/api/domains");
    expect(res.status).toBe(401);
  });
});

describe("域名列表与释放（权限/冷却/sync 失败补偿）", () => {
  it("列表：普通账号只看自己的，admin all=true 看全库", async () => {
    const own = await mainClient.get("/api/domains?page=1&pageSize=20");
    expect(own.status).toBe(200);
    expect(asArray(asRecord(own.body).items).map((item) => item.fqdn)).toContain(
      "app-domainowner.site.fde2e.com",
    );
    const forcedOther = await mainClient.get("/api/domains?userId=someoneelse");
    expect(forcedOther.status).toBe(403);
    const all = await adminClient.get("/api/domains?all=true&page=1&pageSize=20");
    expect(all.status).toBe(200);
    expect(asArray(asRecord(all.body).items).length).toBeGreaterThanOrEqual(1);
    const active = await adminClient.get("/api/domains?all=true&status=active");
    expect(
      asArray(asRecord(active.body).items).every((item) => item.status === "active"),
    ).toBe(true);
  });

  it("释放：owner 成功（网关吊销 + domain.release 审计）；非 owner 403；重复释放 409", async () => {
    const list = await mainClient.get("/api/domains");
    const domainId = String(asArray(asRecord(list.body).items)[0]?.id);

    const forbidden = await otherClient.post(`/api/domains/${domainId}/release`);
    expect(forbidden.status).toBe(403);

    const released = await mainClient.post(`/api/domains/${domainId}/release`);
    expect(released.status).toBe(200);
    expect(asRecord(asRecord(released.body).domain).status).toBe("released");
    expect(fake.revokes).toContain("app-domainowner.site.fde2e.com");
    const audit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'domain.release' AND meta->>'domainId' = $1`,
      [domainId],
    );
    expect(audit.rows[0]?.n).toBe(1);

    const again = await mainClient.post(`/api/domains/${domainId}/release`);
    expect(again.status).toBe(409);
  });

  it("冷却期：释放后立即重申请 → 409 E_DOMAIN_COOLDOWN（含 availableAt）；过期后可申请", async () => {
    const cooling = await apply(mainClient, {
      serviceSlug: "app",
      targetKind: "upstream",
      target: "http://127.0.0.1:9090",
    });
    expect(cooling.status).toBe(409);
    expect(asRecord(cooling.body).code).toBe("E_DOMAIN_COOLDOWN");
    expect(typeof asRecord(cooling.body).availableAt).toBe("string");

    // 把释放时间回拨 31 天（模拟冷却期满）
    await t.pool.query(
      `UPDATE user_domains SET released_at = now() - interval '31 days' WHERE fqdn = $1 AND status = 'released'`,
      ["app-domainowner.site.fde2e.com"],
    );
    const reapply = await apply(mainClient, {
      serviceSlug: "app",
      targetKind: "upstream",
      target: "http://127.0.0.1:9090",
    });
    expect(reapply.status).toBe(200);
    expect(asRecord(asRecord(reapply.body).domain).status).toBe("active");
  });

  it("网关申请失败 → 503 且域名行被撤销（fail-closed）", async () => {
    fake.failNextUpsert = "unavailable";
    const res = await apply(mainClient, {
      serviceSlug: "web",
      targetKind: "upstream",
      target: "http://127.0.0.1:8080",
    });
    expect(res.status).toBe(503);
    expect(asRecord(res.body).code).toBe("E_UNAVAILABLE");
    const row = await t.pool.query(`SELECT id FROM user_domains WHERE fqdn = $1`, [
      "web-domainowner.site.fde2e.com",
    ]);
    expect(row.rowCount).toBe(0);
  });

  it("网关路由冲突 → 409，域名行被撤销", async () => {
    fake.failNextUpsert = "conflict";
    const res = await apply(mainClient, {
      serviceSlug: "docs",
      targetKind: "upstream",
      target: "http://127.0.0.1:8080",
    });
    expect(res.status).toBe(409);
    expect(asRecord(res.body).code).toBe("E_DOMAIN_CONFLICT");
    const row = await t.pool.query(`SELECT id FROM user_domains WHERE fqdn = $1`, [
      "docs-domainowner.site.fde2e.com",
    ]);
    expect(row.rowCount).toBe(0);
  });

  it("释放时网关吊销失败 → 503 且域名保持 active", async () => {
    const created = await apply(mainClient, {
      serviceSlug: "chat",
      targetKind: "channel",
      target: "http://127.0.0.1:7070",
    });
    expect(created.status).toBe(200);
    const domainId = String(asRecord(asRecord(created.body).domain).id);
    fake.failNextRevoke = true;
    const release = await mainClient.post(`/api/domains/${domainId}/release`);
    expect(release.status).toBe(503);
    const row = await t.pool.query<{ status: string }>(
      `SELECT status FROM user_domains WHERE id = $1`,
      [domainId],
    );
    expect(row.rows[0]?.status).toBe("active");
  });
});

describe("服务互联未配置", () => {
  it("SERVICE_SECRET 缺失 → 申请 503（不静默降级）", async () => {
    const noSecret = await createTestApp({ serviceSecret: null });
    try {
      const client = new TestClient(noSecret.app, { ip: "10.30.2.1" });
      expect(
        (await client.post("/api/auth/register/open", { username: "nosecret", password: PASSWORD }))
          .status,
      ).toBe(200);
      const res = await client.post("/api/domains", {
        serviceSlug: "app",
        targetKind: "upstream",
        target: "http://127.0.0.1:8080",
      });
      expect(res.status).toBe(503);
      expect(asRecord(res.body).message).toContain("SERVICE_SECRET");
    } finally {
      await noSecret.close();
    }
  });
});
