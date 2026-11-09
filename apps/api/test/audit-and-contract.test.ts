import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { revokeAccountSessions } from "../src/domain/accounts.ts";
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
 * 复核 F7 回归（文档/实现漂移收口）：
 * - `register.internal` 事实行（design §2.3）必须有发射点；
 * - `revokeAccountSessions` 曾返回恒 0（DELETE 无 RETURNING 时 rows 恒空）；
 * - 邀请 `grants` 能力名长度上限与手动授权 schema 对齐（曾缺 .max(64)）。
 */

const PASSWORD = "{{SECRET_v3b9ks6w}}";

let t: TestApp;
let adminClient: TestClient;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "f7admin");
  adminClient = new TestClient(t.app, { ip: "10.71.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
});

afterAll(async () => {
  await t.close();
});

describe("F7：契约与返回值对齐", () => {
  it("内部开号发射 register.internal（注册事实）与 account.create（账号事件）", async () => {
    const created = await adminClient.post("/api/admin/accounts", { username: "f7user01" });
    expect(created.status).toBe(200);
    const userId = String(asRecord(asRecord(created.body).account).id);
    for (const type of ["register.internal", "account.create"]) {
      const rows = await t.pool.query(
        `SELECT meta FROM auth_events WHERE type = $1 AND user_id = $2`,
        [type, userId],
      );
      expect(rows.rowCount).toBe(1);
      expect(asRecord(rows.rows[0]?.meta).operatorId).toBeTruthy();
    }
  });

  it("revokeAccountSessions 返回真实吊销行数（曾恒 0）", async () => {
    const created = await adminClient.post("/api/admin/accounts", {
      username: "f7user02",
      password: PASSWORD,
    });
    expect(created.status).toBe(200);
    const userId = String(asRecord(asRecord(created.body).account).id);
    for (const ip of ["10.71.1.1", "10.71.1.2"]) {
      const login = await loginAs(new TestClient(t.app, { ip }), "f7user02", PASSWORD);
      expect(login.status).toBe(200);
    }
    const sessions = await t.pool.query(`SELECT count(*)::int AS n FROM session WHERE "userId" = $1`, [
      userId,
    ]);
    expect(sessions.rows[0]?.n).toBe(2);

    const revoked = await revokeAccountSessions(t.pool, userId);
    expect(revoked).toBe(2);
    expect(await revokeAccountSessions(t.pool, userId)).toBe(0);
  });

  it("邀请 grants 能力名长度上限 64（与手动授权 schema 对齐）", async () => {
    const tooLong = await adminClient.post("/api/admin/invites", {
      grants: ["a".repeat(65)],
    });
    expect(tooLong.status).toBe(400);
    expect(asRecord(tooLong.body).code).toBe("E_VALIDATION");

    const ok = await adminClient.post("/api/admin/invites", { grants: ["a".repeat(64)] });
    expect(ok.status).toBe(200);
    const grants = asRecord(asRecord(ok.body).invite).grants as string[];
    expect(grants).toEqual(["a".repeat(64)]);
  });
});
