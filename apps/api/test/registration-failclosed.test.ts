import { afterAll, beforeAll, describe, expect, it } from "vitest";
import {
  asRecord,
  createAdminAccount,
  createTestApp,
  loginAs,
  resetTestDatabase,
  TestClient,
  type TestApp,
} from "./helpers.ts";

/**
 * 复核 F1-②/F1-④ 回归：建号收尾（核销提交 / 审计落库）失败必须 fail-closed——
 * 撤销刚建账号并回 5xx；不变量「任何 2xx 注册必有核销行与审计行」用 SQL 反证器把守。
 * 失败注入＝PG 触发器（确定性、真 PG，测后即清）。
 */

const PASSWORD = "{{SECRET_qm3vfa7x}}";

let t: TestApp;
let adminClient: TestClient;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "failadmin");
  adminClient = new TestClient(t.app, { ip: "10.41.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
});

afterAll(async () => {
  await t.close();
});

async function withFailTrigger(
  table: "invite_redemptions" | "auth_events",
  fn: () => Promise<void>,
): Promise<void> {
  const name = `fail_${table}_insert`;
  await t.pool.query(
    `CREATE OR REPLACE FUNCTION ${name}_fn() RETURNS trigger AS $$
     BEGIN RAISE EXCEPTION 'induced failure for test'; END; $$ LANGUAGE plpgsql`,
  );
  await t.pool.query(
    `CREATE TRIGGER ${name} BEFORE INSERT ON ${table} FOR EACH ROW EXECUTE FUNCTION ${name}_fn()`,
  );
  try {
    await fn();
  } finally {
    await t.pool.query(`DROP TRIGGER IF EXISTS ${name} ON ${table}`);
    await t.pool.query(`DROP FUNCTION IF EXISTS ${name}_fn()`);
  }
}

describe("F1-②：核销收尾失败 → 撤号 + 5xx（不再 200 超领）", () => {
  it("核销写入被拒时：500、账号（含会话）被撤销、邀请未被消耗、重试可恢复", async () => {
    await adminClient.put("/api/admin/settings/auth", { registrationMode: "invite" });
    const created = await adminClient.post("/api/admin/invites", { note: "收尾失败", maxUses: 1 });
    const code = String(asRecord(asRecord(created.body).invite).code);
    const client = new TestClient(t.app, { ip: "10.41.1.1" });

    let failureStatus = 0;
    await withFailTrigger("invite_redemptions", async () => {
      const res = await client.post("/api/auth/register/invite", {
        inviteCode: code,
        username: "compuser1",
        password: PASSWORD,
      });
      failureStatus = res.status;
    });
    expect(failureStatus).toBe(500);

    // 账号与级联会话不得残留
    const users = await t.pool.query(`SELECT id FROM "user" WHERE username = 'compuser1'`);
    expect(users.rowCount).toBe(0);
    const sessions = await t.pool.query(
      `SELECT count(*)::int AS n FROM session s JOIN "user" u ON u.id = s."userId" WHERE u.username = 'compuser1'`,
    );
    expect(sessions.rows[0]?.n).toBe(0);
    // 邀请回到未消耗，且无核销记录
    const inviteRow = await t.pool.query(
      `SELECT used_count FROM invites WHERE id = $1`,
      [String(asRecord(asRecord(created.body).invite).id)],
    );
    expect(inviteRow.rows[0]?.used_count).toBe(0);
    const redemptions = await t.pool.query(`SELECT count(*)::int AS n FROM invite_redemptions`);
    expect(redemptions.rows[0]?.n).toBe(0);

    // 故障解除后同一邀请码可正常使用（证明回滚+补偿闭环）
    const recovered = await client.post("/api/auth/register/invite", {
      inviteCode: code,
      username: "compuser1",
      password: PASSWORD,
    });
    expect(recovered.status).toBe(200);
    const inviteAfter = await t.pool.query(
      `SELECT used_count FROM invites WHERE id = $1`,
      [String(asRecord(asRecord(created.body).invite).id)],
    );
    expect(inviteAfter.rows[0]?.used_count).toBe(1);
  });
});

describe("F2：审计写入失败 → 该请求 fail-closed（云消账号，不返回 2xx）", () => {
  it("auth_events 整体写入失败时：注册 5xx 且账号被撤销", async () => {
    await adminClient.put("/api/admin/settings/auth", { registrationMode: "open" });
    const client = new TestClient(t.app, { ip: "10.41.2.1" });

    let failureStatus = 0;
    let failureCode = "";
    await withFailTrigger("auth_events", async () => {
      const res = await client.post("/api/auth/register/open", {
        username: "auditblocked1",
        password: PASSWORD,
      });
      failureStatus = res.status;
      failureCode = String(asRecord(res.body).code);
    });
    expect(failureStatus).toBe(500);
    expect(failureCode).toBe("E_INTERNAL");
    const users = await t.pool.query(`SELECT id FROM "user" WHERE username = 'auditblocked1'`);
    expect(users.rowCount).toBe(0);
    // 故障解除后可正常建号（用户名未被幽灵账号占住）
    const recovered = await client.post("/api/auth/register/open", {
      username: "auditblocked1",
      password: PASSWORD,
    });
    expect(recovered.status).toBe(200);
  });
});

describe("F1-④：不变量反证器——2xx 注册必有核销行与对应审计行", () => {
  it("三种注册模式各建一号后：无「冻结账号」（invite 必有核销、三模式必有审计）", async () => {
    // 开放注册（上方已建 auditblocked1）；邀请注册；内部注册
    await adminClient.put("/api/admin/settings/auth", { registrationMode: "invite" });
    const invite = await adminClient.post("/api/admin/invites", { note: "不变量", maxUses: 1 });
    const code = String(asRecord(asRecord(invite.body).invite).code);
    const invited = await new TestClient(t.app, { ip: "10.41.3.1" }).post(
      "/api/auth/register/invite",
      { inviteCode: code, username: "invariant1", password: PASSWORD },
    );
    expect(invited.status).toBe(200);
    const internal = await adminClient.post("/api/admin/accounts", { username: "invariant2" });
    expect(internal.status).toBe(200);
    await adminClient.put("/api/admin/settings/auth", { registrationMode: "open" });

    // 反证器 1：invite 建出的账号必须都有核销行
    const missingRedemption = await t.pool.query(
      `SELECT count(*)::int AS n FROM "user" u
       WHERE u."createdVia" = 'invite'
         AND NOT EXISTS (SELECT 1 FROM invite_redemptions r WHERE r.user_id = u.id)`,
    );
    expect(missingRedemption.rows[0]?.n).toBe(0);
    // 反证器 2：任一注册模式建出的账号必须有对应注册审计行
    const missingAudit = await t.pool.query(
      `SELECT count(*)::int AS n FROM "user" u
       WHERE u."createdVia" = 'invite'
         AND NOT EXISTS (SELECT 1 FROM auth_events e WHERE e.user_id = u.id AND e.type = 'register.invite')`,
    );
    expect(missingAudit.rows[0]?.n).toBe(0);
    const missingInviteAudit = await t.pool.query(
      `SELECT count(*)::int AS n FROM "user" u
       WHERE u."createdVia" = 'invite'
         AND NOT EXISTS (SELECT 1 FROM auth_events e WHERE e.user_id = u.id AND e.type = 'invite.redeem')`,
    );
    expect(missingInviteAudit.rows[0]?.n).toBe(0);
    const missingOpenAudit = await t.pool.query(
      `SELECT count(*)::int AS n FROM "user" u
       WHERE u."createdVia" = 'open'
         AND NOT EXISTS (SELECT 1 FROM auth_events e WHERE e.user_id = u.id AND e.type = 'register.open')`,
    );
    expect(missingOpenAudit.rows[0]?.n).toBe(0);
    // 反证器 3：管理面内部开号必须有 register.internal 注册事实行（复核 F7-1）
    // 注：范围限定本流程账号——测试 helper 的 createAdminAccount 直连引擎建号，不走管理面路由
    const missingInternalAudit = await t.pool.query(
      `SELECT count(*)::int AS n FROM "user" u
       WHERE u.username = 'invariant2'
         AND NOT EXISTS (SELECT 1 FROM auth_events e WHERE e.user_id = u.id AND e.type = 'register.internal')`,
    );
    expect(missingInternalAudit.rows[0]?.n).toBe(0);
  });
});
