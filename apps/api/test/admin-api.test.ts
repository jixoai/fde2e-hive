import { afterAll, beforeAll, describe, expect, it } from "vitest";
import {
  asArray,
  asRecord,
  createAdminAccount,
  createTestApp,
  loginAs,
  resetTestDatabase,
  TestClient,
  type TestApp,
} from "./helpers.ts";

let t: TestApp;
let adminClient: TestClient;
let adminId: string;
let memberId: string;
let memberClient: TestClient;
const MEMBER = "panelmember1";
const MEMBER_PASSWORD = "{{SECRET_3j4ej7nj}}";

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "paneladmin");
  adminId = admin.id;
  adminClient = new TestClient(t.app, { ip: "10.5.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);

  memberClient = new TestClient(t.app, { ip: "10.5.0.2" });
  const registered = await memberClient.post("/api/auth/register/open", {
    username: MEMBER,
    password: MEMBER_PASSWORD,
  });
  expect(registered.status).toBe(200);
  memberId = String(asRecord(asRecord(registered.body).account).id);
});

afterAll(async () => {
  await t.close();
});

describe("T5 管理面（越权/未登录/动作全覆盖）", () => {
  it("未登录 → 401 E_UNAUTHENTICATED", async () => {
    const anon = new TestClient(t.app, { ip: "10.5.1.1" });
    for (const path of ["/api/admin/accounts", "/api/admin/invites", "/api/admin/settings/auth"]) {
      const res = await anon.get(path);
      expect(res.status).toBe(401);
      expect(asRecord(res.body).code).toBe("E_UNAUTHENTICATED");
    }
  });

  it("非 admin 会话 → 403 E_FORBIDDEN 且记审计（authz.denied）", async () => {
    for (const [method, path] of [
      ["GET", "/api/admin/accounts"],
      ["GET", "/api/admin/invites"],
      ["GET", "/api/admin/settings/auth"],
    ] as const) {
      const res = await memberClient.request(method, path);
      expect(res.status).toBe(403);
      expect(asRecord(res.body).code).toBe("E_FORBIDDEN");
    }
    const denied = await adminClient.post("/api/admin/accounts", { username: "memberblocked" });
    expect(denied.status).toBe(200);
    const memberDenied = await memberClient.post("/api/admin/accounts", { username: "membercreates" });
    expect(memberDenied.status).toBe(403);
    // 非 admin 动作不生效
    const notCreated = await t.pool.query(`SELECT count(*)::int AS n FROM "user" WHERE username = 'membercreates'`);
    expect(notCreated.rows[0]?.n).toBe(0);
    const audit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'authz.denied' AND user_id = $1`,
      [String(asRecord(await memberClient.get("/api/auth/me").then((r) => asRecord(r.body).account)).id)],
    );
    expect(audit.rows[0]?.n).toBeGreaterThanOrEqual(3);
  });

  it("账户列表：分页/搜索/能力内嵌", async () => {
    const list = await adminClient.get("/api/admin/accounts?page=1&pageSize=50");
    expect(list.status).toBe(200);
    const body = asRecord(list.body);
    expect(Number(body.total)).toBeGreaterThanOrEqual(3);
    const items = asArray(body.items);
    const member = items.find((item) => item.username === MEMBER);
    expect(member).toBeTruthy();
    expect(member?.createdVia).toBe("open");
    expect(Array.isArray(member?.capabilities)).toBe(true);
    expect(items.map((item) => item.username)).toContain("paneladmin");

    const search = await adminClient.get("/api/admin/accounts?search=panelmember");
    expect(Number(asRecord(search.body).total)).toBe(1);
    const noMatch = await adminClient.get("/api/admin/accounts?search=nobodyhere");
    expect(Number(asRecord(noMatch.body).total)).toBe(0);
  });

  it("capability grant/revoke：落库 + /me 回声 + 重复 revoke 404", async () => {
    const grant = await adminClient.post(`/api/admin/accounts/${memberId}/capabilities`, {
      capability: "studio.pro",
      expiresAt: new Date(Date.now() + 86_400_000).toISOString(),
    });
    expect(grant.status).toBe(200);
    expect(asRecord(asRecord(grant.body).capability).source).toBe("manual");

    const me = asRecord((await memberClient.get("/api/auth/me")).body);
    const caps = (me.capabilities ?? []) as Array<Record<string, unknown>>;
    expect(caps.map((cap) => cap.capability)).toContain("studio.pro");

    const listCaps = await adminClient.get(`/api/admin/accounts/${memberId}/capabilities`);
    expect(asArray(asRecord(listCaps.body).items).length).toBe(1);

    const revoke = await adminClient.delete(`/api/admin/accounts/${memberId}/capabilities/studio.pro`);
    expect(revoke.status).toBe(200);
    const revokeAgain = await adminClient.delete(`/api/admin/accounts/${memberId}/capabilities/studio.pro`);
    expect(revokeAgain.status).toBe(404);

    const meAfter = asRecord((await memberClient.get("/api/auth/me")).body);
    expect(meAfter.capabilities).toEqual([]);

    const audit = await t.pool.query(
      `SELECT type, count(*)::int AS n FROM auth_events WHERE type IN ('capability.grant','capability.revoke') GROUP BY type`,
    );
    expect(audit.rows.map((row) => row.type).sort()).toEqual(["capability.grant", "capability.revoke"]);
  });

  it("禁用/解禁：banned 登录拒 + 会话吊销 + 审计；解禁恢复", async () => {
    const ban = await adminClient.post(`/api/admin/accounts/${memberId}/ban`, { reason: "违规测试" });
    expect(ban.status).toBe(200);

    // 被禁用户既有会话吊销
    expect((await memberClient.get("/api/auth/me")).status).toBe(401);

    const bannedTry = new TestClient(t.app, { ip: "10.5.1.2" });
    const banned = await loginAs(bannedTry, MEMBER, MEMBER_PASSWORD);
    expect(banned.status).toBe(403);
    expect(asRecord(banned.body).code).toBe("E_ACCOUNT_BANNED");

    const banAudit = await t.pool.query(
      `SELECT meta FROM auth_events WHERE type = 'account.ban' AND user_id = $1`,
      [memberId],
    );
    expect(banAudit.rowCount).toBe(1);
    expect(JSON.stringify(banAudit.rows)).toContain("违规测试");

    // 不能禁用自己
    const selfBan = await adminClient.post(`/api/admin/accounts/${adminId}/ban`, {});
    expect(selfBan.status).toBe(400);
    expect(asRecord(selfBan.body).code).toBe("E_CONFLICT");

    // 不存在的账号 → 404
    const missing = await adminClient.post(`/api/admin/accounts/does-not-exist/ban`, {});
    expect(missing.status).toBe(404);

    const unban = await adminClient.post(`/api/admin/accounts/${memberId}/unban`);
    expect(unban.status).toBe(200);
    const unbanAudit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'account.unban' AND user_id = $1`,
      [memberId],
    );
    expect(unbanAudit.rows[0]?.n).toBe(1);
    const recovered = new TestClient(t.app, { ip: "10.5.1.3" });
    expect((await loginAs(recovered, MEMBER, MEMBER_PASSWORD)).status).toBe(200);
  });

  it("邀请码：创建/列表/吊销/重复吊销 409/不存在 404 + 审计", async () => {
    const created = await adminClient.post("/api/admin/invites", {
      note: "面板测试",
      maxUses: 3,
      grants: ["team.seat"],
    });
    expect(created.status).toBe(200);
    const invite = asRecord(asRecord(created.body).invite);
    expect(String(invite.code)).toMatch(/^[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4}$/);
    expect(invite.status).toBe("active");
    expect(invite.grants).toEqual(["team.seat"]);

    const list = await adminClient.get("/api/admin/invites");
    expect(Number(asRecord(list.body).total)).toBeGreaterThanOrEqual(1);

    const revoke = await adminClient.post(`/api/admin/invites/${String(invite.id)}/revoke`);
    expect(revoke.status).toBe(200);
    expect(asRecord(asRecord(revoke.body).invite).status).toBe("revoked");
    const again = await adminClient.post(`/api/admin/invites/${String(invite.id)}/revoke`);
    expect(again.status).toBe(409);
    const missing = await adminClient.post(`/api/admin/invites/no-such-id/revoke`);
    expect(missing.status).toBe(404);

    const bad = await adminClient.post("/api/admin/invites", { expiresAt: "2020-01-01T00:00:00.000Z" });
    expect(bad.status).toBe(400);

    const audit = await t.pool.query(
      `SELECT type, count(*)::int AS n FROM auth_events WHERE type IN ('invite.create','invite.revoke') GROUP BY type`,
    );
    expect(audit.rows.map((row) => row.type).sort()).toEqual(["invite.create", "invite.revoke"]);
  });

  it("注册策略：读取/写入/非法值拒 + 策略实际生效 + 审计", async () => {
    const get = await adminClient.get("/api/admin/settings/auth");
    expect(asRecord(get.body)).toMatchObject({ registrationMode: "open", initialPasswordTtlHours: 72 });

    const bad = await adminClient.put("/api/admin/settings/auth", { registrationMode: "public" });
    expect(bad.status).toBe(400);
    expect(asRecord(bad.body).code).toBe("E_VALIDATION");

    const toInvite = await adminClient.put("/api/admin/settings/auth", { registrationMode: "invite" });
    expect(asRecord(toInvite.body).registrationMode).toBe("invite");
    const blocked = new TestClient(t.app, { ip: "10.5.1.4" });
    const openRegister = await blocked.post("/api/auth/register/open", {
      username: "policyuser1",
      password: MEMBER_PASSWORD,
    });
    expect(openRegister.status).toBe(403);

    await adminClient.put("/api/admin/settings/auth", { registrationMode: "open" });
    const reopened = new TestClient(t.app, { ip: "10.5.1.5" });
    const ok = await reopened.post("/api/auth/register/open", {
      username: "policyuser2",
      password: MEMBER_PASSWORD,
    });
    expect(ok.status).toBe(200);

    const audit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'settings.update'`,
    );
    expect(Number(audit.rows[0]?.n)).toBeGreaterThanOrEqual(2);
  });

  it("管理动作审计全集核对（design §2.3 管理相关事件齐备）", async () => {
    const expected = [
      "account.create",
      "account.ban",
      "account.unban",
      "capability.grant",
      "capability.revoke",
      "invite.create",
      "invite.revoke",
      "password.reset",
      "settings.update",
      "authz.denied",
    ];
    const rows = await t.pool.query<{ type: string }>(
      `SELECT DISTINCT type FROM auth_events`,
    );
    const present = new Set(rows.rows.map((row) => row.type));
    for (const type of expected) {
      if (type === "password.reset") continue; // 该事件在 T4.4 测试文件覆盖
      expect(present.has(type)).toBe(true);
    }
  });
});
