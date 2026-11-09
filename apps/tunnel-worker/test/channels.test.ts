import { afterAll, beforeAll, beforeEach, describe, expect, it } from "vitest";
import { reapExpiredChannels } from "../src/domain/channels.ts";
import {
  adminRequest,
  createTestContext,
  resetTunnelDatabase,
  type TestContext,
  TEST_SERVICE_SECRET,
  TEST_SITE_WORKER_SECRET,
} from "./helpers.ts";

const USER = { userId: "user-1", username: "zhangsan", actorId: "user-1" };

let ctx: TestContext;

beforeAll(() => {
  ctx = createTestContext();
});

beforeEach(async () => {
  await resetTunnelDatabase(ctx.pool);
  ctx.siteWorker.routes.clear();
  ctx.siteWorker.upserts.length = 0;
  ctx.siteWorker.revokes.length = 0;
  ctx.siteWorker.failNextUpsert = null;
  ctx.siteWorker.failNextRevoke = false;
});

afterAll(async () => {
  await ctx.close();
});

async function create(body: Record<string, unknown> = {}) {
  return adminRequest(ctx, "POST", "/api/channels", {
    ...USER,
    slug: "app",
    targetHost: "127.0.0.1",
    targetPort: 8788,
    ...body,
  });
}

async function jsonOf(response: Response): Promise<Record<string, unknown>> {
  return (await response.json()) as Record<string, unknown>;
}

describe("通道创建（模型/路由/令牌/审计）", () => {
  it("创建成功：active 行 + channel 路由 + 一次性令牌 + 审计；库内只存哈希", async () => {
    const response = await create();
    expect(response.status).toBe(201);
    const body = await jsonOf(response);
    const channel = body.channel as Record<string, unknown>;
    const token = body.token as string;
    expect(channel.fqdn).toBe("app-zhangsan.site.fde2e.com");
    expect(channel.subdomain).toBe("app-zhangsan");
    expect(channel.proxyName).toBe(`tunnel-${String(channel.id)}`);
    expect(channel.status).toBe("active");
    expect(token).toMatch(/^[A-Za-z0-9_-]{40,}$/);

    expect(ctx.siteWorker.upserts.at(-1)).toMatchObject({
      host: "app-zhangsan.site.fde2e.com",
      targetKind: "channel",
      target: "http://127.0.0.1:18080",
      domainId: channel.id,
    });

    const row = await ctx.pool.query<{ tokenHash: string; token: string }>(
      `SELECT token_hash AS "tokenHash", token_hash AS token FROM tunnel_channels WHERE id = $1`,
      [channel.id],
    );
    expect(row.rows[0]?.tokenHash).not.toBe(token);
    expect(row.rows[0]?.tokenHash).toMatch(/^[0-9a-f]{64}$/);

    const event = await ctx.pool.query<{ n: number }>(
      `SELECT count(*)::int AS n FROM tunnel_events WHERE type = 'tunnel.channel.create' AND channel_id = $1`,
      [channel.id],
    );
    expect(event.rows[0]?.n).toBe(1);
  });

  it("同用户同 slug 重复创建 → 409 E_TUNNEL_CONFLICT，不产生第二条", async () => {
    expect((await create()).status).toBe(201);
    const second = await create();
    expect(second.status).toBe(409);
    expect((await jsonOf(second)).code).toBe("E_TUNNEL_CONFLICT");
    const count = await ctx.pool.query<{ n: string }>("SELECT count(*)::text AS n FROM tunnel_channels");
    expect(count.rows[0]?.n).toBe("1");
  });

  it("网关冲突 → 409 且通道行回滚", async () => {
    ctx.siteWorker.failNextUpsert = "conflict";
    const response = await create();
    expect(response.status).toBe(409);
    expect((await jsonOf(response)).code).toBe("E_TUNNEL_CONFLICT");
    const count = await ctx.pool.query<{ n: string }>("SELECT count(*)::text AS n FROM tunnel_channels");
    expect(count.rows[0]?.n).toBe("0");
  });

  it("网关不可达 → 503 且通道行回滚", async () => {
    ctx.siteWorker.failNextUpsert = "unavailable";
    const response = await create();
    expect(response.status).toBe(503);
    const count = await ctx.pool.query<{ n: string }>("SELECT count(*)::text AS n FROM tunnel_channels");
    expect(count.rows[0]?.n).toBe("0");
  });

  it("参数校验：非法 slug/host/port/username → 400", async () => {
    expect((await create({ slug: "unknown" })).status).toBe(400);
    expect((await create({ targetHost: "http://127.0.0.1" })).status).toBe(400);
    expect((await create({ targetHost: "127.0.0.1:8080" })).status).toBe(400);
    expect((await create({ targetPort: 0 })).status).toBe(400);
    expect((await create({ targetPort: 70_000 })).status).toBe(400);
    expect((await create({ username: "Tunnel" })).status).toBe(400);
    const count = await ctx.pool.query<{ n: string }>("SELECT count(*)::text AS n FROM tunnel_channels");
    expect(count.rows[0]?.n).toBe("0");
  });
});

describe("服务令牌鉴权", () => {
  it("无签名/错签名/过期 → 401 且不写", async () => {
    const noSign = await ctx.app.request("http://127.0.0.1:15470/api/channels", {
      method: "GET",
    });
    expect(noSign.status).toBe(401);
    const wrong = await adminRequest(ctx, "POST", "/api/channels", USER, {
      secret: TEST_SITE_WORKER_SECRET,
    });
    expect(wrong.status).toBe(401);
    const expired = await adminRequest(ctx, "POST", "/api/channels", USER, {
      timestampMs: Date.now() - 10 * 60_000,
    });
    expect(expired.status).toBe(401);
    const count = await ctx.pool.query<{ n: string }>("SELECT count(*)::text AS n FROM tunnel_channels");
    expect(count.rows[0]?.n).toBe("0");
  });

  it("服务密钥缺失 → 503", async () => {
    const noSecret = createTestContext({ serviceSecret: null });
    try {
      const response = await adminRequest(noSecret, "GET", "/api/channels?all=true");
      expect(response.status).toBe(503);
      expect((await jsonOf(response)).code).toBe("E_UNAVAILABLE");
    } finally {
      await noSecret.close();
    }
  });

  it("合法签名可创建", async () => {
    expect((await create()).status).toBe(201);
  });
});

describe("列表/吊销/过期", () => {
  it("列表：userId 过滤、all=true、status 过滤", async () => {
    const first = await create({ username: "zhangsan" });
    expect(first.status).toBe(201);
    expect((await create({ username: "lisi", slug: "web" })).status).toBe(201);

    const own = await adminRequest(ctx, "GET", "/api/channels?userId=user-1");
    expect(own.status).toBe(200);
    expect(((await jsonOf(own)).items as unknown[]).length).toBe(2);
    const other = await adminRequest(ctx, "GET", "/api/channels?userId=user-2");
    expect(((await jsonOf(other)).items as unknown[]).length).toBe(0);
    const all = await adminRequest(ctx, "GET", "/api/channels?all=true");
    expect(((await jsonOf(all)).items as unknown[]).length).toBe(2);
    const active = await adminRequest(ctx, "GET", "/api/channels?userId=user-1&status=active");
    expect(((await jsonOf(active)).items as unknown[]).length).toBe(2);
  });

  it("吊销：route 吊销 + 状态/事件；重复吊销幂等；未知 404", async () => {
    const created = await jsonOf(await create());
    const id = String((created.channel as Record<string, unknown>).id);

    const revoked = await adminRequest(ctx, "DELETE", `/api/channels/${id}`, { actorId: "user-1" });
    expect(revoked.status).toBe(200);
    const body = await jsonOf(revoked);
    expect(body.revoked).toBe(true);
    expect((body.channel as Record<string, unknown>).status).toBe("revoked");
    expect(ctx.siteWorker.revokes).toContain("app-zhangsan.site.fde2e.com");

    const again = await adminRequest(ctx, "DELETE", `/api/channels/${id}`, { actorId: "user-1" });
    expect(again.status).toBe(200);
    expect((await jsonOf(again)).revoked).toBe(false);
    const events = await ctx.pool.query<{ n: number }>(
      `SELECT count(*)::int AS n FROM tunnel_events WHERE type = 'tunnel.channel.revoke'`,
    );
    expect(events.rows[0]?.n).toBe(1);

    const unknown = await adminRequest(ctx, "DELETE", "/api/channels/00000000-0000-4000-8000-000000000000", {});
    expect(unknown.status).toBe(404);
  });

  it("过期回收：先吊销路由，再置 expired + 审计", async () => {
    const created = await jsonOf(await create());
    const id = String((created.channel as Record<string, unknown>).id);
    await ctx.pool.query(
      `UPDATE tunnel_channels SET expires_at = now() - interval '1 hour' WHERE id = $1`,
      [id],
    );

    const expired = await reapExpiredChannels(ctx.deps);
    expect(expired).toBe(1);
    expect(ctx.siteWorker.revokes).toContain("app-zhangsan.site.fde2e.com");
    const row = await ctx.pool.query<{ status: string }>(
      "SELECT status FROM tunnel_channels WHERE id = $1",
      [id],
    );
    expect(row.rows[0]?.status).toBe("expired");
    const events = await ctx.pool.query<{ n: number }>(
      "SELECT count(*)::int AS n FROM tunnel_events WHERE type = 'tunnel.channel.expire'",
    );
    expect(events.rows[0]?.n).toBe(1);
  });

  it("过期回收时 route 吊销失败 → 保留 active 等重试", async () => {
    const created = await jsonOf(await create());
    const id = String((created.channel as Record<string, unknown>).id);
    await ctx.pool.query(
      `UPDATE tunnel_channels SET expires_at = now() - interval '1 hour' WHERE id = $1`,
      [id],
    );
    ctx.siteWorker.failNextRevoke = true;
    expect(await reapExpiredChannels(ctx.deps)).toBe(0);
    const row = await ctx.pool.query<{ status: string }>(
      "SELECT status FROM tunnel_channels WHERE id = $1",
      [id],
    );
    expect(row.rows[0]?.status).toBe("active");
  });
});

describe("配额（独立上下文严格上限）", () => {
  it("active 上限：第 N+1 个 409 E_TUNNEL_QUOTA，不建路由", async () => {
    const quotaCtx = createTestContext({ maxActiveChannels: 2, dailyCreateLimit: 100 });
    try {
      await resetTunnelDatabase(quotaCtx.pool);
      quotaCtx.siteWorker.upserts.length = 0;
      const first = await adminRequest(quotaCtx, "POST", "/api/channels", { ...USER, slug: "app", targetHost: "127.0.0.1", targetPort: 8788 });
      const second = await adminRequest(quotaCtx, "POST", "/api/channels", { ...USER, slug: "web", targetHost: "127.0.0.1", targetPort: 8788 });
      expect(first.status).toBe(201);
      expect(second.status).toBe(201);
      const third = await adminRequest(quotaCtx, "POST", "/api/channels", { ...USER, slug: "docs", targetHost: "127.0.0.1", targetPort: 8788 });
      expect(third.status).toBe(409);
      const body = (await third.json()) as Record<string, unknown>;
      expect(body.code).toBe("E_TUNNEL_QUOTA");
      expect(body.quota).toBe("active");
      expect(body.limit).toBe(2);
      expect(quotaCtx.siteWorker.upserts.length).toBe(2);
      const count = await quotaCtx.pool.query<{ n: string }>("SELECT count(*)::text AS n FROM tunnel_channels");
      expect(count.rows[0]?.n).toBe("2");
    } finally {
      await quotaCtx.close();
    }
  });

  it("日创建上限：revoke 后 active 释放但 24h 创建数仍受限", async () => {
    const quotaCtx = createTestContext({ maxActiveChannels: 5, dailyCreateLimit: 2 });
    try {
      await resetTunnelDatabase(quotaCtx.pool);
      quotaCtx.siteWorker.upserts.length = 0;
      const first = (await (await adminRequest(quotaCtx, "POST", "/api/channels", { ...USER, slug: "app", targetHost: "127.0.0.1", targetPort: 8788 })).json()) as Record<string, unknown>;
      const second = (await (await adminRequest(quotaCtx, "POST", "/api/channels", { ...USER, slug: "web", targetHost: "127.0.0.1", targetPort: 8788 })).json()) as Record<string, unknown>;
      const firstId = String((first.channel as Record<string, unknown>).id);
      const secondId = String((second.channel as Record<string, unknown>).id);
      expect((await adminRequest(quotaCtx, "DELETE", `/api/channels/${firstId}`, {})).status).toBe(200);
      expect((await adminRequest(quotaCtx, "DELETE", `/api/channels/${secondId}`, {})).status).toBe(200);
      const third = await adminRequest(quotaCtx, "POST", "/api/channels", { ...USER, slug: "docs", targetHost: "127.0.0.1", targetPort: 8788 });
      expect(third.status).toBe(409);
      const body = (await third.json()) as Record<string, unknown>;
      expect(body.quota).toBe("daily");
      expect(body.limit).toBe(2);
    } finally {
      await quotaCtx.close();
    }
  });
});

describe("健康", () => {
  it("healthz 200", async () => {
    const response = await ctx.app.request("http://127.0.0.1:15470/healthz");
    expect(response.status).toBe(200);
    expect(await response.json()).toEqual({ ok: true });
  });
});

// 让未使用的常量在类型检查中保持明确意图（测试密钥来源）
void TEST_SERVICE_SECRET;
