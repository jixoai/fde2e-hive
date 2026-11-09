import { afterAll, beforeAll, beforeEach, describe, expect, it } from "vitest";
import {
  adminRequest,
  createTestContext,
  pluginRequest,
  resetTunnelDatabase,
  type TestContext,
} from "./helpers.ts";

const USER = { userId: "user-plugin", username: "chanuser", actorId: "user-plugin" };

let ctx: TestContext;
let channelId = "";
let channelToken = "";
let proxyName = "";
let subdomain = "";

beforeAll(() => {
  ctx = createTestContext();
});

beforeEach(async () => {
  await resetTunnelDatabase(ctx.pool);
  ctx.siteWorker.upserts.length = 0;
  const response = await adminRequest(ctx, "POST", "/api/channels", {
    ...USER,
    slug: "app",
    targetHost: "127.0.0.1",
    targetPort: 8788,
  });
  expect(response.status).toBe(201);
  const body = (await response.json()) as Record<string, unknown>;
  const channel = body.channel as Record<string, unknown>;
  channelId = String(channel.id);
  channelToken = String(body.token);
  proxyName = String(channel.proxyName);
  subdomain = String(channel.subdomain);
});

afterAll(async () => {
  await ctx.close();
});

function loginContent(overrides: Record<string, unknown> = {}) {
  return {
    version: "0.62.1",
    hostname: "test-host",
    os: "darwin",
    arch: "arm64",
    user: proxyName,
    privilege_key: "client-derived-key",
    timestamp: Math.floor(Date.now() / 1000),
    run_id: "",
    client_id: "",
    metas: { channelId, channelToken },
    client_address: "203.0.113.9:12345",
    ...overrides,
  };
}

function newProxyContent(overrides: Record<string, unknown> = {}) {
  return {
    user: { user: proxyName, metas: { channelId, channelToken }, run_id: "run-1" },
    proxy_name: proxyName,
    proxy_type: "http",
    subdomain,
    custom_domains: [],
    ...overrides,
  };
}

describe("frps plugin · Login", () => {
  it("合法通道：放行（frps 空 token，认证由 plugin 完成）", async () => {
    const response = await pluginRequest(ctx, "Login", loginContent());
    expect(response.status).toBe(200);
    const body = (await response.json()) as Record<string, unknown>;
    expect(body.reject).toBe(false);
    expect(body.unchange).toBe(true);
  });

  it("通道令牌错误 → reject，审计落 tunnel.plugin.reject", async () => {
    const response = await pluginRequest(
      ctx,
      "Login",
      loginContent({ metas: { channelId, channelToken: "bad-token" } }),
    );
    expect(response.status).toBe(200);
    const body = (await response.json()) as Record<string, unknown>;
    expect(body.reject).toBe(true);
    expect(body.reject_reason).toBe("invalid channel token");
    const events = await ctx.pool.query<{ n: number }>(
      `SELECT count(*)::int AS n FROM tunnel_events WHERE type = 'tunnel.plugin.reject' AND meta->>'reason' = 'invalid channel token'`,
    );
    expect(events.rows[0]?.n).toBe(1);
  });

  it("缺 channelId/channelToken → reject", async () => {
    const body = (await (
      await pluginRequest(ctx, "Login", loginContent({ metas: {} }))
    ).json()) as Record<string, unknown>;
    expect(body.reject).toBe(true);
    expect(body.reject_reason).toBe("missing channel credentials");
  });

  it("通道吊销后 → reject channel inactive", async () => {
    expect((await adminRequest(ctx, "DELETE", `/api/channels/${channelId}`, {})).status).toBe(200);
    const body = (await (await pluginRequest(ctx, "Login", loginContent())).json()) as Record<
      string,
      unknown
    >;
    expect(body.reject).toBe(true);
    expect(body.reject_reason).toBe("channel inactive");
  });

  it("通道过期后 → reject channel expired", async () => {
    await ctx.pool.query(
      `UPDATE tunnel_channels SET expires_at = now() - interval '1 minute' WHERE id = $1`,
      [channelId],
    );
    const body = (await (await pluginRequest(ctx, "Login", loginContent())).json()) as Record<
      string,
      unknown
    >;
    expect(body.reject).toBe(true);
    expect(body.reject_reason).toBe("channel expired");
  });

  it("plugin 路径秘密段错误 → 404", async () => {
    const response = await pluginRequest(ctx, "Login", loginContent(), { secret: "wrong-secret" });
    expect(response.status).toBe(404);
  });
});

describe("frps plugin · NewProxy", () => {
  it("合法 proxy → 放行", async () => {
    const body = (await (await pluginRequest(ctx, "NewProxy", newProxyContent())).json()) as Record<
      string,
      unknown
    >;
    expect(body.reject).toBe(false);
    expect(body.unchange).toBe(true);
  });

  it("proxy 名/subdomain 不匹配 → reject", async () => {
    const wrongName = (await (
      await pluginRequest(ctx, "NewProxy", newProxyContent({ proxy_name: "tunnel-other" }))
    ).json()) as Record<string, unknown>;
    expect(wrongName.reject).toBe(true);
    expect(wrongName.reject_reason).toBe("proxy name mismatch");

    const wrongSubdomain = (await (
      await pluginRequest(ctx, "NewProxy", newProxyContent({ subdomain: "web-other" }))
    ).json()) as Record<string, unknown>;
    expect(wrongSubdomain.reject).toBe(true);
    expect(wrongSubdomain.reject_reason).toBe("subdomain mismatch");
  });

  it("custom_domains 模式 → reject（只允许 subdomain）", async () => {
    const body = (await (
      await pluginRequest(
        ctx,
        "NewProxy",
        newProxyContent({ custom_domains: ["app-chanuser.site.fde2e.com"] }),
      )
    ).json()) as Record<string, unknown>;
    expect(body.reject).toBe(true);
    expect(body.reject_reason).toBe("custom_domains not allowed");
  });

  it("非 http proxy → reject", async () => {
    const body = (await (
      await pluginRequest(ctx, "NewProxy", newProxyContent({ proxy_type: "tcp" }))
    ).json()) as Record<string, unknown>;
    expect(body.reject).toBe(true);
    expect(body.reject_reason).toBe("proxy type must be http");
  });
});
