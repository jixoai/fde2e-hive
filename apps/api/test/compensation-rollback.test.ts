import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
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
 * 复核 N4 + R2 回归（二轮 §2.2 B/C 场景、§6 N4/R2）：
 * - N4：补偿（撤号）必须同步回滚邀请侧副作用——`used_count-1`（≥0 守卫）＋按 user_id
 *   清理无 FK 的孤儿行（invite_redemptions / account_capabilities）——spec「all-or-nothing」；
 * - R2：补偿删除**重试仍失败** → 自动封禁（引擎语义 ban + 吊销会话），
 *   账号绝不可凭注册密码登录；stderr 大声留痕（人工对账线索）。
 *
 * 故障注入＝PG 触发器（确定性、真 PG，测后即清），与 registration-failclosed.test.ts 同法。
 */

const PASSWORD = "{{SECRET_r7k4pw2n}}";

let t: TestApp;
let adminClient: TestClient;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "compadmin");
  adminClient = new TestClient(t.app, { ip: "10.93.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
});

afterAll(async () => {
  await t.close();
});

async function createFailTrigger(table: string, event: "INSERT" | "DELETE"): Promise<string> {
  const name = `fail_${event.toLowerCase()}_${table.replaceAll('"', "")}`;
  await t.pool.query(
    `CREATE OR REPLACE FUNCTION ${name}_fn() RETURNS trigger AS $$
     BEGIN RAISE EXCEPTION 'induced failure for test'; END; $$ LANGUAGE plpgsql`,
  );
  await t.pool.query(`CREATE TRIGGER ${name} BEFORE ${event} ON ${table} FOR EACH ROW EXECUTE FUNCTION ${name}_fn()`);
  return name;
}

async function dropFailTrigger(name: string, table: string): Promise<void> {
  await t.pool.query(`DROP TRIGGER IF EXISTS ${name} ON ${table}`);
  await t.pool.query(`DROP FUNCTION IF EXISTS ${name}_fn()`);
}

describe("N4：补偿同步回滚邀请预占 + 清理孤儿行（B 场景：核销已提交、审计失败）", () => {
  it("used_count 复原、invite_redemptions/account_capabilities 孤儿 0 行；故障解除后同码可再用", async () => {
    await adminClient.put("/api/admin/settings/auth", { registrationMode: "invite" });
    const created = await adminClient.post("/api/admin/invites", {
      note: "N4 补偿",
      maxUses: 1,
      grants: ["n4.grant"],
    });
    const invite = asRecord(asRecord(created.body).invite);
    const code = String(invite.code);
    const inviteId = String(invite.id);

    // 只堵审计：核销（settle）成功提交 → 审计失败 → 走补偿
    const trigger = await createFailTrigger("auth_events", "INSERT");
    const client = new TestClient(t.app, { ip: "10.93.1.1" });
    let status = 0;
    let errorCode = "";
    try {
      const res = await client.post("/api/auth/register/invite", {
        inviteCode: code,
        username: "n4compuser",
        password: PASSWORD,
      });
      status = res.status;
      errorCode = String(asRecord(res.body).code);
    } finally {
      await dropFailTrigger(trigger, "auth_events");
    }
    expect(status).toBe(500);
    expect(errorCode).toBe("E_INTERNAL");

    // 账号已撤（不变量：账号存在 ⇒ 核销已提交）
    const users = await t.pool.query(`SELECT id FROM "user" WHERE username = 'n4compuser'`);
    expect(users.rowCount).toBe(0);
    // 邀请侧同步回滚：used_count 复原、无核销孤儿、无能力孤儿（两表 user_id 无 FK）
    const inviteRow = await t.pool.query(`SELECT used_count FROM invites WHERE id = $1`, [inviteId]);
    expect(inviteRow.rows[0]?.used_count).toBe(0);
    const orphans = await t.pool.query(
      `SELECT count(*)::int AS n FROM invite_redemptions WHERE invite_id = $1`,
      [inviteId],
    );
    expect(orphans.rows[0]?.n).toBe(0);
    const capOrphans = await t.pool.query(
      `SELECT count(*)::int AS n FROM account_capabilities WHERE capability = 'n4.grant'`,
    );
    expect(capOrphans.rows[0]?.n).toBe(0);

    // 故障解除后同码重试 → 200（邀请确实被完整回滚，而非被烧掉）
    const retry = await client.post("/api/auth/register/invite", {
      inviteCode: code,
      username: "n4compuser",
      password: PASSWORD,
    });
    expect(retry.status).toBe(200);
    const inviteAfter = await t.pool.query(`SELECT used_count FROM invites WHERE id = $1`, [inviteId]);
    expect(inviteAfter.rows[0]?.used_count).toBe(1);
    const redeemed = await t.pool.query(
      `SELECT count(*)::int AS n FROM invite_redemptions WHERE invite_id = $1`,
      [inviteId],
    );
    expect(redeemed.rows[0]?.n).toBe(1);
    await adminClient.put("/api/admin/settings/auth", { registrationMode: "open" });
  });
});

describe("R2：补偿删除重试仍失败 → 自动封禁（账号不可凭注册密码登录）", () => {
  it("删除被双触发器挡住 → 500；账号 banned=true、会话清零、stderr 大声留痕；登录 403", async () => {
    await adminClient.put("/api/admin/settings/auth", { registrationMode: "open" });
    const auditTrigger = await createFailTrigger("auth_events", "INSERT");
    const deleteTrigger = await createFailTrigger(`"user"`, "DELETE");
    const errorSpy = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const client = new TestClient(t.app, { ip: "10.93.2.1" });
    let status = 0;
    try {
      const res = await client.post("/api/auth/register/open", {
        username: "r2ghostuser",
        password: PASSWORD,
      });
      status = res.status;
    } finally {
      await dropFailTrigger(auditTrigger, "auth_events");
      await dropFailTrigger(deleteTrigger, `"user"`);
    }
    expect(status).toBe(500);

    // R2 核心断言：账号即便残活也绝不可用——已自动封禁 + 会话吊销
    const rows = await t.pool.query<{ banned: boolean; ban_reason: string }>(
      `SELECT banned, "banReason" AS ban_reason FROM "user" WHERE username = 'r2ghostuser'`,
    );
    expect(rows.rowCount).toBe(1); // 诱发的删除故障让补偿无法删除（这就是需要 ban 兜底的场景）
    expect(rows.rows[0]?.banned).toBe(true);
    expect(rows.rows[0]?.ban_reason).toContain("compensation failed");
    const sessions = await t.pool.query(
      `SELECT count(*)::int AS n FROM session s JOIN "user" u ON u.id = s."userId" WHERE u.username = 'r2ghostuser'`,
    );
    expect(sessions.rows[0]?.n).toBe(0);
    // 大声留痕（人工对账线索）
    const logged = errorSpy.mock.calls.some((call) => String(call[0]).includes("已自动封禁"));
    expect(logged).toBe(true);
    errorSpy.mockRestore();

    // 凭注册密码登录 → 403 E_ACCOUNT_BANNED（不得 200）
    const login = await loginAs(new TestClient(t.app, { ip: "10.93.2.2" }), "r2ghostuser", PASSWORD);
    expect(login.status).toBe(403);
    expect(asRecord(login.body).code).toBe("E_ACCOUNT_BANNED");
  });
});
