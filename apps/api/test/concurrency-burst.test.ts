import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { Pool } from "pg";
import {
  asRecord,
  createAdminAccount,
  createTestApp,
  loginAs,
  resetTestDatabase,
  TEST_DATABASE_URL,
  TestClient,
  type TestApp,
} from "./helpers.ts";

/**
 * 复核 F6 回归：并发 ≥6 路邀请注册打满连接池（曾 19/20 × 500、挂起 10s）。
 * 修复＝共享池 max 显式 20 + 核销专用小池（行锁串行化不再与引擎事务连接互等）
 * ＋建号并发闸（单笔建号峰值占 2 条共享池连接：引擎事务 + 事务外预检读；
 * 无闸时并发 ≥ 池上限会「全持事务连接、各等第二条」自锁死——实测挂起）。
 * 复核手法（报告 §2 F6）：同一码 20 路并发（maxUses=20、独立 XFF）。
 */

const PASSWORD = "{{SECRET_m6c4ly8s}}";

let t: TestApp;
let adminClient: TestClient;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "burstadmin");
  adminClient = new TestClient(t.app, { ip: "10.61.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
});

afterAll(async () => {
  await t.close();
});

/**
 * 连接预算健康断言（本批防御式回归）：突发后共享池必须全部归还
 * （无 checked-out 残留、无等待者），且库里不得残留 idle-in-transaction 连接——
 * 挂起/连接泄漏一旦出现，这里即红。
 */
async function assertPoolHealthy(): Promise<void> {
  const pool = t.deps.pool;
  const deadline = Date.now() + 3_000;
  while (Date.now() < deadline && !(pool.waitingCount === 0 && pool.idleCount === pool.totalCount)) {
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  expect({
    waiting: pool.waitingCount,
    idle: pool.idleCount,
    total: pool.totalCount,
  }).toEqual({ waiting: 0, idle: pool.totalCount, total: pool.totalCount });

  const probe = new Pool({ connectionString: TEST_DATABASE_URL, max: 1 });
  try {
    const rows = await probe.query(
      `SELECT count(*)::int AS n FROM pg_stat_activity
       WHERE datname = current_database() AND state = 'idle in transaction'`,
    );
    expect(rows.rows[0]?.n).toBe(0);
  } finally {
    await probe.end();
  }
}

describe("F6：20 路并发回归（无 500、无挂起）", () => {
  it("同一邀请码 20 路并发（maxUses=20）→ 全 200、核销恰 20、无 5xx", async () => {
    await adminClient.put("/api/admin/settings/auth", { registrationMode: "invite" });
    const created = await adminClient.post("/api/admin/invites", { note: "突发", maxUses: 20 });
    expect(created.status).toBe(200);
    const invite = asRecord(asRecord(created.body).invite);
    const code = String(invite.code);

    const startedAt = Date.now();
    const results = await Promise.all(
      Array.from({ length: 20 }, (_, index) => {
        const client = new TestClient(t.app, { ip: `10.62.0.${index + 1}` });
        return client.post("/api/auth/register/invite", {
          inviteCode: code,
          username: `burstinv${index + 1}`,
          password: PASSWORD,
        });
      }),
    );
    const elapsedMs = Date.now() - startedAt;
    console.log(`[F6] 20 路并发邀请注册耗时 ${elapsedMs}ms`);
    const statuses = results.map((res) => res.status);
    expect(statuses.filter((status) => status === 200).length).toBe(20);
    expect(statuses.filter((status) => status >= 500).length).toBe(0);

    const inviteRow = await t.pool.query(`SELECT used_count FROM invites WHERE id = $1`, [
      String(invite.id),
    ]);
    expect(inviteRow.rows[0]?.used_count).toBe(20);
    const redemptions = await t.pool.query(
      `SELECT count(*)::int AS n FROM invite_redemptions WHERE invite_id = $1`,
      [String(invite.id)],
    );
    expect(redemptions.rows[0]?.n).toBe(20);
    const users = await t.pool.query(
      `SELECT count(*)::int AS n FROM "user" WHERE username LIKE 'burstinv%'`,
    );
    expect(users.rows[0]?.n).toBe(20);
    expect(elapsedMs).toBeLessThan(20_000);
    await assertPoolHealthy();
  });

  it("20 路并发开放注册 + 20 路并发登录（独立 IP）→ 无 5xx、无挂起", async () => {
    await adminClient.put("/api/admin/settings/auth", { registrationMode: "open" });

    const registerStarted = Date.now();
    const registrations = await Promise.all(
      Array.from({ length: 20 }, (_, index) => {
        const client = new TestClient(t.app, { ip: `10.63.0.${index + 1}` });
        return client.post("/api/auth/register/open", {
          username: `burstopen${index + 1}`,
          password: PASSWORD,
        });
      }),
    );
    console.log(`[F6] 20 路并发开放注册耗时 ${Date.now() - registerStarted}ms`);
    expect(registrations.map((res) => res.status).filter((s) => s === 200).length).toBe(20);
    await assertPoolHealthy();

    const loginStarted = Date.now();
    const logins = await Promise.all(
      Array.from({ length: 20 }, (_, index) => {
        const client = new TestClient(t.app, { ip: `10.64.0.${index + 1}` });
        // 幽灵用户名 + 独立 IP：只考验并发/连接预算，不触任何分桶上限
        return client.post("/api/auth/login", { username: `ghostburst${index}`, password: PASSWORD });
      }),
    );
    console.log(`[F6] 20 路并发登录耗时 ${Date.now() - loginStarted}ms`);
    expect(logins.map((res) => res.status).filter((s) => s === 401).length).toBe(20);
    expect(logins.map((res) => res.status).filter((s) => s >= 500).length).toBe(0);
    await assertPoolHealthy();
  });
});
