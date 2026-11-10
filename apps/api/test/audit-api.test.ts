import { describe, expect, it } from "vitest";
import {
  asArray,
  asRecord,
  createAdminAccount,
  createTestApp,
  loginAs,
  resetTestDatabase,
  testConfig,
  TestClient,
  type TestApp,
} from "./helpers.ts";

/**
 * change hive-console-redesign G3.1：审计读面 `GET /api/audit`
 * （specs/audit-log；隔离库跑：TEST_DATABASE_URL=…/hive_test_audit）。
 *
 * 覆盖矩阵：
 * - 普通用户只见本人事件；admin `all=1` 全站（含 system actor=null）；
 * - 非 admin `all=1` → 403（不泄漏全站总数）；未登录 401；
 * - meta 读取侧白名单脱敏（伪造 token/密码/嵌套 secret 哨兵不得回传）；
 * - 分页（page/pageSize≤100）与筛选（type 前缀 / since / until）、非法参数 400；
 * - 按用户限流 429 + Retry-After；全部响应 no-store；
 * - 读操作不写新审计（事件数不变）；
 * - 令牌 scope：audit:read 门（缺 scope 403 E_TOKEN_SCOPE）。
 */

const PASSWORD = "{{SECRET_a8m2xk4q}}";

type Harness = {
  t: TestApp;
  member: TestClient;
  other: TestClient;
  admin: TestClient;
  memberId: string;
  otherId: string;
  adminId: string;
};

async function registerMember(
  t: TestApp,
  username: string,
  ip: string,
): Promise<{ id: string; client: TestClient }> {
  const client = new TestClient(t.app, { ip });
  const registered = await client.post("/api/auth/register/open", {
    username,
    password: PASSWORD,
  });
  expect(registered.status).toBe(200);
  expect((await loginAs(client, username, PASSWORD, { ip })).status).toBe(200);
  return { id: String(asRecord(asRecord(registered.body).account).id), client };
}

/** 每个用例独立 app / 限流桶 / 账号；登录产生的审计先清空，用例只读自己插入的事件 */
async function withHarness(
  limit: number,
  body: (harness: Harness) => Promise<void>,
): Promise<void> {
  const t = await createTestApp({
    rateLimits: { ...testConfig().rateLimits, auditReadPerUser: { limit, windowMs: 60_000 } },
  });
  try {
    await resetTestDatabase(t.pool);
    const member = await registerMember(t, "auditmember", "10.66.0.2");
    const other = await registerMember(t, "auditother", "10.66.0.3");
    const admin = await createAdminAccount(t, "auditadmin");
    const adminClient = new TestClient(t.app, { ip: "10.66.0.4" });
    expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
    await t.pool.query("DELETE FROM auth_events");
    await body({
      t,
      member: member.client,
      other: other.client,
      admin: adminClient,
      memberId: member.id,
      otherId: other.id,
      adminId: admin.id,
    });
  } finally {
    await t.close();
  }
}

type InsertEventInput = {
  userId: string | null;
  type?: string;
  meta?: Record<string, unknown>;
  createdAt?: Date;
  ip?: string;
};

async function insertEvent(t: TestApp, input: InsertEventInput): Promise<string> {
  const rows = await t.pool.query<{ id: string }>(
    `INSERT INTO auth_events (user_id, type, ip, meta, created_at)
     VALUES ($1, $2, $3, $4, $5) RETURNING id::text AS id`,
    [
      input.userId,
      input.type ?? "login.ok",
      input.ip ?? "203.0.113.9",
      JSON.stringify(input.meta ?? {}),
      input.createdAt ?? new Date(),
    ],
  );
  return String(rows.rows[0]?.id);
}

async function eventCount(t: TestApp): Promise<number> {
  const rows = await t.pool.query<{ n: number }>("SELECT count(*)::int AS n FROM auth_events");
  return rows.rows[0]?.n ?? 0;
}

describe("GET /api/audit：作用域与权限", () => {
  it("普通用户只见本人事件（时间倒序，actor 为本人）", async () => {
    await withHarness(60, async ({ t, member, memberId, otherId }) => {
      await insertEvent(t, { userId: memberId, type: "domain.apply", meta: { fqdn: "a.site.fde2e.com" } });
      await insertEvent(t, { userId: otherId, type: "domain.apply", meta: { fqdn: "b.site.fde2e.com" } });
      await insertEvent(t, {
        userId: memberId,
        type: "token.create",
        meta: { tokenId: "tok-1", name: "ci" },
      });

      const res = await member.get("/api/audit");
      expect(res.status).toBe(200);
      expect(res.headers.get("cache-control")).toBe("no-store");
      const body = asRecord(res.body);
      expect(body.total).toBe(2);
      const items = asArray(body.items);
      expect(items).toHaveLength(2);
      for (const item of items) {
        expect(asRecord(item.actor).id).toBe(memberId);
        expect(asRecord(item.actor).username).toBe("auditmember");
      }
      // 后插入的 token.create 在前（created_at DESC, id DESC）
      expect(items[0]?.type).toBe("token.create");
      expect(items[1]?.type).toBe("domain.apply");
    });
  });

  it("admin 默认仅本人；all=1 全站（含 system actor=null）", async () => {
    await withHarness(60, async ({ t, admin, adminId, memberId }) => {
      await insertEvent(t, { userId: adminId, type: "settings.update" });
      await insertEvent(t, { userId: memberId, type: "login.ok" });
      await insertEvent(t, { userId: null, type: "login.fail", meta: { reason: "bad_password" } });

      const own = await admin.get("/api/audit");
      expect(own.status).toBe(200);
      expect(asRecord(own.body).total).toBe(1);

      const all = await admin.get("/api/audit?all=1");
      expect(all.status).toBe(200);
      expect(asRecord(all.body).total).toBe(3);
      const systemEvent = asArray(asRecord(all.body).items).find((item) => item.type === "login.fail");
      expect(systemEvent?.actor).toBeNull();
    });
  });

  it("非 admin all=1 → 403 E_FORBIDDEN（不泄漏全站数据）；未登录 401", async () => {
    await withHarness(60, async ({ t, member, memberId, otherId }) => {
      await insertEvent(t, { userId: memberId, type: "login.ok" });
      await insertEvent(t, { userId: otherId, type: "login.ok" });

      const denied = await member.get("/api/audit?all=1");
      expect(denied.status).toBe(403);
      expect(asRecord(denied.body).code).toBe("E_FORBIDDEN");
      expect(denied.headers.get("cache-control")).toBe("no-store");
      expect(JSON.stringify(denied.body)).not.toContain("auditother");

      const anonymous = new TestClient(t.app, { ip: "10.66.9.9" });
      expect((await anonymous.get("/api/audit")).status).toBe(401);
    });
  });
});

describe("GET /api/audit：meta 脱敏与只读", () => {
  it("伪造 token/密码/嵌套 secret 的 meta 不得回传（白名单过滤）", async () => {
    await withHarness(60, async ({ t, member, memberId }) => {
      const sentinels = {
        password: "SENTINEL_PASSWORD_9f2a",
        token: "SENTINEL_TOKEN_71bc",
        accessToken: "SENTINEL_ACCESS_TOKEN_d4e5",
        secret: "SENTINEL_SECRET_88aa",
        cookie: "SENTINEL_COOKIE_cc01",
      };
      await insertEvent(t, {
        userId: memberId,
        type: "login.ok",
        meta: {
          reason: "test-redaction",
          username: "auditmember",
          password: sentinels.password,
          token: sentinels.token,
          accessToken: sentinels.accessToken,
          nested: { secret: sentinels.secret, reason: "nested-safe-but-not-allowlisted-top" },
          items: [{ cookie: sentinels.cookie }],
        },
      });

      const res = await member.get("/api/audit");
      expect(res.status).toBe(200);
      const text = JSON.stringify(res.body);
      for (const sentinel of Object.values(sentinels)) {
        expect(text).not.toContain(sentinel);
      }
      expect(text).not.toContain("nested-safe-but-not-allowlisted-top");
      const meta = asRecord(asArray(asRecord(res.body).items)[0]?.meta);
      expect(meta.reason).toBe("test-redaction");
      expect(meta.username).toBe("auditmember");
      expect(meta.password).toBeUndefined();
      expect(meta.token).toBeUndefined();
      expect(meta.accessToken).toBeUndefined();
      expect(meta.nested).toBeUndefined();
    });
  });

  it("读操作不写新审计（事件数不变）且响应 no-store", async () => {
    await withHarness(60, async ({ t, member, memberId }) => {
      await insertEvent(t, { userId: memberId, type: "login.ok" });
      const before = await eventCount(t);
      const first = await member.get("/api/audit");
      const second = await member.get("/api/audit?pageSize=1");
      expect(first.status).toBe(200);
      expect(second.status).toBe(200);
      expect(first.headers.get("cache-control")).toBe("no-store");
      expect(await eventCount(t)).toBe(before);
    });
  });
});

describe("GET /api/audit：分页与筛选", () => {
  it("page/pageSize、type 前缀、since/until 与非法参数", async () => {
    await withHarness(60, async ({ t, member, memberId }) => {
      const base = Date.parse("2026-11-01T00:00:00.000Z");
      // 25 条 domain.apply（每分钟一条）＋ 3 条 token.create
      for (let index = 0; index < 25; index += 1) {
        await insertEvent(t, {
          userId: memberId,
          type: "domain.apply",
          createdAt: new Date(base + index * 60_000),
          meta: { fqdn: `d${index}.site.fde2e.com` },
        });
      }
      for (let index = 0; index < 3; index += 1) {
        await insertEvent(t, {
          userId: memberId,
          type: "token.create",
          createdAt: new Date(base + 30 * 60_000 + index * 1000),
          meta: { tokenId: `tok-${index}` },
        });
      }

      const page2 = await member.get("/api/audit?page=2&pageSize=10");
      expect(page2.status).toBe(200);
      expect(asRecord(page2.body).total).toBe(28);
      expect(asArray(asRecord(page2.body).items)).toHaveLength(10);

      const domainOnly = await member.get("/api/audit?type=domain");
      expect(domainOnly.status).toBe(200);
      expect(asRecord(domainOnly.body).total).toBe(25);
      expect(asArray(asRecord(domainOnly.body).items).every((item) => item.type === "domain.apply")).toBe(true);

      const since = new Date(base + 20 * 60_000).toISOString();
      const until = new Date(base + 24 * 60_000).toISOString();
      const windowed = await member.get(
        `/api/audit?since=${encodeURIComponent(since)}&until=${encodeURIComponent(until)}`,
      );
      expect(windowed.status).toBe(200);
      expect(asRecord(windowed.body).total).toBe(5);

      for (const query of [
        "pageSize=101",
        "page=0",
        "page=abc",
        "type=login%25",
        "since=not-a-date",
        "all=2",
      ]) {
        const bad = await member.get(`/api/audit?${query}`);
        expect(bad.status, query).toBe(400);
        expect(asRecord(bad.body).code, query).toBe("E_VALIDATION");
      }

      const reversed = await member.get(
        `/api/audit?since=${encodeURIComponent(until)}&until=${encodeURIComponent(since)}`,
      );
      expect(reversed.status).toBe(400);
    });
  });
});

describe("GET /api/audit：限流与令牌 scope", () => {
  it("按用户限流：第 N+1 次 429 + Retry-After；他人桶不受影响", async () => {
    await withHarness(2, async ({ member, other }) => {
      expect((await member.get("/api/audit")).status).toBe(200);
      expect((await member.get("/api/audit")).status).toBe(200);
      const limited = await member.get("/api/audit");
      expect(limited.status).toBe(429);
      expect(asRecord(limited.body).code).toBe("E_RATE_LIMITED");
      expect(Number(limited.headers.get("retry-after"))).toBeGreaterThan(0);

      expect((await other.get("/api/audit")).status).toBe(200);
    });
  });

  it("令牌 scope：缺 audit:read → 403 E_TOKEN_SCOPE；带 audit:read → 200", async () => {
    await withHarness(60, async ({ t, member, memberId }) => {
      await insertEvent(t, { userId: memberId, type: "login.ok" });
      const restricted = await member.post("/api/tokens", {
        name: "no-audit",
        scopes: ["domains:read"],
      });
      expect(restricted.status).toBe(201);
      const restrictedToken = String(asRecord(restricted.body).token);

      const machine = new TestClient(t.app, { ip: "10.66.9.8", origin: null });
      const denied = await machine.get("/api/audit", {
        headers: { authorization: `Bearer ${restrictedToken}` },
      });
      expect(denied.status).toBe(403);
      expect(asRecord(denied.body).code).toBe("E_TOKEN_SCOPE");

      const allowedTokenRes = await member.post("/api/tokens", {
        name: "with-audit",
        scopes: ["audit:read"],
      });
      expect(allowedTokenRes.status).toBe(201);
      const allowed = await machine.get("/api/audit", {
        headers: { authorization: `Bearer ${String(asRecord(allowedTokenRes.body).token)}` },
      });
      expect(allowed.status).toBe(200);
      expect(asRecord(allowed.body).total).toBeGreaterThanOrEqual(1);
    });
  });
});

