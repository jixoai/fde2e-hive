import { describe, expect, it } from "vitest";
import {
  asRecord,
  createTestApp,
  FakeSiteWorkerClient,
  FakeTunnelWorkerClient,
  FakeWebrtcWorkerClient,
  loginAs,
  resetTestDatabase,
  TestClient,
  testConfig,
  type ApiResult,
  type TestApp,
} from "./helpers.ts";

/**
 * 对抗复核收口（change fix-webrtc-ice-hardening）：`GET /api/webrtc/ice` 是有副作用的 GET
 * （触发 TURN 凭证签发 + 烧配额），三项加固与回归：
 *
 * 1) 跨源防护：全局 originCheck 只覆盖非 GET（middleware.ts），跨站顶层导航
 *    （SameSite=Lax 带 cookie + `Sec-Fetch-Site: cross-site`）可触发签发 →
 *    MUST 403 `E_ORIGIN_FORBIDDEN`；头缺失/same-origin/same-site/none 放行（curl/客户端零影响）。
 * 2) 按会话用户独立限流桶（20/min/用户）：超限 429 `E_RATE_LIMITED` + `Retry-After`，
 *    拒绝记审计事实（口径对齐 login 限流 gate）；未登录 401 不占桶（会话先解析）；
 *    跨源 403 先于限流（跨源请求不消费会话用户桶）。
 * 3) `Cache-Control: no-store` 覆盖本路由**全部响应**（含 401/403/429/503 错误路径）。
 */

const PASSWORD = "ice-hardening-pass-01";
const USER_A = "icehardena";
const USER_B = "icehardenb";

type Harness = {
  t: TestApp;
  fake: FakeWebrtcWorkerClient;
  a: TestClient;
  b: TestClient;
};

/** 每个用例独立 app/限流桶/用户（真实 PG，隔离库 hive_test_wice） */
async function withHarness(limit: number, body: (harness: Harness) => Promise<void>): Promise<void> {
  const fake = new FakeWebrtcWorkerClient();
  const t = await createTestApp(
    { rateLimits: { ...testConfig().rateLimits, webrtcIcePerUser: { limit, windowMs: 60_000 } } },
    {},
    {},
    new FakeSiteWorkerClient(),
    new FakeTunnelWorkerClient(),
    fake,
  );
  try {
    await resetTestDatabase(t.pool);
    const a = new TestClient(t.app, { ip: "10.60.0.2" });
    const b = new TestClient(t.app, { ip: "10.60.0.3" });
    for (const [client, username] of [
      [a, USER_A],
      [b, USER_B],
    ] as const) {
      const registered = await client.post("/api/auth/register/open", {
        username,
        password: PASSWORD,
      });
      expect(registered.status).toBe(200);
      expect((await loginAs(client, username, PASSWORD)).status).toBe(200);
    }
    await body({ t, fake, a, b });
  } finally {
    await t.close();
  }
}

async function rateLimitedAuditRows(t: TestApp): Promise<Array<Record<string, unknown>>> {
  const rows = await t.pool.query<{ meta: Record<string, unknown> }>(
    `SELECT meta FROM auth_events WHERE type = 'webrtc.credential.rate_limited' ORDER BY id ASC`,
  );
  return rows.rows.map((row) => row.meta);
}

describe("GET /api/webrtc/ice 加固：跨源门 / 按用户限流 / 全响应 no-store", () => {
  it("Sec-Fetch-Site: cross-site → 403 E_ORIGIN_FORBIDDEN，且先于限流（不消费用户桶）", async () => {
    // limit=1：跨源请求若消费了桶，紧随其后的正常请求就会 429——以此证明拦截在限流之前
    await withHarness(1, async ({ fake, a }) => {
      const crossSite = await a.get("/api/webrtc/ice", {
        origin: "https://evil.example",
        headers: { "sec-fetch-site": "cross-site" },
      });
      expect(crossSite.status).toBe(403);
      expect(asRecord(crossSite.body).code).toBe("E_ORIGIN_FORBIDDEN");
      expect(crossSite.headers.get("cache-control")).toBe("no-store");
      expect(fake.issues).toHaveLength(0); // 不签发

      // 大小写/空白变体同样拒绝（浏览器按小写 token 发送，这里防御性归一）
      const variant = await a.get("/api/webrtc/ice", {
        headers: { "sec-fetch-site": " Cross-Site " },
      });
      expect(variant.status).toBe(403);
      expect(fake.issues).toHaveLength(0);

      // 跨源两次都未消费桶 → 唯一一次正常请求仍可签发（limit=1 桶随即占满）
      const ok = await a.get("/api/webrtc/ice");
      expect(ok.status).toBe(200);
      expect(fake.issues).toHaveLength(1);

      // 桶已占满后跨源请求仍为 403 而非 429 → 跨源门在限流之前
      const afterExhaust = await a.get("/api/webrtc/ice", {
        headers: { "sec-fetch-site": "cross-site" },
      });
      expect(afterExhaust.status).toBe(403);
      expect(asRecord(afterExhaust.body).code).toBe("E_ORIGIN_FORBIDDEN");
    });
  });

  it("Sec-Fetch-Site 缺失/same-origin/same-site/none 四态均放行（非浏览器客户端零影响）", async () => {
    await withHarness(20, async ({ fake, a }) => {
      const cases: Array<{ label: string; headers?: Record<string, string> }> = [
        { label: "缺头（curl/omni/桌面端）" },
        { label: "same-origin", headers: { "sec-fetch-site": "same-origin" } },
        { label: "same-site", headers: { "sec-fetch-site": "same-site" } },
        { label: "none（地址栏直达）", headers: { "sec-fetch-site": "none" } },
      ];
      for (const testCase of cases) {
        const res = await a.get("/api/webrtc/ice", { headers: testCase.headers });
        expect(res.status, testCase.label).toBe(200);
        expect(res.headers.get("cache-control")).toBe("no-store");
      }
      expect(fake.issues).toHaveLength(4);
    });
  });

  it("按会话用户限流：默认 20/min/用户——第 21 次 429 E_RATE_LIMITED + Retry-After + 审计事实", async () => {
    await withHarness(testConfig().rateLimits.webrtcIcePerUser.limit, async ({ t, fake, a, b }) => {
      for (let i = 1; i <= 20; i += 1) {
        const res = await a.get("/api/webrtc/ice");
        expect(res.status, `第 ${i} 次`).toBe(200);
      }
      expect(fake.issues).toHaveLength(20);

      const limited = await a.get("/api/webrtc/ice");
      expect(limited.status).toBe(429);
      expect(asRecord(limited.body).code).toBe("E_RATE_LIMITED");
      expect(Number(limited.headers.get("retry-after"))).toBeGreaterThanOrEqual(1);
      expect(limited.headers.get("cache-control")).toBe("no-store");
      expect(fake.issues).toHaveLength(20); // 超限不触发签发

      // 独立桶：B 用户不受 A 的超限影响
      const other = await b.get("/api/webrtc/ice");
      expect(other.status).toBe(200);

      // 拒绝留痕：只记事实（scope/limit/windowMs），无 credential/密码
      const auditRows = await rateLimitedAuditRows(t);
      expect(auditRows).toHaveLength(1);
      expect(auditRows[0]).toMatchObject({ scope: "user", limit: 20, windowMs: 60_000 });
      expect(JSON.stringify(auditRows[0])).not.toContain("credential");
    });
  });

  it("未登录 401 不占桶（会话先解析）：限流只对已登录用户生效", async () => {
    await withHarness(1, async ({ t, fake, a }) => {
      const anonymous = new TestClient(t.app, { ip: "10.60.0.9" });
      const unauth = await anonymous.get("/api/webrtc/ice");
      expect(unauth.status).toBe(401);
      expect(asRecord(unauth.body).code).toBe("E_UNAUTHENTICATED");
      expect(unauth.headers.get("cache-control")).toBe("no-store");
      expect(fake.issues).toHaveLength(0);

      // 401 未消费任何桶：limit=1 下登录用户首次请求仍可签发，第二次才 429
      const first = await a.get("/api/webrtc/ice");
      expect(first.status).toBe(200);
      const second = await a.get("/api/webrtc/ice");
      expect(second.status).toBe(429);
      expect(asRecord(second.body).code).toBe("E_RATE_LIMITED");
    });
  });

  it("no-store 全响应面：200/400/401/403/429/503 全部带 no-store（统一出口）", async () => {
    // limit=5：成功(1)＋封禁(2)＋配额(3)＋不可用(4)＋400(5) 恰好占满 → 下一次 429
    await withHarness(5, async ({ t, fake, a }) => {
      const responses: Array<{ label: string; res: ApiResult }> = [];

      responses.push({ label: "200 成功", res: await a.get("/api/webrtc/ice") });

      const anonymous = new TestClient(t.app, { ip: "10.60.0.10" });
      responses.push({ label: "401 未登录", res: await anonymous.get("/api/webrtc/ice") });
      responses.push({
        label: "403 跨源门",
        res: await a.get("/api/webrtc/ice", { headers: { "sec-fetch-site": "cross-site" } }),
      });

      fake.failNext = "banned";
      responses.push({ label: "403 账号封禁透传", res: await a.get("/api/webrtc/ice") });
      fake.failNext = "daily_quota";
      responses.push({ label: "429 worker 配额透传", res: await a.get("/api/webrtc/ice") });
      fake.failNext = "unavailable";
      responses.push({ label: "503 worker 不可用归一", res: await a.get("/api/webrtc/ice") });

      // 400：清空 username（会话与账号列都拿不到）→ 本路由校验分支
      await t.pool.query(`UPDATE "user" SET username = NULL WHERE username = $1`, [USER_A]);
      responses.push({ label: "400 无可用用户名", res: await a.get("/api/webrtc/ice") });

      // 桶已占满（5/5）：下一次 = 限流 429
      const limited = await a.get("/api/webrtc/ice");
      expect(limited.status).toBe(429);
      expect(asRecord(limited.body).code).toBe("E_RATE_LIMITED");
      responses.push({ label: "429 按用户限流", res: limited });

      expect(responses.map(({ res }) => res.status)).toEqual([200, 401, 403, 403, 429, 503, 400, 429]);
      for (const { label, res } of responses) {
        expect(res.headers.get("cache-control"), label).toBe("no-store");
      }
    });
  });
});
