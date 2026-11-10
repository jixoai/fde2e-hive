import { afterAll, beforeAll, describe, expect, it } from "vitest";
import {
  asArray,
  asRecord,
  createAdminAccount,
  createTestApp,
  loginAs,
  resetTestDatabase,
  TestClient,
  type ApiResult,
  type TestApp,
} from "./helpers.ts";

/**
 * change hive-cli §A：API 令牌后端能力（design §5.2；spec「API 令牌生命周期与安全」）。
 *
 * 覆盖矩阵（对应 tasks.md A1–A4 验收）：
 * - 迁移 0005 列面 / 哈希存储 / 插件默认口径；
 * - create 一次性回显、list 无 key、审计无明文（哨兵）；
 * - 过期上限夹逼（90 天边界）与引擎 maxExpiresIn=90d 硬校验；
 * - scope 白名单校验 + 受限 scope 令牌被 tokens 面拒绝（E_TOKEN_SCOPE）；
 * - 吊销立即生效 + 幂等 + 越权/未知 id 不泄露存在性；
 * - 令牌鉴权语义：Bearer/x-api-key、封禁 403 E_TOKEN_BANNED、强改密 403 E_PASSWORD_CHANGE_REQUIRED；
 * - admin 面/改密不开放给令牌（403 E_TOKEN_SCOPE + 审计）；
 * - 改密全吊销（401 + 库内清零 + 吊销事实审计）；
 * - 按用户限流 429；审计失败 fail-closed（5xx 且无残留 key）；引擎原生端点仍 404。
 */

let t: TestApp;
let adminClient: TestClient;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "tokadmin");
  adminClient = new TestClient(t.app, { ip: "10.91.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
});

afterAll(async () => {
  await t.close();
});

const PASSWORD = "Token-Test-Passw0rd!01";
const NEW_PASSWORD = "Token-Test-Passw0rd!02";

/** 注册普通账号（open 注册：mustChangePassword=false，可建令牌）；每个用例独立 IP 避开注册限流桶 */
async function registerMember(username: string, ip: string): Promise<{ id: string; client: TestClient }> {
  const client = new TestClient(t.app, { ip });
  const res = await client.post("/api/auth/register/open", { username, password: PASSWORD });
  expect(res.status).toBe(200);
  return { id: String(asRecord(asRecord(res.body).account).id), client };
}

function createToken(client: TestClient, body: Record<string, unknown>): Promise<ApiResult> {
  return client.post("/api/tokens", body);
}

function bearer(token: string): Record<string, string> {
  return { authorization: `Bearer ${token}` };
}

/** 机器客户端：无 cookie、无 Origin（模拟 CLI/agent 请求） */
function machineClient(ip = "10.91.9.1"): TestClient {
  return new TestClient(t.app, { ip, origin: null });
}

async function apiKeyCount(userId: string): Promise<number> {
  const rows = await t.pool.query<{ n: number }>(
    `SELECT count(*)::int AS n FROM apikey WHERE "referenceId" = $1`,
    [userId],
  );
  return rows.rows[0]?.n ?? 0;
}

describe("A1 迁移与插件接线", () => {
  it("0005_apikey.sql：表与列面＝引擎 generate 产出（哈希列存在、无明文列）", async () => {
    const cols = await t.pool.query<{ column_name: string }>(
      `SELECT column_name FROM information_schema.columns
       WHERE table_schema = 'public' AND table_name = 'apikey' ORDER BY ordinal_position`,
    );
    expect(cols.rows.map((row) => row.column_name)).toEqual([
      "id",
      "configId",
      "name",
      "start",
      "referenceId",
      "prefix",
      "key",
      "refillInterval",
      "refillAmount",
      "lastRefillAt",
      "enabled",
      "rateLimitEnabled",
      "rateLimitTimeWindow",
      "rateLimitMax",
      "requestCount",
      "remaining",
      "lastRequest",
      "expiresAt",
      "createdAt",
      "updatedAt",
      "permissions",
      "metadata",
    ]);
    const indexes = await t.pool.query<{ indexname: string }>(
      `SELECT indexname FROM pg_indexes WHERE schemaname = 'public' AND tablename = 'apikey' ORDER BY indexname`,
    );
    expect(indexes.rows.map((row) => row.indexname)).toEqual([
      "apikey_configId_idx",
      "apikey_key_idx",
      "apikey_pkey",
      "apikey_referenceId_idx",
    ]);
  });

  it("插件默认口径：未传 expiresIn → 30 天；超过 maxExpiresIn=90 天 → 引擎拒绝", async () => {
    const member = await registerMember("tokuser00", "10.91.1.0");
    const defaulted = await t.deps.auth.api.createApiKey({
      body: { userId: member.id, name: "engine-default" },
    });
    const defaultSpan = new Date(String(defaulted.expiresAt)).getTime() - Date.now();
    expect(defaultSpan).toBeGreaterThan(29.9 * 86_400_000);
    expect(defaultSpan).toBeLessThan(30.1 * 86_400_000);

    await expect(
      t.deps.auth.api.createApiKey({
        body: { userId: member.id, name: "engine-too-long", expiresIn: 90 * 86_400 + 60 },
      }),
    ).rejects.toMatchObject({ body: { code: "EXPIRES_IN_IS_TOO_LARGE" } });

    // 清理引擎直建的 key（保持后续计数断言干净）
    await t.pool.query(`DELETE FROM apikey WHERE "referenceId" = $1`, [member.id]);
    expect(await apiKeyCount(member.id)).toBe(0);
  });
});

describe("A2 创建 / 列表（一次性回显）", () => {
  it("create 仅一次回显；list 无 key；库内哈希；审计与响应面无明文（哨兵）", async () => {
    const member = await registerMember("tokuser01", "10.91.1.1");
    const created = await createToken(member.client, { name: "ci-deploy" });
    expect(created.status).toBe(201);
    // 响应含一次性凭据材料：绝不缓存
    expect(created.headers.get("cache-control")).toBe("no-store");
    const body = asRecord(created.body);
    const token = String(body.token);
    expect(token.startsWith("hive_")).toBe(true);
    expect(token.length).toBeGreaterThan(64);

    const apiKey = asRecord(body.apiKey);
    expect(apiKey.name).toBe("ci-deploy");
    expect(apiKey.id).toBeTruthy();
    expect(String(apiKey.start).startsWith("hive_")).toBe(true);
    // 未给 scopes → 首版「全权」默认集＝白名单全集
    expect(apiKey.scopes).toEqual([
      "account:read",
      "audit:read",
      "domains:read",
      "domains:write",
      "tunnels:read",
      "tunnels:write",
      "turn:read",
      "tokens:read",
      "tokens:write",
    ]);
    // 未给 expiresInDays → 30 天
    const span = new Date(String(apiKey.expiresAt)).getTime() - Date.now();
    expect(span).toBeGreaterThan(29.9 * 86_400_000);
    expect(span).toBeLessThan(30.1 * 86_400_000);
    expect(apiKey.lastRequest).toBeNull();

    // list：无 token/key 字段（SELECT 面恒定排除 key 列），序列化后不含明文
    const list = await member.client.get("/api/tokens");
    expect(list.status).toBe(200);
    const listBody = asRecord(list.body);
    expect(listBody.total).toBe(1);
    const item = asArray(listBody.items)[0] ?? {};
    expect(item.id).toBe(apiKey.id);
    expect(item.name).toBe("ci-deploy");
    expect(item.start).toBe(apiKey.start);
    expect("token" in item).toBe(false);
    expect("key" in item).toBe(false);
    expect(JSON.stringify(list.body)).not.toContain(token);

    // 库内哈希存储：不等于明文（引擎 defaultKeyHasher＝sha256 摘要，43 字符），
    // 且不含明文随机段（token 本体 `hive_<64字符>` 的随机部分）
    const row = await t.pool.query<{ key: string; start: string }>(
      `SELECT key, start FROM apikey WHERE id = $1`,
      [apiKey.id],
    );
    expect(row.rows[0]?.key).not.toBe(token);
    expect(row.rows[0]?.key.length).toBeGreaterThanOrEqual(40);
    expect(row.rows[0]?.key).not.toContain(token.replace(/^hive_/, ""));
    expect(JSON.stringify(row.rows[0])).not.toContain(token);
    expect(row.rows[0]?.start).toBe(apiKey.start);

    // 审计：token.create 事实行存在、meta 含元数据、全量审计面无明文
    const audit = await t.pool.query<{ meta: Record<string, unknown> }>(
      `SELECT meta FROM auth_events WHERE type = 'token.create' AND user_id = $1`,
      [member.id],
    );
    expect(audit.rowCount).toBe(1);
    expect(audit.rows[0]?.meta).toMatchObject({
      tokenId: apiKey.id,
      name: "ci-deploy",
      scopes: apiKey.scopes,
    });
    const allAudit = await t.pool.query(
      `SELECT type, meta::text AS meta, user_agent FROM auth_events WHERE user_id = $1`,
      [member.id],
    );
    expect(JSON.stringify(allAudit.rows)).not.toContain(token);
  });

  it("scope 白名单：非法 scope 400 且不建令牌；受限 scope 令牌访问 tokens 面 403 E_TOKEN_SCOPE", async () => {
    const member = await registerMember("tokuser02", "10.91.1.2");
    const invalid = await createToken(member.client, { name: "bad-scope", scopes: ["admin:*"] });
    expect(invalid.status).toBe(400);
    expect(asRecord(invalid.body).code).toBe("E_VALIDATION");
    expect(await apiKeyCount(member.id)).toBe(0);

    const empty = await createToken(member.client, { name: "empty-scope", scopes: [] });
    expect(empty.status).toBe(400);

    const created = await createToken(member.client, { name: "readonly", scopes: ["tunnels:read"] });
    expect(created.status).toBe(201);
    const body = asRecord(created.body);
    const token = String(body.token);
    expect(asRecord(body.apiKey).scopes).toEqual(["tunnels:read"]);

    const machine = machineClient("10.91.9.2");
    // 令牌可用的面：/api/auth/me（合成会话快照）
    expect((await machine.get("/api/auth/me", { headers: bearer(token) })).status).toBe(200);
    // tokens 面需要 tokens:read / tokens:write——受限 scope 令牌被拒
    const listWithToken = await machine.get("/api/tokens", { headers: bearer(token) });
    expect(listWithToken.status).toBe(403);
    expect(asRecord(listWithToken.body).code).toBe("E_TOKEN_SCOPE");
    const createWithToken = await machine.post("/api/tokens", { name: "x" }, { headers: bearer(token) });
    expect(createWithToken.status).toBe(403);
    expect(asRecord(createWithToken.body).code).toBe("E_TOKEN_SCOPE");
    // cookie 会话不受 scope 门影响（同一账号）
    expect((await member.client.get("/api/tokens")).status).toBe(200);
  });

  it("参数与过期上限：缺名/超长/365/91/0/小数 → 400；90 天边界通过", async () => {
    const member = await registerMember("tokuser03", "10.91.1.3");
    for (const body of [
      {},
      { name: "" },
      { name: "n".repeat(65) },
      { name: "x", expiresInDays: 365 },
      { name: "x", expiresInDays: 91 },
      { name: "x", expiresInDays: 0 },
      { name: "x", expiresInDays: 2.5 },
    ]) {
      const res = await createToken(member.client, body);
      expect(res.status).toBe(400);
      expect(asRecord(res.body).code).toBe("E_VALIDATION");
    }
    expect(await apiKeyCount(member.id)).toBe(0);

    const boundary = await createToken(member.client, { name: "max-90", expiresInDays: 90 });
    expect(boundary.status).toBe(201);
    const span = new Date(String(asRecord(asRecord(boundary.body).apiKey).expiresAt)).getTime() - Date.now();
    expect(span).toBeGreaterThan(89.9 * 86_400_000);
    expect(span).toBeLessThan(90.1 * 86_400_000);
  });
});

describe("A3 令牌作为认证凭据", () => {
  it("Bearer 与 x-api-key 双通道等价；无效/非 Bearer 凭据 401", async () => {
    const member = await registerMember("tokuser04", "10.91.1.4");
    const created = await createToken(member.client, { name: "dual" });
    const token = String(asRecord(created.body).token);
    const machine = machineClient("10.91.9.3");

    const viaBearer = await machine.get("/api/auth/me", { headers: bearer(token) });
    expect(viaBearer.status).toBe(200);
    expect(asRecord(asRecord(viaBearer.body).account).username).toBe("tokuser04");

    const viaHeader = await machine.get("/api/auth/me", { headers: { "x-api-key": token } });
    expect(viaHeader.status).toBe(200);

    // 全权令牌可访问 tokens 管理面（CLI `hive tokens list/revoke` 路径）
    const listAsToken = await machine.get("/api/tokens", { headers: bearer(token) });
    expect(listAsToken.status).toBe(200);
    expect(asRecord(listAsToken.body).total).toBe(1);

    const bogus = await machine.get("/api/auth/me", {
      headers: { authorization: "Bearer hive_totally-invalid-key" },
    });
    expect(bogus.status).toBe(401);
    expect(asRecord(bogus.body).code).toBe("E_UNAUTHENTICATED");

    // 非 Bearer 的 Authorization 不回落 x-api-key（凭据来源不混淆）
    const basic = await machine.get("/api/auth/me", {
      headers: { authorization: "Basic Zm9vOmJhcg==", "x-api-key": token },
    });
    expect(basic.status).toBe(401);
  });

  it("跨源门对令牌请求同样生效（Origin 白名单不变）", async () => {
    const member = await registerMember("tokuser05", "10.91.1.5");
    const created = await createToken(member.client, { name: "origin" });
    const token = String(asRecord(created.body).token);
    const machine = machineClient("10.91.9.4");
    const res = await machine.post(
      "/api/tokens",
      { name: "cross-origin" },
      { headers: bearer(token), origin: "http://evil.example" },
    );
    expect(res.status).toBe(403);
    expect(asRecord(res.body).code).toBe("E_ORIGIN_FORBIDDEN");
  });

  it("封禁 403 E_TOKEN_BANNED（即时、审计留痕、解禁即恢复）；强改密 403 E_PASSWORD_CHANGE_REQUIRED", async () => {
    const member = await registerMember("tokuser06", "10.91.1.6");
    const created = await createToken(member.client, { name: "ban-me" });
    const token = String(asRecord(created.body).token);
    const machine = machineClient("10.91.9.5");
    expect((await machine.get("/api/auth/me", { headers: bearer(token) })).status).toBe(200);

    // 强改密门（机器凭据不豁免）：注入引擎语义态 → 403
    await t.pool.query(`UPDATE "user" SET "mustChangePassword" = true WHERE id = $1`, [member.id]);
    const gated = await machine.get("/api/auth/me", { headers: bearer(token) });
    expect(gated.status).toBe(403);
    expect(asRecord(gated.body).code).toBe("E_PASSWORD_CHANGE_REQUIRED");
    await t.pool.query(`UPDATE "user" SET "mustChangePassword" = false WHERE id = $1`, [member.id]);

    // 封禁：验 key 侧权威裁决（令牌行保留，不依赖删行竞态）
    expect((await adminClient.post(`/api/admin/accounts/${member.id}/ban`, { reason: "令牌回归" })).status).toBe(200);
    const banned = await machine.get("/api/auth/me", { headers: bearer(token) });
    expect(banned.status).toBe(403);
    expect(asRecord(banned.body).code).toBe("E_TOKEN_BANNED");
    const denied = await t.pool.query(
      `SELECT meta FROM auth_events WHERE type = 'authz.denied' AND user_id = $1
       AND meta->>'reason' = 'token_banned'`,
      [member.id],
    );
    expect(denied.rowCount).toBe(1);

    // 解禁即时恢复（banExpires 语义由 isSessionBanned 统一裁决）
    expect((await adminClient.post(`/api/admin/accounts/${member.id}/unban`)).status).toBe(200);
    expect((await machine.get("/api/auth/me", { headers: bearer(token) })).status).toBe(200);
  });

  it("admin 面与改密不开放给令牌：403 E_TOKEN_SCOPE（拒绝事实入审计）", async () => {
    const adminCreated = await createToken(adminClient, { name: "admin-machine" });
    expect(adminCreated.status).toBe(201);
    const adminToken = String(asRecord(adminCreated.body).token);
    const machine = machineClient("10.91.9.6");
    const adminRes = await machine.get("/api/admin/accounts", { headers: bearer(adminToken) });
    expect(adminRes.status).toBe(403);
    expect(asRecord(adminRes.body).code).toBe("E_TOKEN_SCOPE");
    const denied = await t.pool.query(
      `SELECT meta FROM auth_events WHERE type = 'authz.denied' AND meta->>'reason' = 'token_not_allowed'`,
    );
    expect(denied.rowCount).toBeGreaterThanOrEqual(1);

    const member = await registerMember("tokuser07", "10.91.1.7");
    const memberToken = String(asRecord((await createToken(member.client, { name: "no-change" })).body).token);
    const change = await machine.post(
      "/api/auth/password",
      { oldPassword: PASSWORD, newPassword: NEW_PASSWORD },
      { headers: bearer(memberToken) },
    );
    expect(change.status).toBe(403);
    expect(asRecord(change.body).code).toBe("E_TOKEN_SCOPE");
  });
});

describe("A2/A4 吊销与改密全吊销", () => {
  it("吊销立即生效且幂等；越权/未知 id 一律 200 revoked:false（不泄露存在性）", async () => {
    const member = await registerMember("tokuser08", "10.91.1.8");
    const other = await registerMember("tokuser09", "10.91.1.9");
    const created = await createToken(member.client, { name: "to-revoke" });
    const body = asRecord(created.body);
    const token = String(body.token);
    const keyId = String(asRecord(body.apiKey).id);
    const machine = machineClient("10.91.9.7");
    expect((await machine.get("/api/auth/me", { headers: bearer(token) })).status).toBe(200);

    // 他人吊销：幂等成功语义（revoked:false），目标令牌仍有效
    const foreign = await other.client.delete(`/api/tokens/${keyId}`);
    expect(foreign.status).toBe(200);
    expect(asRecord(foreign.body).revoked).toBe(false);
    expect((await machine.get("/api/auth/me", { headers: bearer(token) })).status).toBe(200);

    // 属主吊销：立即 401；重复吊销幂等
    const revoked = await member.client.delete(`/api/tokens/${keyId}`);
    expect(revoked.status).toBe(200);
    expect(asRecord(revoked.body).revoked).toBe(true);
    expect(String(asRecord(asRecord(revoked.body).apiKey).id)).toBe(keyId);
    const after = await machine.get("/api/auth/me", { headers: bearer(token) });
    expect(after.status).toBe(401);
    expect(asRecord(after.body).code).toBe("E_UNAUTHENTICATED");
    const again = await member.client.delete(`/api/tokens/${keyId}`);
    expect(again.status).toBe(200);
    expect(asRecord(again.body).revoked).toBe(false);

    const unknown = await member.client.delete("/api/tokens/00000000-0000-4000-8000-000000000000");
    expect(unknown.status).toBe(200);
    expect(asRecord(unknown.body).revoked).toBe(false);

    const audit = await t.pool.query<{ meta: Record<string, unknown> }>(
      `SELECT meta FROM auth_events WHERE type = 'token.revoke' AND user_id = $1 ORDER BY id`,
      [member.id],
    );
    expect(audit.rowCount).toBe(3);
    expect(audit.rows.map((row) => row.meta.revoked)).toEqual([true, false, false]);
    // 吊销审计不含明文
    expect(JSON.stringify(audit.rows)).not.toContain(token);

    // 令牌凭据自吊销（CLI `hive tokens revoke`：以自身凭据吊销自身/其它令牌）
    const self = await createToken(member.client, { name: "self-revoke" });
    const selfBody = asRecord(self.body);
    const selfToken = String(selfBody.token);
    const selfId = String(asRecord(selfBody.apiKey).id);
    const selfRevoke = await machine.delete(`/api/tokens/${selfId}`, { headers: bearer(selfToken) });
    expect(selfRevoke.status).toBe(200);
    expect(asRecord(selfRevoke.body).revoked).toBe(true);
    expect((await machine.get("/api/auth/me", { headers: bearer(selfToken) })).status).toBe(401);
  });

  it("改密全吊销：旧令牌全部 401、库内清零、审计含吊销事实行（reason=password_change）", async () => {
    const member = await registerMember("tokuser10", "10.91.1.10");
    const a = await createToken(member.client, { name: "laptop" });
    const b = await createToken(member.client, { name: "ci" });
    const tokens = [String(asRecord(a.body).token), String(asRecord(b.body).token)];
    const machine = machineClient("10.91.9.8");
    for (const token of tokens) {
      expect((await machine.get("/api/auth/me", { headers: bearer(token) })).status).toBe(200);
    }

    const changed = await member.client.post("/api/auth/password", {
      oldPassword: PASSWORD,
      newPassword: NEW_PASSWORD,
    });
    expect(changed.status).toBe(200);

    for (const token of tokens) {
      const res = await machine.get("/api/auth/me", { headers: bearer(token) });
      expect(res.status).toBe(401);
    }
    expect(await apiKeyCount(member.id)).toBe(0);

    const changeAudit = await t.pool.query<{ meta: Record<string, unknown> }>(
      `SELECT meta FROM auth_events WHERE type = 'password.change' AND user_id = $1`,
      [member.id],
    );
    expect(changeAudit.rowCount).toBe(1);
    expect(changeAudit.rows[0]?.meta.revokedApiTokens).toBe(2);

    const revokeAudit = await t.pool.query<{ meta: Record<string, unknown> }>(
      `SELECT meta FROM auth_events WHERE type = 'token.revoke' AND user_id = $1
       AND meta->>'reason' = 'password_change'`,
      [member.id],
    );
    expect(revokeAudit.rowCount).toBe(1);
    expect((revokeAudit.rows[0]?.meta.tokenIds as unknown[]) ?? []).toHaveLength(2);
    expect(JSON.stringify(revokeAudit.rows)).not.toContain(tokens[0]);
  });
});

describe("A2 限流 / 审计 fail-closed / 原生端点", () => {
  it("令牌管理面按用户限流：超限 429 + Retry-After（与 cookie/令牌同桶）", async () => {
    const member = await registerMember("tokuser11", "10.91.1.11");
    const policy = t.deps.config.rateLimits.tokensManagePerUser;
    const previousLimit = policy.limit;
    policy.limit = 2;
    t.deps.limiter.reset();
    try {
      expect((await createToken(member.client, { name: "l1" })).status).toBe(201);
      expect((await createToken(member.client, { name: "l2" })).status).toBe(201);
      const third = await createToken(member.client, { name: "l3" });
      expect(third.status).toBe(429);
      expect(asRecord(third.body).code).toBe("E_RATE_LIMITED");
      expect(third.headers.get("retry-after")).toBeTruthy();
    } finally {
      policy.limit = previousLimit;
      t.deps.limiter.reset();
    }
  });

  it("创建审计失败 fail-closed：5xx 且无残留 key（可用的无审计令牌绝不落地）", async () => {
    const member = await registerMember("tokuser12", "10.91.1.12");
    await t.pool.query(
      `CREATE OR REPLACE FUNCTION fail_audit_insert_fn() RETURNS trigger AS $$
       BEGIN RAISE EXCEPTION 'induced audit failure'; END; $$ LANGUAGE plpgsql`,
    );
    await t.pool.query(
      `CREATE TRIGGER fail_audit_insert BEFORE INSERT ON auth_events FOR EACH ROW EXECUTE FUNCTION fail_audit_insert_fn()`,
    );
    let status = 0;
    let code: unknown;
    try {
      const res = await createToken(member.client, { name: "fail-audit" });
      status = res.status;
      code = asRecord(res.body).code;
    } finally {
      await t.pool.query(`DROP TRIGGER IF EXISTS fail_audit_insert ON auth_events`);
      await t.pool.query(`DROP FUNCTION IF EXISTS fail_audit_insert_fn()`);
    }
    expect(status).toBe(500);
    expect(code).toBe("E_INTERNAL");
    expect(await apiKeyCount(member.id)).toBe(0);
  });

  it("引擎原生端点仍不挂载：/api/auth/api-key/*、/api/auth/sign-up/email 一律 404（无回归）", async () => {
    const client = new TestClient(t.app, { ip: "10.91.2.1" });
    const probes: Array<["POST" | "GET", string, unknown]> = [
      ["POST", "/api/auth/api-key/create", { name: "native" }],
      ["POST", "/api/auth/api-key/verify", { key: "hive_x" }],
      ["GET", "/api/auth/api-key/list", undefined],
      ["POST", "/api/auth/sign-up/email", { email: "x@users.hive.internal" }],
    ];
    for (const [method, path, body] of probes) {
      const res = await client.request(method, path, { body });
      expect(res.status).toBe(404);
      expect(asRecord(res.body).code).toBe("E_NOT_FOUND");
    }
  });
});
