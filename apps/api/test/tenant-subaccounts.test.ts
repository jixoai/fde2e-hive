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

const PASSWORD = "{{SECRET_kxq7m2aa}}";
const NEW_PASSWORD = "{{SECRET_9c8m4tvd}}";

let t: TestApp;
let fake: FakeSiteWorkerClient;
let adminClient: TestClient;
let mainClient: TestClient;
let mainId: string;

async function registerMain(client: TestClient, username: string): Promise<string> {
  const res = await client.post("/api/auth/register/open", { username, password: PASSWORD });
  expect(res.status).toBe(200);
  return String(asRecord(asRecord(res.body).account).id);
}

beforeAll(async () => {
  fake = new FakeSiteWorkerClient();
  t = await createTestApp({}, {}, {}, fake);
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "tenantadmin");
  adminClient = new TestClient(t.app, { ip: "10.20.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);

  mainClient = new TestClient(t.app, { ip: "10.20.0.2" });
  mainId = await registerMain(mainClient, "mainowner");
});

afterAll(async () => {
  await t.close();
});

describe("子账号（开通/权限/配额/列表）", () => {
  it("主账号给自己开子账号：kind=sub + parent + 一次性密码 + 审计；子账号登录须强改密", async () => {
    const created = await mainClient.post("/api/accounts/sub", {
      username: "childone",
      displayName: "子一号",
    });
    expect(created.status).toBe(200);
    const body = asRecord(created.body);
    expect(String(body.initialPassword).length).toBe(16);
    expect(body.generated).toBe(true);
    const account = asRecord(body.account);
    expect(account.kind).toBe("sub");
    expect(account.parentAccountId).toBe(mainId);
    expect(account.mustChangePassword).toBe(true);

    const audit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'account.sub.create' AND user_id = $1`,
      [String(account.id)],
    );
    expect(audit.rows[0]?.n).toBe(1);

    // 子账号登录：返回 mustChangePassword=true；业务接口被强改密门拦住
    const childClient = new TestClient(t.app, { ip: "10.20.0.9" });
    const login = await loginAs(childClient, "childone", String(body.initialPassword));
    expect(login.status).toBe(200);
    expect(asRecord(login.body).mustChangePassword).toBe(true);
    const blocked = await childClient.get("/api/accounts/sub");
    expect(blocked.status).toBe(403);
    expect(asRecord(blocked.body).code).toBe("E_PASSWORD_CHANGE_REQUIRED");

    // 改密后再试：子账号不能管理子账号
    const changed = await childClient.post("/api/auth/password", {
      oldPassword: String(body.initialPassword),
      newPassword: NEW_PASSWORD,
    });
    expect(changed.status).toBe(200);
    const forbidden = await childClient.get("/api/accounts/sub");
    expect(forbidden.status).toBe(403);
    expect(asRecord(forbidden.body).code).toBe("E_FORBIDDEN");
    const createByChild = await childClient.post("/api/accounts/sub", { username: "nestedone" });
    expect(createByChild.status).toBe(403);
  });

  it("admin 可为任意主账号开子账号；主账号列表只含自己的孩子；子账号带 parentUsername", async () => {
    const created = await adminClient.post("/api/accounts/sub", {
      username: "childadmin",
      parentAccountId: mainId,
    });
    expect(created.status).toBe(200);
    expect(asRecord(asRecord(created.body).account).parentAccountId).toBe(mainId);

    const list = await mainClient.get("/api/accounts/sub?page=1&pageSize=50");
    expect(list.status).toBe(200);
    const body = asRecord(list.body);
    expect(Number(body.limit)).toBe(5);
    const items = asArray(body.items);
    expect(items.map((item) => item.username).sort()).toEqual(["childadmin", "childone"]);
    expect(items.every((item) => item.parentUsername === "mainowner")).toBe(true);

    const all = await adminClient.get("/api/accounts/sub?page=1&pageSize=50");
    expect(all.status).toBe(200);
    expect(Number(asRecord(all.body).total)).toBe(2);
  });

  it("越权：非 admin 指定他人父账号 → 403；父不存在 → 400；撞名 → 409；非法用户名 → 400", async () => {
    const otherParent = await registerMain(new TestClient(t.app, { ip: "10.20.0.3" }), "otherparent");
    const forbidden = await mainClient.post("/api/accounts/sub", {
      username: "crossuser",
      parentAccountId: otherParent,
    });
    expect(forbidden.status).toBe(403);

    const missing = await adminClient.post("/api/accounts/sub", {
      username: "missingparent",
      parentAccountId: "00000000-0000-4000-8000-000000000000",
    });
    expect(missing.status).toBe(400);

    const duplicate = await mainClient.post("/api/accounts/sub", { username: "childone" });
    expect(duplicate.status).toBe(409);
    expect(asRecord(duplicate.body).code).toBe("E_USERNAME_TAKEN");

    const invalid = await mainClient.post("/api/accounts/sub", { username: "Bad Name" });
    expect(invalid.status).toBe(400);
    expect(asRecord(invalid.body).code).toBe("E_USERNAME_INVALID");
  });

  it("配额严格：达到 SUB_ACCOUNT_LIMIT 后拒绝（409 + limit）", async () => {
    const ownerClient = new TestClient(t.app, { ip: "10.20.0.4" });
    await registerMain(ownerClient, "limitowner");
    for (let index = 1; index <= 5; index += 1) {
      const created = await ownerClient.post("/api/accounts/sub", {
        username: `limitkid${index}`,
      });
      expect(created.status).toBe(200);
    }
    const rejected = await ownerClient.post("/api/accounts/sub", { username: "limitkid6" });
    expect(rejected.status).toBe(409);
    expect(asRecord(rejected.body).code).toBe("E_SUB_ACCOUNT_LIMIT");
    expect(asRecord(rejected.body).limit).toBe(5);
    const count = await t.pool.query<{ n: string }>(
      `SELECT count(*)::text AS n FROM "user" WHERE kind = 'sub' AND "parentAccountId" = (
         SELECT id FROM "user" WHERE username = 'limitowner')`,
    );
    expect(count.rows[0]?.n).toBe("5");
  });
});

describe("能力继承与整套分配（can 语义）", () => {
  let childId: string;

  beforeAll(async () => {
    const child = await t.pool.query<{ id: string }>(
      `SELECT id FROM "user" WHERE username = 'childone'`,
    );
    childId = String(child.rows[0]?.id);
  });

  it("父账号能力被子账号继承（/me 标注 inheritedFromParent）", async () => {
    const grant = await adminClient.post(`/api/admin/accounts/${mainId}/capabilities`, {
      capability: "chat.basic",
    });
    expect(grant.status).toBe(200);

    const childClient = new TestClient(t.app, { ip: "10.20.0.9" });
    expect((await loginAs(childClient, "childone", NEW_PASSWORD)).status).toBe(200);
    const me = asRecord((await childClient.get("/api/auth/me")).body);
    const inherited = asArray(me.capabilities).find((item) => item.capability === "chat.basic");
    expect(inherited).toBeTruthy();
    expect(inherited?.inheritedFromParent).toBe(true);
    expect(inherited?.inheritedFromUserId).toBe(mainId);
  });

  it("子账号自身同名能力覆盖继承", async () => {
    const grant = await adminClient.post(`/api/admin/accounts/${childId}/capabilities`, {
      capability: "chat.basic",
    });
    expect(grant.status).toBe(200);
    const childClient = new TestClient(t.app, { ip: "10.20.0.10" });
    expect((await loginAs(childClient, "childone", NEW_PASSWORD)).status).toBe(200);
    const me = asRecord((await childClient.get("/api/auth/me")).body);
    const own = asArray(me.capabilities).find((item) => item.capability === "chat.basic");
    expect(own?.inheritedFromParent).toBe(false);
  });

  it("GET 管理能力返回 items/effective；PUT 整套替换幂等且 diff 审计", async () => {
    const before = await adminClient.get(`/api/admin/accounts/${childId}/capabilities`);
    expect(before.status).toBe(200);
    const beforeBody = asRecord(before.body);
    expect(Array.isArray(beforeBody.items)).toBe(true);
    expect(Array.isArray(beforeBody.effective)).toBe(true);
    expect(beforeBody.inheritedFromParent).toBe(true);

    const put = await adminClient.put(`/api/admin/accounts/${childId}/capabilities`, {
      grants: [{ capability: "studio.a" }, { capability: "studio.b" }],
    });
    expect(put.status).toBe(200);
    const putBody = asRecord(put.body);
    expect(asArray(putBody.items).map((item) => item.capability).sort()).toEqual([
      "studio.a",
      "studio.b",
    ]);
    // 继承能力仍在 effective 中（父 chat.basic），own 不再有 chat.basic
    const effectiveNames = asArray(putBody.effective).map((item) => item.capability).sort();
    expect(effectiveNames).toEqual(["chat.basic", "studio.a", "studio.b"]);

    const eventsBefore = await t.pool.query<{ n: string }>(
      `SELECT count(*)::text AS n FROM auth_events WHERE type IN ('capability.grant','capability.revoke')`,
    );
    const repeat = await adminClient.put(`/api/admin/accounts/${childId}/capabilities`, {
      grants: [{ capability: "studio.a" }, { capability: "studio.b" }],
    });
    expect(repeat.status).toBe(200);
    const eventsAfter = await t.pool.query<{ n: string }>(
      `SELECT count(*)::text AS n FROM auth_events WHERE type IN ('capability.grant','capability.revoke')`,
    );
    expect(eventsAfter.rows[0]?.n).toBe(eventsBefore.rows[0]?.n);
  });

  it("PUT 重复能力 → 400；非 admin → 403", async () => {
    const duplicate = await adminClient.put(`/api/admin/accounts/${childId}/capabilities`, {
      grants: [{ capability: "a" }, { capability: "a" }],
    });
    expect(duplicate.status).toBe(400);
    const forbidden = await mainClient.put(`/api/admin/accounts/${childId}/capabilities`, {
      grants: [],
    });
    expect(forbidden.status).toBe(403);
  });
});
