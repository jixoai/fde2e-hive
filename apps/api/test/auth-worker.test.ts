import {
  SERVICE_SIGN_HEADER,
  SERVICE_TS_HEADER,
  signServiceRequest,
} from "@fde2e-hive/shared";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { grantCapability } from "../src/domain/capabilities.ts";
import { createAuthWorkerApp } from "../src/http/routes/authWorker.ts";
import {
  asArray,
  asRecord,
  createTestApp,
  loginAs,
  resetTestDatabase,
  TestClient,
  type TestApp,
} from "./helpers.ts";

/** change feat-auth-worker-introspect：auth worker 面（/v1/healthz + /v1/introspect） */
const PASSWORD = "AuthWorkerPassw0rd!";
const SUB_PASSWORD = "AuthWorkerSubPass9!";

let t: TestApp;
let secret: string;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  secret = t.deps.config.serviceSecret as string;
  expect(secret.length).toBeGreaterThanOrEqual(32);
});

afterAll(async () => {
  await t.close();
});

/** setCookies（Set-Cookie 头）→ 用于调用方转发给 introspect 的 Cookie 请求头 */
function cookieHeaderFrom(setCookies: string[]): string {
  return setCookies
    .map((setCookie) => setCookie.split(";")[0] ?? "")
    .filter((pair) => pair.length > 0)
    .join("; ");
}

/** Cookie 头里第一个 cookie 的裸值（明文不外泄断言的哨兵） */
function cookieValueOf(cookieHeader: string): string {
  const eq = cookieHeader.indexOf("=");
  return eq < 0 ? cookieHeader : cookieHeader.slice(eq + 1).split(";")[0] ?? "";
}

/** introspect 请求体（Cookie 走 body：签名覆盖 body hash，凭据与签名绑定） */
function introspectBody(cookie: string): string {
  return JSON.stringify({ cookie });
}

/** 生成服务签名头（共享规范：x-hive-ts / x-hive-sign） */
function signHeaders(input: {
  method?: string;
  path?: string;
  body?: string;
  timestampMs?: number;
  secretOverride?: string;
}): Record<string, string> {
  const signed = signServiceRequest({
    secret: input.secretOverride ?? secret,
    method: input.method ?? "POST",
    path: input.path ?? "/v1/introspect",
    body: input.body ?? "",
    timestampMs: input.timestampMs,
  });
  return {
    [SERVICE_TS_HEADER]: String(signed.timestampMs),
    [SERVICE_SIGN_HEADER]: signed.signature,
  };
}

/** 服务调用方客户端（不携带浏览器会话；Cookie 由用例显式转发） */
function serviceClient(ip: string): TestClient {
  return new TestClient(t.app, { ip });
}

async function registerUser(
  ip: string,
  username: string,
): Promise<{ client: TestClient; cookie: string; userId: string }> {
  const client = new TestClient(t.app, { ip });
  const res = await client.post("/api/auth/register/open", { username, password: PASSWORD });
  expect(res.status).toBe(200);
  return {
    client,
    cookie: cookieHeaderFrom(res.setCookies),
    userId: String(asRecord(asRecord(res.body).account).id),
  };
}

describe("auth worker 面：/v1/healthz（依赖探活）", () => {
  it("DB 可达 → 200 {ok:true}（与 hive /healthz 独立语义）", async () => {
    const res = await serviceClient("10.80.0.1").get("/v1/healthz");
    expect(res.status).toBe(200);
    expect(res.body).toEqual({ ok: true });
  });

  it("独立 auth-worker app：/v1/healthz 可达，/healthz 与 /api/* 均 404", async () => {
    const isolated = createAuthWorkerApp(t.deps);
    const healthz = await isolated.request("/v1/healthz");
    expect(healthz.status).toBe(200);
    expect(await healthz.json()).toEqual({ ok: true });

    const hiveHealthz = await isolated.request("/healthz");
    expect(hiveHealthz.status).toBe(404);

    const apiMe = await isolated.request("/api/auth/me");
    expect(apiMe.status).toBe(404);
  });
});

describe("auth worker 面：/v1/introspect 正常路径", () => {
  it("正签 + 有效会话 → 200 账号快照全字段（含能力集与到期时间）", async () => {
    const { cookie, userId } = await registerUser("10.81.0.1", "awmain01");
    await grantCapability(t.pool, {
      userId,
      capability: "tunnel.apply",
      source: "manual",
      grantedBy: null,
    });

    const res = await serviceClient("10.81.0.2").post("/v1/introspect", { cookie }, {
      headers: { ...signHeaders({ body: introspectBody(cookie) }), cookie },
    });
    expect(res.status).toBe(200);
    const body = asRecord(res.body);
    expect(body.ok).toBe(true);
    const account = asRecord(body.account);
    expect(account.id).toBe(userId);
    expect(account.username).toBe("awmain01");
    expect(typeof account.displayName).toBe("string");
    expect((account.displayName as string).length).toBeGreaterThan(0);
    expect(account.kind).toBe("personal");
    expect(account.parentAccountId).toBe(null);
    expect(account.status).toBe("active");
    expect(account.banned).toBe(false);
    expect(account.mustChangePassword).toBe(false);
    expect(account.createdVia).toBe("open");
    expect(asArray(account.capabilities as unknown[])).toContain("tunnel.apply");
    const expiresAt = asRecord(body.session).expiresAt;
    expect(typeof expiresAt).toBe("string");
    expect(Number.isNaN(new Date(String(expiresAt)).getTime())).toBe(false);
  });

  it("子账号：kind=sub + parentAccountId + 能力继承（父∪自身）＋强改密标志", async () => {
    const parent = await registerUser("10.81.1.1", "awparent1");
    await grantCapability(t.pool, {
      userId: parent.userId,
      capability: "tunnel.apply",
      source: "manual",
      grantedBy: null,
    });

    const created = await parent.client.post("/api/accounts/sub", {
      username: "awsub001",
      password: SUB_PASSWORD,
    });
    expect(created.status).toBe(200);
    const subId = String(asRecord(asRecord(created.body).account).id);

    // 子账号自身能力（同名覆盖场景另测于 capacities 单测；此处断言并集）
    await grantCapability(t.pool, {
      userId: subId,
      capability: "domain.apply",
      source: "manual",
      grantedBy: null,
    });

    const subClient = new TestClient(t.app, { ip: "10.81.1.2" });
    const login = await loginAs(subClient, "awsub001", SUB_PASSWORD);
    expect(login.status).toBe(200);
    const cookie = cookieHeaderFrom(login.setCookies);

    const res = await serviceClient("10.81.1.3").post("/v1/introspect", { cookie }, {
      headers: { ...signHeaders({ body: introspectBody(cookie) }), cookie },
    });
    expect(res.status).toBe(200);
    const account = asRecord(asRecord(res.body).account);
    expect(account.kind).toBe("sub");
    expect(account.parentAccountId).toBe(parent.userId);
    expect(account.mustChangePassword).toBe(true);
    const capabilities = asArray(account.capabilities as unknown[]);
    expect(capabilities).toContain("tunnel.apply"); // 父继承
    expect(capabilities).toContain("domain.apply"); // 自身
  });
});

describe("auth worker 面：服务签名负例", () => {
  it("签名不符 → 401 E_SERVICE_AUTH（reason=bad_signature）", async () => {
    const { cookie } = await registerUser("10.82.0.1", "awneg01");
    const res = await serviceClient("10.82.0.2").post("/v1/introspect", { cookie }, {
      headers: {
        ...signHeaders({ secretOverride: "wrong-secret-0123456789abcdef0123456789abcdef", body: introspectBody(cookie) }),
        cookie,
      },
    });
    expect(res.status).toBe(401);
    const body = asRecord(res.body);
    expect(body.code).toBe("E_SERVICE_AUTH");
    expect(body.reason).toBe("bad_signature");
  });

  it("时间戳超窗（-10min）→ 401 E_SERVICE_AUTH（reason=expired）", async () => {
    const { cookie } = await registerUser("10.82.1.1", "awneg02");
    const res = await serviceClient("10.82.1.2").post("/v1/introspect", { cookie }, {
      headers: { ...signHeaders({ timestampMs: Date.now() - 10 * 60_000, body: introspectBody(cookie) }), cookie },
    });
    expect(res.status).toBe(401);
    const body = asRecord(res.body);
    expect(body.code).toBe("E_SERVICE_AUTH");
    expect(body.reason).toBe("expired");
  });

  it("body 篡改（签名覆盖非空 body，实际发送空 body）→ 401 E_SERVICE_AUTH", async () => {
    const { cookie } = await registerUser("10.82.2.1", "awneg03");
    const res = await serviceClient("10.82.2.2").post("/v1/introspect", { cookie }, {
      headers: { ...signHeaders({ body: '{"probe":true}' }), cookie },
    });
    expect(res.status).toBe(401);
    expect(asRecord(res.body).code).toBe("E_SERVICE_AUTH");
  });

  it("缺签名头 → 401 E_SERVICE_AUTH（reason=missing_headers）", async () => {
    const { cookie } = await registerUser("10.82.3.1", "awneg04");
    const res = await serviceClient("10.82.3.2").post("/v1/introspect", { cookie }, {
      headers: { cookie },
    });
    expect(res.status).toBe(401);
    const body = asRecord(res.body);
    expect(body.code).toBe("E_SERVICE_AUTH");
    expect(body.reason).toBe("missing_headers");
  });

  it("SERVICE_SECRET 未配置 → 503 E_UNAVAILABLE（不静默放开）", async () => {
    const withoutSecret = await createTestApp({ serviceSecret: null });
    try {
      const res = await new TestClient(withoutSecret.app, { ip: "10.82.4.1" }).post(
        "/v1/introspect",
        {},
        { headers: signHeaders({ body: "{}", secretOverride: secret }) },
      );
      expect(res.status).toBe(503);
      expect(asRecord(res.body).code).toBe("E_UNAVAILABLE");
    } finally {
      await withoutSecret.close();
    }
  });
});

describe("auth worker 面：会话负例与封禁语义", () => {
  it("请求体缺 cookie 字段（签名有效）→ 400 E_VALIDATION", async () => {
    const res = await serviceClient("10.83.0.1").post("/v1/introspect", {}, {
      headers: signHeaders({ body: "{}" }),
    });
    expect(res.status).toBe(400);
    expect(asRecord(res.body).code).toBe("E_VALIDATION");
  });

  it("请求体非 JSON（签名有效、空 body）→ 400 E_VALIDATION", async () => {
    const res = await serviceClient("10.83.0.1b").post("/v1/introspect", undefined, {
      headers: signHeaders({ body: "" }),
    });
    expect(res.status).toBe(400);
    expect(asRecord(res.body).code).toBe("E_VALIDATION");
  });

  it("伪造 Cookie（无对应会话）→ 401 E_INVALID_SESSION", async () => {
    const fakeCookie = "{{SECRET_3m8vqk4n}}";
    const res = await serviceClient("10.83.0.2").post(
      "/v1/introspect",
      { cookie: fakeCookie },
      { headers: signHeaders({ body: introspectBody(fakeCookie) }) },
    );
    expect(res.status).toBe(401);
    expect(asRecord(res.body).code).toBe("E_INVALID_SESSION");
  });

  it("改密吊销后旧会话 → 401 E_INVALID_SESSION", async () => {
    const { client, cookie } = await registerUser("10.83.1.1", "awpswd01");
    const changed = await client.post("/api/auth/password", {
      oldPassword: PASSWORD,
      newPassword: "AuthWorkerNewPass7!",
    });
    expect(changed.status).toBe(200);

    const res = await serviceClient("10.83.1.2").post("/v1/introspect", { cookie }, {
      headers: { ...signHeaders({ body: introspectBody(cookie) }), cookie },
    });
    expect(res.status).toBe(401);
    expect(asRecord(res.body).code).toBe("E_INVALID_SESSION");
  });

  it("banned 账号（会话行仍在）→ 200 + banned=true + status=banned", async () => {
    const { cookie, userId } = await registerUser("10.83.2.1", "awban001");
    // 模拟「ban 已提交、会话吊销未达」的竞态/多实例场景（banAccount 会删会话，此处直改行）
    await t.pool.query(
      `UPDATE "user" SET banned = true, "banReason" = $2, "updatedAt" = now() WHERE id = $1`,
      [userId, "test ban"],
    );
    const sessions = await t.pool.query(
      `SELECT count(*)::int AS n FROM session WHERE "userId" = $1`,
      [userId],
    );
    expect(sessions.rows[0]?.n).toBeGreaterThanOrEqual(1);

    const res = await serviceClient("10.83.2.2").post("/v1/introspect", { cookie }, {
      headers: { ...signHeaders({ body: introspectBody(cookie) }), cookie },
    });
    expect(res.status).toBe(200);
    const body = asRecord(res.body);
    expect(body.ok).toBe(true);
    const account = asRecord(body.account);
    expect(account.banned).toBe(true);
    expect(account.status).toBe("banned");
  });
});

describe("auth worker 面：限流与凭据不外泄", () => {
  it("同 IP 第 61 次 → 429 E_RATE_LIMITED + Retry-After", async () => {
    const client = serviceClient("10.84.0.9");
    const bogusCookie = "better-auth.session_token=bogusvalue.signature";
    for (let i = 0; i < 60; i += 1) {
      const res = await client.post(
        "/v1/introspect",
        { cookie: bogusCookie },
        { headers: signHeaders({ body: introspectBody(bogusCookie) }) },
      );
      expect(res.status).toBe(401); // 签名有效但会话无效；限流在验签之前计数
    }
    const blocked = await client.post(
      "/v1/introspect",
      { cookie: bogusCookie },
      { headers: signHeaders({ body: introspectBody(bogusCookie) }) },
    );
    expect(blocked.status).toBe(429);
    expect(asRecord(blocked.body).code).toBe("E_RATE_LIMITED");
    expect(blocked.headers.get("retry-after")).toBeTruthy();
  });

  it("明文会话 token 不进响应、不进日志", async () => {
    const { cookie } = await registerUser("10.85.0.1", "awleak01");
    const rawToken = cookieValueOf(cookie);
    expect(rawToken.length).toBeGreaterThan(10);

    const spies = [
      vi.spyOn(console, "log"),
      vi.spyOn(console, "info"),
      vi.spyOn(console, "warn"),
      vi.spyOn(console, "error"),
    ];
    let okBody = "";
    let badBody = "";
    try {
      const ok = await serviceClient("10.85.0.2").post("/v1/introspect", { cookie }, {
        headers: { ...signHeaders({ body: introspectBody(cookie) }), cookie },
      });
      okBody = JSON.stringify(ok.body);
      const bad = await serviceClient("10.85.0.3").post("/v1/introspect", { cookie }, {
        headers: { ...signHeaders({ secretOverride: "wrong-secret-0123456789abcdef0123456789abcdef", body: introspectBody(cookie) }), cookie },
      });
      badBody = JSON.stringify(bad.body);
      expect(ok.status).toBe(200);
      expect(bad.status).toBe(401);
    } finally {
      const logged = spies
        .flatMap((spy) => spy.mock.calls.flat())
        .map((arg) => (typeof arg === "string" ? arg : JSON.stringify(arg)))
        .join("\n");
      for (const spy of spies) spy.mockRestore();
      expect(logged).not.toContain(rawToken);
    }
    expect(okBody).not.toContain(rawToken);
    expect(badBody).not.toContain(rawToken);
  });
});

describe("auth worker 面：加固回归（签名绑定与原始路径）", () => {
  it("签名与凭据绑定：user1 的签头配 user2 的 cookie → 401 E_SERVICE_AUTH", async () => {
    const a = await registerUser("10.86.0.1", "awbind01");
    const b = await registerUser("10.86.0.2", "awbind02");
    const res = await serviceClient("10.86.0.3").post(
      "/v1/introspect",
      { cookie: b.cookie },
      { headers: signHeaders({ body: introspectBody(a.cookie) }) },
    );
    expect(res.status).toBe(401);
    expect(asRecord(res.body).code).toBe("E_SERVICE_AUTH");
  });

  it("%-编码路径变体 /v1/%69ntrospect 不得以 /v1/introspect 的签名通过", async () => {
    const { cookie } = await registerUser("10.86.1.1", "awrawpath");
    const res = await serviceClient("10.86.1.2").post(
      "/v1/%69ntrospect",
      { cookie },
      { headers: signHeaders({ body: introspectBody(cookie) }) },
    );
    expect(res.status).not.toBe(200);
    if (res.status === 401) expect(asRecord(res.body).code).toBe("E_SERVICE_AUTH");
  });

  it("/v1/healthz：DB 不可达 → 503 {ok:false}（细节不外泄）", async () => {
    const broken = createAuthWorkerApp({
      ...t.deps,
      pool: { query: () => Promise.reject(new Error("db down")) } as unknown as TestApp["deps"]["pool"],
    });
    const res = await broken.request("/v1/healthz");
    expect(res.status).toBe(503);
    expect(await res.json()).toEqual({ ok: false });
  });
});
