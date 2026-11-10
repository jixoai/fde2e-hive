import { createHash, randomBytes } from "node:crypto";
import { afterAll, beforeAll, beforeEach, describe, expect, it } from "vitest";
import {
  asArray,
  asRecord,
  createAdminAccount,
  createTestApp,
  FakeTunnelWorkerClient,
  loginAs,
  resetTestDatabase,
  TestClient,
  type ApiResult,
  type TestApp,
} from "./helpers.ts";

/**
 * change hive-cli tasks A6 先决件：`hive auth login` 全链（浏览器授权回环）＋两条薄路由。
 *
 * 覆盖矩阵：
 * - 授权签发（issue 模式）：会话必需、回环回跳地址白名单（防开放重定向）、state/challenge 校验、
 *   一次性 code（库内只存哈希）、审计无明文、限流；
 * - 换票（exchange 模式）：PKCE S256、一次性消费（重放 401）、封禁/强改密门、scope 固定集合、
 *   `Bearer` 可调 `/api/auth/me`、审计无明文、限流、no-store；
 * - 取消流：decision=deny → error=access_denied 且不签发；
 * - `GET /api/capabilities`：有效能力（含子账号继承标注）与令牌 scope 门；
 * - `GET /api/tunnels/:id`：属主/admin 可见；无权限统一 404；非法 id 404；令牌 scope 门。
 */

const PASSWORD = "Token-Test-Passw0rd!01";
const CLI_SCOPES = [
  "account:read",
  "audit:read",
  "domains:read",
  "domains:write",
  "tunnels:read",
  "tunnels:write",
  "turn:read",
  "tokens:read",
  "tokens:write",
];

let t: TestApp;
let tunnelWorker: FakeTunnelWorkerClient;
let adminClient: TestClient;
let adminId: string;

beforeAll(async () => {
  tunnelWorker = new FakeTunnelWorkerClient();
  t = await createTestApp({}, {}, {}, undefined, tunnelWorker);
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "cliadmin");
  adminId = admin.id;
  adminClient = new TestClient(t.app, { ip: "10.97.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
});

afterAll(async () => {
  await t.close();
});

beforeEach(() => {
  t.deps.limiter.reset();
});

let seq = 0;
async function registerMember(username: string, ip: string): Promise<{ id: string; client: TestClient }> {
  const client = new TestClient(t.app, { ip });
  const res = await client.post("/api/auth/register/open", {
    username,
    password: PASSWORD,
  });
  expect(res.status).toBe(200);
  return { id: String(asRecord(asRecord(res.body).account).id), client };
}

/** 机器客户端：无 cookie、无 Origin（模拟 CLI/agent 请求） */
let machineIp = 0;
function machineClient(): TestClient {
  machineIp += 1;
  return new TestClient(t.app, { ip: `10.97.9.${machineIp}`, origin: null });
}

function pkcePair(): { verifier: string; challenge: string } {
  const verifier = randomBytes(32).toString("base64url");
  const challenge = createHash("sha256").update(verifier).digest("base64url");
  return { verifier, challenge };
}

type AuthorizeOptions = {
  state?: string;
  redirectUri?: string | null;
  deviceName?: string | null;
  decision?: "approve" | "deny";
  codeChallenge?: string;
  method?: string;
};

function authorize(
  client: TestClient,
  options: AuthorizeOptions = {},
): Promise<ApiResult> {
  const pair = pkcePair();
  const body: Record<string, unknown> = {
    state: options.state ?? `state-${++seq}`,
    codeChallenge: options.codeChallenge ?? pair.challenge,
    method: options.method ?? "S256",
    redirectUri: options.redirectUri === undefined
      ? "http://127.0.0.1:51234/callback"
      : options.redirectUri,
  };
  if (options.deviceName !== undefined) body.deviceName = options.deviceName;
  if (options.decision !== undefined) body.decision = options.decision;
  return client.post("/api/cli/token", body);
}

function exchange(machine: TestClient, code: unknown, codeVerifier: string, extra: Record<string, unknown> = {}) {
  return machine.post("/api/cli/token", { code, codeVerifier, ...extra });
}

async function apiKeyCount(userId: string): Promise<number> {
  const rows = await t.pool.query<{ n: number }>(
    `SELECT count(*)::int AS n FROM apikey WHERE "referenceId" = $1`,
    [userId],
  );
  return rows.rows[0]?.n ?? 0;
}

async function authCodeCount(userId: string): Promise<number> {
  const rows = await t.pool.query<{ n: number }>(
    `SELECT count(*)::int AS n FROM cli_auth_codes WHERE user_id = $1`,
    [userId],
  );
  return rows.rows[0]?.n ?? 0;
}

describe("A：授权签发（issue 模式）", () => {
  it("会话批准 → 一次性 code（库内哈希）＋ state 回显＋ no-store＋审计无明文", async () => {
    const member = await registerMember("climember01", "10.97.1.1");
    const pair = pkcePair();
    const res = await authorize(member.client, {
      state: "state-abc",
      deviceName: "mac-studio",
      codeChallenge: pair.challenge,
    });
    expect(res.status).toBe(200);
    expect(res.headers.get("cache-control")).toBe("no-store");
    const body = asRecord(res.body);
    expect(body.decision).toBe("approve");
    expect(body.error).toBeNull();
    expect(body.state).toBe("state-abc");
    expect(body.redirectUri).toBe("http://127.0.0.1:51234/callback");
    const code = String(body.code);
    expect(code).toMatch(/^[A-Za-z0-9_-]{43}$/);
    const expiresAt = new Date(String(body.expiresAt)).getTime();
    expect(expiresAt).toBeGreaterThan(Date.now() + 4 * 60_000);
    expect(expiresAt).toBeLessThan(Date.now() + 6 * 60_000);

    // 库内只存 sha256(code)：明文绝不入库
    const rows = await t.pool.query<{ code_hash: string; user_id: string; device_name: string; scopes: string[] }>(
      `SELECT code_hash, user_id, device_name, scopes FROM cli_auth_codes WHERE user_id = $1`,
      [member.id],
    );
    expect(rows.rowCount).toBe(1);
    expect(rows.rows[0]?.code_hash).toBe(createHash("sha256").update(code).digest("hex"));
    expect(rows.rows[0]?.code_hash).not.toBe(code);
    expect(rows.rows[0]?.device_name).toBe("mac-studio");
    expect(rows.rows[0]?.scopes).toEqual(CLI_SCOPES);

    // 审计：cli.authorize 事实行无 code 明文/哈希
    const audit = await t.pool.query(`SELECT type, meta::text AS meta FROM auth_events WHERE user_id = $1`, [
      member.id,
    ]);
    const serialized = JSON.stringify(audit.rows);
    expect(serialized).toContain("cli.authorize");
    expect(serialized).not.toContain(code);
    expect(serialized).not.toContain(rows.rows[0]?.code_hash ?? "");
  });

  it("匿名不可签发（无会话 401）；API 令牌也不能替代浏览器会话", async () => {
    const machine = machineClient();
    const anon = await authorize(machine);
    expect(anon.status).toBe(401);
    expect(asRecord(anon.body).code).toBe("E_UNAUTHENTICATED");

    const member = await registerMember("climember02", "10.97.1.2");
    const created = await member.client.post("/api/tokens", { name: "issue-with-token" });
    const token = String(asRecord(created.body).token);
    const viaToken = await machine.post(
      "/api/cli/token",
      {
        state: "st",
        codeChallenge: pkcePair().challenge,
        redirectUri: "http://127.0.0.1:51234/callback",
      },
      { headers: { authorization: `Bearer ${token}` } },
    );
    expect(viaToken.status).toBe(401);
    expect(await authCodeCount(member.id)).toBe(0);
  });

  it("回跳地址白名单：非回环/非 http/带 query/无端口一律 400（防开放重定向），不落 code", async () => {
    const member = await registerMember("climember03", "10.97.1.3");
    for (const redirectUri of [
      "https://evil.example/callback",
      "http://127.0.0.1.evil.example:8080/callback",
      "http://10.0.0.1:8080/callback",
      "https://127.0.0.1:8080/callback",
      "http://localhost:8080/callback?x=1",
      "http://127.0.0.1/callback",
      "http://localhost:0/callback",
      "",
    ]) {
      const res = await authorize(member.client, { redirectUri });
      expect(res.status).toBe(400);
      expect(asRecord(res.body).code).toBe("E_VALIDATION");
    }
    expect(await authCodeCount(member.id)).toBe(0);
  });

  it("state/challenge/method 校验：缺失或非法 400", async () => {
    const member = await registerMember("climember04", "10.97.1.4");
    const noState = await member.client.post("/api/cli/token", {
      codeChallenge: pkcePair().challenge,
      redirectUri: "http://127.0.0.1:51234/callback",
    });
    expect(noState.status).toBe(400);
    expect((await authorize(member.client, { codeChallenge: "short" })).status).toBe(400);
    expect((await authorize(member.client, { method: "plain" })).status).toBe(400);
    expect(await authCodeCount(member.id)).toBe(0);
  });

  it("取消流：decision=deny → error=access_denied，不签发 code，审计记拒绝事实", async () => {
    const member = await registerMember("climember05", "10.97.1.5");
    const res = await authorize(member.client, { decision: "deny", state: "state-deny" });
    expect(res.status).toBe(200);
    const body = asRecord(res.body);
    expect(body.decision).toBe("deny");
    expect(body.error).toBe("access_denied");
    expect(body.code).toBeNull();
    expect(body.state).toBe("state-deny");
    expect(await authCodeCount(member.id)).toBe(0);

    const audit = await t.pool.query<{ meta: Record<string, unknown> }>(
      `SELECT meta FROM auth_events WHERE type = 'cli.authorize' AND user_id = $1 ORDER BY id DESC LIMIT 1`,
      [member.id],
    );
    expect(audit.rowCount).toBe(1);
    expect(audit.rows[0]?.meta.decision).toBe("deny");
  });
});

describe("B：换票（exchange 模式）与一次性消费", () => {
  it("授权 → code+verifier 换票 → Bearer /api/auth/me 200；重放 code 拒绝；审计无明文", async () => {
    const member = await registerMember("climember06", "10.97.1.6");
    const pair = pkcePair();
    const approved = await authorize(member.client, {
      deviceName: "build-box",
      codeChallenge: pair.challenge,
    });
    const code = String(asRecord(approved.body).code);

    const machine = machineClient();
    const exchanged = await exchange(machine, code, pair.verifier);
    expect(exchanged.status).toBe(200);
    expect(exchanged.headers.get("cache-control")).toBe("no-store");
    const body = asRecord(exchanged.body);
    const token = String(body.token);
    expect(token.startsWith("hive_")).toBe(true);
    expect(body.name).toBe("cli-build-box");
    expect(body.scopes).toEqual(CLI_SCOPES);
    const span = new Date(String(body.expiresAt)).getTime() - Date.now();
    expect(span).toBeGreaterThan(29.9 * 86_400_000);
    expect(span).toBeLessThan(30.1 * 86_400_000);
    expect(await apiKeyCount(member.id)).toBe(1);

    // Bearer 全链：/api/auth/me 与 /api/capabilities 均可用（CLI whoami 与 capabilities list）
    expect((await machine.get("/api/auth/me", { headers: { authorization: `Bearer ${token}` } })).status).toBe(200);
    expect((await machine.get("/api/capabilities", { headers: { authorization: `Bearer ${token}` } })).status).toBe(200);

    // 重放：同一 code 再换 → 401；不新增 key
    const replay = await exchange(machine, code, pair.verifier);
    expect(replay.status).toBe(401);
    expect(asRecord(replay.body).code).toBe("E_UNAUTHENTICATED");
    expect(await apiKeyCount(member.id)).toBe(1);

    // 审计：换票事实 + 无 token/code 明文
    const audit = await t.pool.query(`SELECT type, meta::text AS meta FROM auth_events WHERE user_id = $1`, [
      member.id,
    ]);
    const serialized = JSON.stringify(audit.rows);
    expect(serialized).toContain("cli.token.exchange");
    expect(serialized).not.toContain(token);
    expect(serialized).not.toContain(code);
    const exchangeAudit = await t.pool.query<{ meta: Record<string, unknown> }>(
      `SELECT meta FROM auth_events WHERE type = 'cli.token.exchange' AND user_id = $1`,
      [member.id],
    );
    expect(exchangeAudit.rows[0]?.meta).toMatchObject({
      tokenId: body.tokenId,
      name: "cli-build-box",
      scopes: CLI_SCOPES,
    });
  });

  it("PKCE 不符：401 且**不烧** code（随后正确 verifier 仍可换票）", async () => {
    const member = await registerMember("climember07", "10.97.1.7");
    const pair = pkcePair();
    const approved = await authorize(member.client, { codeChallenge: pair.challenge });
    const code = String(asRecord(approved.body).code);
    const machine = machineClient();

    const wrong = await exchange(machine, code, pkcePair().verifier);
    expect(wrong.status).toBe(401);
    expect(await apiKeyCount(member.id)).toBe(0);

    const right = await exchange(machine, code, pair.verifier);
    expect(right.status).toBe(200);
    expect(await apiKeyCount(member.id)).toBe(1);
  });

  it("未知 code / 过期 code / redirect_uri 不一致：401/400，且不签发", async () => {
    const member = await registerMember("climember08", "10.97.1.8");
    const machine = machineClient();
    const pair = pkcePair();

    const unknown = await exchange(machine, "x".repeat(43), pair.verifier);
    expect(unknown.status).toBe(401);

    const approved = await authorize(member.client, { codeChallenge: pair.challenge });
    const code = String(asRecord(approved.body).code);
    const mismatchedRedirect = await exchange(machine, code, pair.verifier, {
      redirectUri: "http://127.0.0.1:59999/callback",
    });
    expect(mismatchedRedirect.status).toBe(400);
    expect(asRecord(mismatchedRedirect.body).code).toBe("E_VALIDATION");

    await t.pool.query(
      `UPDATE cli_auth_codes SET expires_at = now() - interval '1 minute' WHERE user_id = $1`,
      [member.id],
    );
    const expired = await exchange(machine, code, pair.verifier);
    expect(expired.status).toBe(401);
    expect(await apiKeyCount(member.id)).toBe(0);
  });

  it("封禁 403 E_TOKEN_BANNED；强改密 403 E_PASSWORD_CHANGE_REQUIRED（机器凭据不豁免）", async () => {
    const member = await registerMember("climember09", "10.97.1.9");
    const machine = machineClient();

    const pairA = pkcePair();
    const approvedA = await authorize(member.client, { codeChallenge: pairA.challenge });
    const codeA = String(asRecord(approvedA.body).code);
    expect((await adminClient.post(`/api/admin/accounts/${member.id}/ban`, { reason: "CLI 回归" })).status).toBe(200);
    const banned = await exchange(machine, codeA, pairA.verifier);
    expect(banned.status).toBe(403);
    expect(asRecord(banned.body).code).toBe("E_TOKEN_BANNED");
    expect((await adminClient.post(`/api/admin/accounts/${member.id}/unban`)).status).toBe(200);

    // 解禁后重新登录拿会话（ban 吊销了旧会话），再签发/换票
    const relogin = new TestClient(t.app, { ip: "10.97.1.9" });
    expect((await loginAs(relogin, "climember09", PASSWORD)).status).toBe(200);
    const pairB = pkcePair();
    const approvedB = await authorize(relogin, { codeChallenge: pairB.challenge });
    const codeB = String(asRecord(approvedB.body).code);
    await t.pool.query(`UPDATE "user" SET "mustChangePassword" = true WHERE id = $1`, [member.id]);
    const gated = await exchange(machine, codeB, pairB.verifier);
    expect(gated.status).toBe(403);
    expect(asRecord(gated.body).code).toBe("E_PASSWORD_CHANGE_REQUIRED");
    await t.pool.query(`UPDATE "user" SET "mustChangePassword" = false WHERE id = $1`, [member.id]);
    expect(await apiKeyCount(member.id)).toBe(0);
  });

  it("换票按 IP 限流：超限 429 + Retry-After", async () => {
    const policy = t.deps.config.rateLimits.cliTokenPerIp;
    const previous = policy.limit;
    policy.limit = 2;
    try {
      const machine = machineClient();
      const pair = pkcePair();
      expect((await exchange(machine, "a".repeat(43), pair.verifier)).status).toBe(401);
      expect((await exchange(machine, "b".repeat(43), pair.verifier)).status).toBe(401);
      const third = await exchange(machine, "c".repeat(43), pair.verifier);
      expect(third.status).toBe(429);
      expect(asRecord(third.body).code).toBe("E_RATE_LIMITED");
      expect(third.headers.get("retry-after")).toBeTruthy();
    } finally {
      policy.limit = previous;
    }
  });
});

describe("C：GET /api/capabilities（薄路由）", () => {
  it("登录态返回有效能力；子账号含父账号继承标注", async () => {
    const parent = await registerMember("climember10", "10.97.1.10");
    const empty = await parent.client.get("/api/capabilities");
    expect(empty.status).toBe(200);
    expect(asRecord(empty.body).total).toBe(0);

    await t.pool.query(
      `INSERT INTO account_capabilities (user_id, capability, source, granted_by)
       VALUES ($1, 'domains:read', 'manual', 'test')`,
      [parent.id],
    );
    const withCap = await parent.client.get("/api/capabilities");
    const items = asArray(asRecord(withCap.body).items);
    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({
      capability: "domains:read",
      source: "manual",
      inheritedFromParent: false,
      inheritedFromUserId: null,
    });

    // 子账号：父能力 ∪ 自身能力（自身同名覆盖）
    const created = await parent.client.post("/api/accounts/sub", { username: "clisub10" });
    expect(created.status).toBe(200);
    const subBody = asRecord(created.body);
    const subId = String(asRecord(subBody.account).id);
    const initialPassword = String(subBody.initialPassword);
    await t.pool.query(`UPDATE "user" SET "mustChangePassword" = false WHERE id = $1`, [subId]);
    const subClient = new TestClient(t.app, { ip: "10.97.1.11" });
    expect((await loginAs(subClient, "clisub10", initialPassword)).status).toBe(200);

    const subCaps = await subClient.get("/api/capabilities");
    expect(subCaps.status).toBe(200);
    const subItems = asArray(asRecord(subCaps.body).items);
    expect(subItems).toHaveLength(1);
    expect(subItems[0]).toMatchObject({
      capability: "domains:read",
      inheritedFromParent: true,
      inheritedFromUserId: parent.id,
    });

    expect((await machineClient().get("/api/capabilities")).status).toBe(401);
  });

  it("令牌凭据需 account:read：无该 scope 的令牌 403 E_TOKEN_SCOPE", async () => {
    const member = await registerMember("climember11", "10.97.1.12");
    const created = await member.client.post("/api/tokens", { name: "tunnels-only", scopes: ["tunnels:read"] });
    const token = String(asRecord(created.body).token);
    const machine = machineClient();
    const denied = await machine.get("/api/capabilities", { headers: { authorization: `Bearer ${token}` } });
    expect(denied.status).toBe(403);
    expect(asRecord(denied.body).code).toBe("E_TOKEN_SCOPE");
  });
});

describe("D：GET /api/tunnels/:id（薄路由）", () => {
  async function createChannel(client: TestClient, ip: string) {
    const res = await client.post("/api/tunnels", { serviceSlug: "app" }, { ip });
    expect(res.status).toBe(201);
    return String(asRecord(asRecord(res.body).channel).id);
  }

  it("属主 200；他人/未知/非法 id 一律 404（统一文案，不泄露存在性）", async () => {
    const owner = await registerMember("climember12", "10.97.1.13");
    const other = await registerMember("climember13", "10.97.1.14");
    const channelId = await createChannel(owner.client, "10.97.1.13");

    const own = await owner.client.get(`/api/tunnels/${channelId}`);
    expect(own.status).toBe(200);
    const channel = asRecord(asRecord(own.body).channel);
    expect(channel.id).toBe(channelId);
    expect(channel.serviceSlug).toBe("app");
    expect("token" in channel).toBe(false);

    const foreign = await other.client.get(`/api/tunnels/${channelId}`);
    expect(foreign.status).toBe(404);
    expect(asRecord(foreign.body).code).toBe("E_NOT_FOUND");
    expect(asRecord(foreign.body).message).toBe("通道不存在");

    const unknown = await owner.client.get("/api/tunnels/00000000-0000-4000-8000-000000000000");
    expect(unknown.status).toBe(404);
    expect(asRecord(unknown.body).message).toBe("通道不存在");

    const malformed = await owner.client.get("/api/tunnels/not-a-uuid");
    expect(malformed.status).toBe(404);
    expect(asRecord(malformed.body).code).toBe("E_NOT_FOUND");
  });

  it("admin 可见任意通道；令牌需 tunnels:read", async () => {
    const owner = await registerMember("climember14", "10.97.1.15");
    const channelId = await createChannel(owner.client, "10.97.1.15");

    const adminView = await adminClient.get(`/api/tunnels/${channelId}`);
    expect(adminView.status).toBe(200);
    expect(asRecord(asRecord(adminView.body).channel).id).toBe(channelId);
    expect(adminId).toBeTruthy();

    const member = await registerMember("climember15", "10.97.1.16");
    const noScope = await member.client.post("/api/tokens", { name: "acct-only", scopes: ["account:read"] });
    const noScopeToken = String(asRecord(noScope.body).token);
    const machine = machineClient();
    const denied = await machine.get(`/api/tunnels/${channelId}`, {
      headers: { authorization: `Bearer ${noScopeToken}` },
    });
    expect(denied.status).toBe(403);
    expect(asRecord(denied.body).code).toBe("E_TOKEN_SCOPE");

    const readToken = await member.client.post("/api/tokens", {
      name: "tunnels-read",
      scopes: ["tunnels:read"],
    });
    const token = String(asRecord(readToken.body).token);
    const allowed = await machine.get(`/api/tunnels/${channelId}`, {
      headers: { authorization: `Bearer ${token}` },
    });
    // 他人通道仍 404（scope 够但无属主权限）
    expect(allowed.status).toBe(404);
    const ownChannel = await createChannel(member.client, "10.97.1.16");
    const ownViaToken = await machine.get(`/api/tunnels/${ownChannel}`, {
      headers: { authorization: `Bearer ${token}` },
    });
    expect(ownViaToken.status).toBe(200);
  });
});
