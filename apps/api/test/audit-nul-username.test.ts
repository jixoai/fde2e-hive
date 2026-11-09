import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { writeAuthEvent } from "../src/domain/audit.ts";
import {
  asRecord,
  createTestApp,
  resetTestDatabase,
  TestClient,
  type TestApp,
} from "./helpers.ts";

/**
 * 复核 N3 回归（二轮 §3.1）：`\u0000` 注入曾让攻击者**自身的失败登录审计丢行**
 * （JSONB 拒绝 NUL → writeAuthEvent 抛错 → 500 + 0 行 login.fail）。
 * 修复双保险：
 * 1. 登录路由对归一后 username 的控制字符做输入校验（400 E_VALIDATION，不得 500），
 *    且该次失败事实先行落审计；
 * 2. writeAuthEvent 写前剔除 meta/user_agent 的 U+0000，并保留「仅事实行」三级降级。
 */

const PASSWORD = "{{SECRET_j5c9df3m}}";

let t: TestApp;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
});

afterAll(async () => {
  await t.close();
});

describe("N3：控制字符 username 的输入校验与审计完整性", () => {
  it("登录 username 含 U+0000 → 400 E_VALIDATION（不得 500），login.fail 审计必落行（NUL 剔除）", async () => {
    const client = new TestClient(t.app, { ip: "10.91.1.1" });
    const res = await client.post("/api/auth/login", {
      username: "nul\u0000user",
      password: PASSWORD,
    });
    expect(res.status).toBe(400);
    expect(asRecord(res.body).code).toBe("E_VALIDATION");

    const audit = await t.pool.query(
      `SELECT meta FROM auth_events WHERE type = 'login.fail' AND meta->>'reason' = 'malformed'`,
    );
    expect(audit.rowCount).toBe(1);
    // 审计行必须存在（曾 0 行），且 meta 内 NUL 已被剔除
    const meta = asRecord(audit.rows[0]?.meta);
    expect(meta.username).toBe("nuluser");
    expect(JSON.stringify(meta).includes("\u0000")).toBe(false);
  });

  it("其他控制字符（ESC/\n 等）同样 400；正常格式非法 username 仍走统一 401（不泄露存在性）", async () => {
    const client = new TestClient(t.app, { ip: "10.91.1.2" });
    for (const username of ["esc\u001buser", "line\u0007break"]) {
      const res = await client.post("/api/auth/login", { username, password: PASSWORD });
      expect(res.status).toBe(400);
      expect(asRecord(res.body).code).toBe("E_VALIDATION");
    }
    // 无控制字符的格式非法名（如 a_b）维持 401 统一文案（既有防枚举语义不回归）
    const plain = await client.post("/api/auth/login", { username: "a_b", password: PASSWORD });
    expect(plain.status).toBe(401);
    expect(asRecord(plain.body).code).toBe("E_INVALID_CREDENTIALS");
  });

  it("writeAuthEvent 自身加固：meta/user_agent 含 NUL 时行仍落库（NUL 剔除）", async () => {
    await writeAuthEvent(t.pool, {
      type: "login.fail",
      ip: "10.91.1.3",
      userAgent: "ua\u0000evil",
      meta: { username: "nul\u0000user", nested: { note: "a\u0000b" } },
    });
    const rows = await t.pool.query(
      `SELECT user_agent, meta FROM auth_events WHERE ip = '10.91.1.3' ORDER BY id DESC LIMIT 1`,
    );
    expect(rows.rowCount).toBe(1);
    expect(rows.rows[0]?.user_agent).toBe("uaevil");
    const meta = asRecord(rows.rows[0]?.meta);
    expect(meta.username).toBe("nuluser");
    expect(asRecord(meta.nested).note).toBe("ab");
  });

  it("注册路由 username 含 U+0000 → 400（不得 500，不建号）", async () => {
    const client = new TestClient(t.app, { ip: "10.91.1.4" });
    const res = await client.post("/api/auth/register/open", {
      username: "nul\u0000user",
      password: PASSWORD,
    });
    expect(res.status).toBe(400);
    expect(asRecord(res.body).code).toBe("E_USERNAME_INVALID");
    const users = await t.pool.query(`SELECT count(*)::int AS n FROM "user"`);
    // 除 helper 外无账号（beforeAll 已重置；本用例不建号）
    expect(users.rows[0]?.n).toBe(0);
  });
});
