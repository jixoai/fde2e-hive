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
 * 复核 N2 回归（二轮 §6）：核销 begin 阶段的**基础设施故障**不得伪装成
 * `400 E_INVITE_INVALID`（旧实现把 begin 的任意异常都记为「码不可用」）。
 * 覆盖两条路径：
 * - 行锁超时 55P03（外部 `LOCK TABLE invites` 制造，与复核 probe7b 同手法）；
 * - 核销专用池连接等待超时（池被占满）。
 * 二者都必须 → 503 E_UNAVAILABLE + Retry-After，且**不得**落 `invite.reject` 审计、
 * 不得消耗邀请、不得建号；故障解除后同一码仍可用（证明确实是「暂不可用」）。
 */

const PASSWORD = "{{SECRET_t8n2wq4v}}";

let t: TestApp;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
});

afterAll(async () => {
  await t.close();
});

async function setupInviteMode(): Promise<TestClient> {
  const admin = await createAdminAccount(t, `n2admin${Date.now() % 100000}`);
  const adminClient = new TestClient(t.app, { ip: "10.82.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
  expect((await adminClient.put("/api/admin/settings/auth", { registrationMode: "invite" })).status).toBe(200);
  return adminClient;
}

describe("N2：核销 begin 基础设施故障 → 503（不得 400 E_INVITE_INVALID）", () => {
  it("行锁超时（55P03）：503 E_UNAVAILABLE + Retry-After；未建号；码未被烧；解除后同码 200", async () => {
    const adminClient = await setupInviteMode();
    const created = await adminClient.post("/api/admin/invites", { note: "N2 行锁", maxUses: 1 });
    const code = String(asRecord(asRecord(created.body).invite).code);
    const inviteId = String(asRecord(asRecord(created.body).invite).id);

    // 外部事务持 invites 表 ACCESS EXCLUSIVE 锁 → begin 的 SELECT … FOR UPDATE 到 10s lock_timeout
    const locker = new Pool({ connectionString: TEST_DATABASE_URL, max: 1 });
    const lockConn = await locker.connect();
    await lockConn.query("BEGIN");
    await lockConn.query("LOCK TABLE invites IN ACCESS EXCLUSIVE MODE");

    const client = new TestClient(t.app, { ip: "10.82.1.1" });
    let status = 0;
    let code2 = "";
    let retryAfter: string | null = null;
    try {
      const res = await client.post("/api/auth/register/invite", {
        inviteCode: code,
        username: "n2lockuser",
        password: PASSWORD,
      });
      status = res.status;
      code2 = String(asRecord(res.body).code);
      retryAfter = res.headers.get("retry-after");
    } finally {
      await lockConn.query("ROLLBACK").catch(() => undefined);
      lockConn.release();
      await locker.end();
    }
    expect(status).toBe(503);
    expect(code2).toBe("E_UNAVAILABLE");
    expect(retryAfter).toBe("5");
    // 不是「码不可用」：不得落 invite.reject 审计
    const rejectAudit = await t.pool.query(`SELECT count(*)::int AS n FROM auth_events WHERE type = 'invite.reject'`);
    expect(rejectAudit.rows[0]?.n).toBe(0);
    // 未建号、码未消耗
    const users = await t.pool.query(`SELECT count(*)::int AS n FROM "user" WHERE username = 'n2lockuser'`);
    expect(users.rows[0]?.n).toBe(0);
    const inviteRow = await t.pool.query(`SELECT used_count FROM invites WHERE id = $1`, [inviteId]);
    expect(inviteRow.rows[0]?.used_count).toBe(0);

    // 故障解除后同一码可用（基础设施故障 ≠ 码不可用）
    const retry = await client.post("/api/auth/register/invite", {
      inviteCode: code,
      username: "n2lockuser",
      password: PASSWORD,
    });
    expect(retry.status).toBe(200);
    const inviteAfter = await t.pool.query(`SELECT used_count FROM invites WHERE id = $1`, [inviteId]);
    expect(inviteAfter.rows[0]?.used_count).toBe(1);
  }, 30_000);

  it("核销专用池连接等待超时：503 E_UNAVAILABLE；占位释放后同码 200", async () => {
    // 独立 app：invite 池 max=1 + 1s 连接等待（测试提速）；共享池正常
    const tPool = await createTestApp(
      { invitePoolMax: 1 },
      { connectionTimeoutMs: 1_000 },
      { connectionTimeoutMs: 1_000 },
    );
    try {
      await resetTestDatabase(tPool.pool);
      const admin = await createAdminAccount(tPool, "n2pooladmin");
      const adminClient = new TestClient(tPool.app, { ip: "10.82.2.0" });
      expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
      expect((await adminClient.put("/api/admin/settings/auth", { registrationMode: "invite" })).status).toBe(200);
      const created = await adminClient.post("/api/admin/invites", { note: "N2 池", maxUses: 1 });
      const code = String(asRecord(asRecord(created.body).invite).code);
      const inviteId = String(asRecord(asRecord(created.body).invite).id);

      // 占满核销专用池（max=1）
      const hog = await tPool.deps.invitePool.connect();
      let status = 0;
      let errorCode = "";
      try {
        const res = await new TestClient(tPool.app, { ip: "10.82.2.1" }).post(
          "/api/auth/register/invite",
          { inviteCode: code, username: "n2pooluser", password: PASSWORD },
        );
        status = res.status;
        errorCode = String(asRecord(res.body).code);
      } finally {
        hog.release();
      }
      expect(status).toBe(503);
      expect(errorCode).toBe("E_UNAVAILABLE");
      const users = await tPool.pool.query(`SELECT count(*)::int AS n FROM "user" WHERE username = 'n2pooluser'`);
      expect(users.rows[0]?.n).toBe(0);

      // 池恢复后同码可用
      const retry = await new TestClient(tPool.app, { ip: "10.82.2.1" }).post(
        "/api/auth/register/invite",
        { inviteCode: code, username: "n2pooluser", password: PASSWORD },
      );
      expect(retry.status).toBe(200);
      const inviteAfter = await tPool.pool.query(`SELECT used_count FROM invites WHERE id = $1`, [inviteId]);
      expect(inviteAfter.rows[0]?.used_count).toBe(1);
    } finally {
      await tPool.close();
    }
  });
});
