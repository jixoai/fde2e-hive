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
 * 复核 F7-7 回归（二轮 §1 F7-7 / §9 附条件 5）：邀请被拒（四态）必须落审计
 * `invite.reject`——四态同一事件、`meta.reason` 区分（not_found|revoked|expired|exhausted）、
 * 不含明文码；限流前置（429 请求不进核销路径）→ 审计不刷屏。
 */

const PASSWORD = "{{SECRET_eq6y3k9s}}";

let t: TestApp;
let adminClient: TestClient;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "f77admin");
  adminClient = new TestClient(t.app, { ip: "10.92.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
  expect((await adminClient.put("/api/admin/settings/auth", { registrationMode: "invite" })).status).toBe(200);
});

afterAll(async () => {
  await t.close();
});

async function createInvite(body: Record<string, unknown>): Promise<{ id: string; code: string }> {
  const res = await adminClient.post("/api/admin/invites", body);
  expect(res.status).toBe(200);
  const invite = asRecord(asRecord(res.body).invite);
  return { id: String(invite.id), code: String(invite.code) };
}

async function rejectsFor(ip: string): Promise<Array<{ status: number; reason: string | null }>> {
  const rows = await t.pool.query<{ meta: Record<string, unknown> }>(
    `SELECT meta FROM auth_events WHERE type = 'invite.reject' AND ip = $1 ORDER BY id`,
    [ip],
  );
  return rows.rows.map((row) => ({ status: 400, reason: (row.meta?.reason as string) ?? null }));
}

describe("F7-7：invite.reject 审计（四态同事件 + meta.reason）", () => {
  it("不存在 / 已吊销 / 已过期 / 用尽 → 各落一行 invite.reject，reason 逐态正确，无明文码", async () => {
    // 1) 不存在
    const ipNone = "10.92.1.1";
    const none = await new TestClient(t.app, { ip: ipNone }).post("/api/auth/register/invite", {
      inviteCode: "ZZZZ-ZZZZ-ZZZZ-ZZZZ",
      username: "f77none1",
      password: PASSWORD,
    });
    expect(none.status).toBe(400);
    expect(asRecord(none.body).code).toBe("E_INVITE_INVALID");

    // 2) 已吊销
    const ipRevoked = "10.92.1.2";
    const revokeTarget = await createInvite({ note: "F7-7 待吊销" });
    expect((await adminClient.post(`/api/admin/invites/${revokeTarget.id}/revoke`)).status).toBe(200);
    const revoked = await new TestClient(t.app, { ip: ipRevoked }).post("/api/auth/register/invite", {
      inviteCode: revokeTarget.code,
      username: "f77revoke1",
      password: PASSWORD,
    });
    expect(revoked.status).toBe(400);

    // 3) 已过期
    const ipExpired = "10.92.1.3";
    const expiredInvite = await createInvite({ note: "F7-7 将过期" });
    await t.pool.query(`UPDATE invites SET expires_at = now() - interval '1 hour' WHERE id = $1`, [
      expiredInvite.id,
    ]);
    const expired = await new TestClient(t.app, { ip: ipExpired }).post("/api/auth/register/invite", {
      inviteCode: expiredInvite.code,
      username: "f77expire1",
      password: PASSWORD,
    });
    expect(expired.status).toBe(400);

    // 4) 用尽
    const ipExhausted = "10.92.1.4";
    const oneShot = await createInvite({ note: "F7-7 单次" });
    const used = await new TestClient(t.app, { ip: "10.92.1.5" }).post("/api/auth/register/invite", {
      inviteCode: oneShot.code,
      username: "f77used1",
      password: PASSWORD,
    });
    expect(used.status).toBe(200);
    const exhausted = await new TestClient(t.app, { ip: ipExhausted }).post("/api/auth/register/invite", {
      inviteCode: oneShot.code,
      username: "f77used2",
      password: PASSWORD,
    });
    expect(exhausted.status).toBe(400);

    // 四态同一事件、reason 区分、无 user_id、不含明文码
    expect((await rejectsFor(ipNone)).map((r) => r.reason)).toEqual(["not_found"]);
    expect((await rejectsFor(ipRevoked)).map((r) => r.reason)).toEqual(["revoked"]);
    expect((await rejectsFor(ipExpired)).map((r) => r.reason)).toEqual(["expired"]);
    expect((await rejectsFor(ipExhausted)).map((r) => r.reason)).toEqual(["exhausted"]);

    const nullUser = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'invite.reject' AND user_id IS NOT NULL`,
    );
    expect(nullUser.rows[0]?.n).toBe(0);
    for (const code of [revokeTarget.code, expiredInvite.code, oneShot.code]) {
      const leak = await t.pool.query(
        `SELECT count(*)::int AS n FROM auth_events WHERE type = 'invite.reject' AND meta::text LIKE $1`,
        [`%${code}%`],
      );
      expect(leak.rows[0]?.n).toBe(0);
    }
  });

  it("限流下不刷屏：8 连发坏码 → 5×400 + 3×429，invite.reject 恰 5 行（429 不进核销路径）", async () => {
    const ip = "10.92.2.1";
    const client = new TestClient(t.app, { ip });
    const statuses: number[] = [];
    for (let i = 0; i < 8; i += 1) {
      const res = await client.post("/api/auth/register/invite", {
        inviteCode: "ZZZZ-ZZZZ-ZZZZ-ZZZZ",
        username: `f77flood${i}`,
        password: PASSWORD,
      });
      statuses.push(res.status);
    }
    expect(statuses.filter((status) => status === 400)).toHaveLength(5);
    expect(statuses.filter((status) => status === 429)).toHaveLength(3);
    const rejects = await rejectsFor(ip);
    expect(rejects).toHaveLength(5);
    for (const reject of rejects) expect(reject.reason).toBe("not_found");
  });
});
