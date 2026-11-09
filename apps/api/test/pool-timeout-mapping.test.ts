import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { Pool } from "pg";
import {
  asRecord,
  createTestApp,
  resetTestDatabase,
  TEST_DATABASE_URL,
  TestClient,
  type TestApp,
} from "./helpers.ts";

/**
 * 复核 N1 回归（二轮 §5.3）：池等待超时必须映射 **503 E_UNAVAILABLE + Retry-After**，含
 * 过引擎的路径（/me）——better-auth 会把 pg-pool 错误包进 `APIError(Failed to get session)`
 * 的 cause，直检 `err.message` 必漏（实测 7×500）。修复＝遍历 cause 链（isTransientDbErrorDeep）。
 * 附：应用共享池 statement_timeout 兜底（长锁下语句有界终止 → 503，不再无限挂）。
 *
 * 手法与探针 7 相同：外部连接 `LOCK TABLE "user" ACCESS EXCLUSIVE` 占满读路径，配合小池。
 * 连接等待缩短为 1s（测试专用），使回归在秒级完成。
 */

const PASSWORD = "{{SECRET_h4k2le8x}}";

let t: TestApp;

beforeAll(async () => {
  // 共享池 max=5、连接等待 1s；invite 池默认
  t = await createTestApp({ dbPoolMax: 5 }, { connectionTimeoutMs: 1_000 });
  await resetTestDatabase(t.pool);
});

afterAll(async () => {
  await t.close();
});

/** 占住 "user" 表（BEGIN + ACCESS EXCLUSIVE 保持事务打开），返回幂等的释放函数 */
async function holdUserTableLock(): Promise<() => Promise<void>> {
  const locker = new Pool({ connectionString: TEST_DATABASE_URL, max: 1 });
  const conn = await locker.connect();
  await conn.query("BEGIN");
  await conn.query(`LOCK TABLE "user" IN ACCESS EXCLUSIVE MODE`);
  let released = false;
  return async () => {
    if (released) return;
    released = true;
    await conn.query("ROLLBACK").catch(() => undefined);
    conn.release();
    await locker.end();
  };
}

describe("N1：池等待超时 → 503 E_UNAVAILABLE + Retry-After（全路径）", () => {
  it("引擎路径 /me ×12（池=5）：5 放行 + 7 池超时 503（不得 500）", async () => {
    // 建号并拿到会话（池 5 足够）
    const client = new TestClient(t.app, { ip: "10.81.0.1" });
    const reg = await client.post("/api/auth/register/open", {
      username: "pooluser1",
      password: PASSWORD,
    });
    expect(reg.status).toBe(200);

    const release = await holdUserTableLock();
    // 12 连发；1.5s 后释放表锁（7 个等待者已在 1s 超时，5 个持连接的阻塞查询随锁释放继续）
    const releaseTimer = setTimeout(() => {
      void release();
    }, 1_500);
    let results: Array<{ status: number; body: unknown; headers: Headers }>;
    try {
      results = await Promise.all(
        Array.from({ length: 12 }, () => client.get("/api/auth/me")),
      );
    } finally {
      clearTimeout(releaseTimer);
      await release(); // 幂等保护：若未释放则补释放
    }

    const statuses = results.map((res) => res.status).sort((a, b) => a - b);
    expect(statuses).toEqual([200, 200, 200, 200, 200, 503, 503, 503, 503, 503, 503, 503]);
    const unavailable = results.filter((res) => res.status === 503);
    for (const res of unavailable) {
      expect(asRecord(res.body).code).toBe("E_UNAVAILABLE");
      expect(res.headers.get("retry-after")).toBe("5");
    }
    // 5xx 里绝不允许出现 500（映射失效的旧症状）
    expect(results.filter((res) => res.status === 500)).toHaveLength(0);
  });
});

describe("N1 附注：共享池 statement_timeout 兜底（长锁下语句有界终止）", () => {
  it("语句被 57014 终止 → 503（不再无限挂请求）", async () => {
    const tStmt = await createTestApp(
      { dbPoolMax: 5 },
      { connectionTimeoutMs: 1_000, statementTimeoutMs: 700 },
    );
    try {
      await resetTestDatabase(tStmt.pool);
      const client = new TestClient(tStmt.app, { ip: "10.81.0.2" });
      const reg = await client.post("/api/auth/register/open", {
        username: "stmttimeout1",
        password: PASSWORD,
      });
      expect(reg.status).toBe(200);

      const release = await holdUserTableLock();
      let status = 0;
      let code = "";
      let retryAfter: string | null = null;
      try {
        const res = await client.get("/api/auth/me");
        status = res.status;
        code = String(asRecord(res.body).code);
        retryAfter = res.headers.get("retry-after");
      } finally {
        await release();
      }
      expect(status).toBe(503);
      expect(code).toBe("E_UNAVAILABLE");
      expect(retryAfter).toBe("5");
    } finally {
      await tStmt.close();
    }
  });
});
