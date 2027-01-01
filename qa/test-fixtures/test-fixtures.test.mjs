// node --test qa/test-fixtures/*.test.mjs
//
// Pure-logic + stub-HTTP-server tests for the QA fixture client (no real Hive
// needed): redaction, env parsing, handle formatting, and the full
// create/cleanup lifecycle against an in-process stub.
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { test } from "node:test";
import {
  FixtureClientError,
  adminSession,
  cleanupExpired,
  cleanupRun,
  createRun,
  formatHandles,
  listRuns,
  parseEnvFile,
  redactSecrets,
  withFixtures,
} from "../lib/test-fixtures.mjs";

test("parseEnvFile parses keys, quotes and comments", () => {
  const env = parseEnvFile(`
# comment
HIVE_ADMIN_USERNAME=hiveowner
HIVE_ADMIN_PASSWORD="p@ss=word-123"
ADMIN_PASSWORD='single quoted'
EMPTY=
NOT_A_PAIR
`);
  assert.equal(env.HIVE_ADMIN_USERNAME, "hiveowner");
  assert.equal(env.HIVE_ADMIN_PASSWORD, "p@ss=word-123");
  assert.equal(env.ADMIN_PASSWORD, "single quoted");
  assert.equal(env.EMPTY, "");
  assert.equal(env.NOT_A_PAIR, undefined);
});

test("redactSecrets masks explicit secrets and hive_ tokens", () => {
  const text = 'failed: bad password hunter2-secret and token hive_abcdefghijklmnopqrstuvwxyz123456';
  const masked = redactSecrets(text, ["hunter2-secret"]);
  assert.equal(masked.includes("hunter2-secret"), false);
  assert.equal(masked.includes("hive_abcdefghijklmnopqrstuvwxyz123456"), false);
  assert.match(masked, /hive_\*\*\*\*/);
  // JSON secret fields are masked too.
  const json = redactSecrets('{"password":"supersecret","plaintext":"hive_xyzxyzxyzxyz"}');
  assert.equal(json.includes("supersecret"), false);
  assert.equal(json.includes("hive_xyzxyzxyzxyz"), false);
});

test("formatHandles masks secrets by default and reveals only when asked", () => {
  const handles = {
    accounts: { a: { id: "1", username: "fxa", password: "plain-pw-123456" } },
    tokens: { t: { id: "2", plaintext: "hive_plaintexttoken123", prefix: "hive_plainte" } },
    attachments: { att: { id: "3", token: { plaintext: "hive_attptoken123456" } } },
  };
  const masked = formatHandles(handles);
  assert.equal(masked.includes("plain-pw-123456"), false);
  assert.equal(masked.includes("hive_plaintexttoken123"), false);
  assert.equal(masked.includes("hive_attptoken123456"), false);
  assert.equal(masked.includes("hive_plainte"), true);
  const revealed = formatHandles(handles, { revealSecrets: true });
  assert.equal(revealed.includes("plain-pw-123456"), true);
  assert.equal(revealed.includes("hive_plaintexttoken123"), true);
});

// A minimal stub of the Hive admin + fixture endpoints. It records calls so the
// tests can assert the SSO handoff and cleanup sequence.
function startStub() {
  const calls = [];
  const runs = new Map();
  let runCounter = 0;
  const control = { failNextCleanup: false };
  const server = createServer(async (req, res) => {
    const body = [];
    for await (const chunk of req) body.push(chunk);
    const raw = Buffer.concat(body).toString("utf8");
    const json = raw ? JSON.parse(raw) : null;
    const url = new URL(req.url, "http://stub.local");
    const cookies = Object.fromEntries(
      (req.headers.cookie || "")
        .split(";")
        .map((part) => part.trim().split("="))
        .filter((pair) => pair.length === 2 && pair[0]),
    );
    const send = (status, payload, setCookies = []) => {
      const headers = { "Content-Type": "application/json" };
      if (setCookies.length) headers["Set-Cookie"] = setCookies;
      res.writeHead(status, headers);
      res.end(JSON.stringify(payload));
      return true;
    };
    calls.push({ method: req.method, path: url.pathname, cookies, json });

    const isHiveAdmin = cookies.hive_session === "hive-session-token";
    const adminGate = () => {
      if (!cookies.hive_session) return send(401, { code: "E_UNAUTHENTICATED", message: "请先登录" });
      if (!isHiveAdmin) return send(403, { code: "E_FORBIDDEN", message: "此操作需要管理员权限" });
      return false;
    };

    if (req.method === "POST" && url.pathname === "/api/auth/login") {
      if (json?.identifier === "hiveowner" && json?.password === "p@ss=word-123") {
        return send(200, { account: { username: "hiveowner" }, mustChangePassword: false }, [
          "hive_session=accounts-session-token; Path=/; HttpOnly",
        ]);
      }
      return send(401, { code: "E_INVALID_CREDENTIALS", message: "invalid credentials" });
    }
    if (req.method === "POST" && url.pathname === "/api/auth/sso/consent") {
      if (cookies.hive_session !== "accounts-session-token") return send(403, { code: "E_FORBIDDEN", message: "accounts session required" });
      return send(200, { ssoCode: "sso-code-0123456789abcdef" });
    }
    if (req.method === "POST" && url.pathname === "/api/auth/sso/exchange") {
      if (json?.code !== "sso-code-0123456789abcdef") return send(401, { code: "E_INVALID_CREDENTIALS", message: "bad code" });
      return send(200, { account: { username: "hiveowner" } }, ["hive_session=hive-session-token; Path=/; HttpOnly"]);
    }
    if (req.method === "POST" && url.pathname === "/api/auth/logout") {
      return send(200, { ok: true });
    }
    if (req.method === "POST" && url.pathname === "/api/admin/test-fixtures/runs") {
      const denied = adminGate();
      if (denied) return denied;
      if (json?.accuonts) return send(400, { code: "E_VALIDATION", message: "unknown field" });
      runCounter++;
      const id = `run-${runCounter}`;
      const state = { run: { id, name: json?.name || "", state: "active", autoCleanup: true }, cleaned: false };
      runs.set(id, state);
      return send(
        201,
        {
          run: state.run,
          handles: {
            accounts: { a: { id: `acct-${runCounter}`, username: `fx${runCounter}`, password: `plainpw-${runCounter}-abcdef` } },
            tokens: { t: { id: `tok-${runCounter}`, plaintext: `hive_token${runCounter}abcdefghijklmnop`, prefix: `hive_token${runCounter}`.slice(0, 12) } },
            attachments: {},
            mailboxes: {},
          },
        },
        [],
      );
    }
    if (req.method === "GET" && url.pathname === "/api/admin/test-fixtures/runs") {
      const denied = adminGate();
      if (denied) return denied;
      return send(200, {
        total: runs.size,
        items: [...runs.values()].map((s) => ({ id: s.run.id, name: s.run.name, state: s.cleaned ? "cleaned" : "active", accountCount: 1 })),
      });
    }
    const cleanupMatch = url.pathname.match(/^\/api\/admin\/test-fixtures\/runs\/([^/]+)$/);
    if (req.method === "DELETE" && cleanupMatch) {
      const denied = adminGate();
      if (denied) return denied;
      const id = decodeURIComponent(cleanupMatch[1]);
      const state = runs.get(id);
      if (!state) return send(404, { code: "E_NOT_FOUND", message: "夹具运行不存在" });
      if (state.cleaned) return send(200, { runId: id, state: "cleaned", accountsDeleted: 0, mailboxesDeleted: 0, auditRowsRemoved: 0 });
      if (control.failNextCleanup) {
        control.failNextCleanup = false;
        return send(409, { code: "E_CONFLICT", message: "等待邮件引擎销毁账号超时", hint: "run 保持 cleaning，请稍后重试清理" });
      }
      state.cleaned = true;
      return send(200, { runId: id, state: "cleaned", accountsDeleted: 1, mailboxesDeleted: 0, auditRowsRemoved: 2 });
    }
    if (req.method === "POST" && url.pathname === "/api/admin/test-fixtures/cleanup-expired") {
      const denied = adminGate();
      if (denied) return denied;
      return send(200, { scanned: 1, cleaned: 1, failed: 0 });
    }
    return send(404, { code: "E_NOT_FOUND", message: "not found" });
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const { port } = server.address();
      resolve({
        baseUrl: `http://127.0.0.1:${port}`,
        calls,
        runs,
        control,
        close: () => new Promise((r) => server.close(r)),
      });
    });
  });
}

const creds = { adminUsername: "hiveowner", adminPassword: "p@ss=word-123" };

test("adminSession performs login → consent → exchange → hive session", async () => {
  const stub = await startStub();
  try {
    const session = await adminSession({ baseUrl: stub.baseUrl, ...creds });
    assert.equal(session.jar.get("hive_session"), "hive-session-token");
    const paths = stub.calls.map((c) => `${c.method} ${c.path}`);
    assert.deepEqual(paths, [
      "POST /api/auth/login",
      "POST /api/auth/sso/consent",
      "POST /api/auth/sso/exchange",
    ]);
  } finally {
    await stub.close();
  }
});

test("createRun returns handles and never leaks secrets in a validation error", async () => {
  const stub = await startStub();
  try {
    const { run, handles } = await createRun({ name: "stub", accounts: [{ key: "a" }] }, { baseUrl: stub.baseUrl, ...creds });
    assert.equal(run.state, "active");
    assert.match(handles.accounts.a.password, /^plainpw-1-/);
    // Cleanup is the caller's job for createRun.
    const cleanup = await cleanupRun(run.id, { baseUrl: stub.baseUrl, ...creds });
    assert.equal(cleanup.state, "cleaned");
    assert.equal(cleanup.accountsDeleted, 1);

    // Validation error from an unknown field carries no secrets and typed code.
    await assert.rejects(
      () => createRun({ name: "bad", accuonts: [] }, { baseUrl: stub.baseUrl, ...creds }),
      (err) => {
        assert.ok(err instanceof FixtureClientError);
        assert.equal(err.status, 400);
        assert.equal(err.code, "E_VALIDATION");
        assert.equal(err.message.includes(creds.adminPassword), false);
        return true;
      },
    );
  } finally {
    await stub.close();
  }
});

test("withFixtures always cleans up when the callback throws", async () => {
  const stub = await startStub();
  try {
    const seen = [];
    await assert.rejects(
      () =>
        withFixtures(
          { name: "thrower", accounts: [{ key: "a" }] },
          async ({ run, handles }) => {
            seen.push(run.id, handles.accounts.a.username);
            throw new Error("callback exploded");
          },
          { baseUrl: stub.baseUrl, ...creds },
        ),
      /callback exploded/,
    );
    assert.deepEqual(seen, ["run-1", "fx1"]);
    // The run was cleaned despite the throw.
    assert.equal(stub.runs.get("run-1").cleaned, true);
    const delCalls = stub.calls.filter((c) => c.method === "DELETE" && c.path === "/api/admin/test-fixtures/runs/run-1");
    assert.equal(delCalls.length, 1);
    // Logout still happened.
    assert.ok(stub.calls.some((c) => c.path === "/api/auth/logout"));
  } finally {
    await stub.close();
  }
});

test("withFixtures rethrows cleanup failure (409 retryable) instead of swallowing it", async () => {
  const stub = await startStub();
  try {
    stub.control.failNextCleanup = true;
    await assert.rejects(
      () => withFixtures({ name: "x", accounts: [{ key: "a" }] }, async () => {}, { baseUrl: stub.baseUrl, ...creds }),
      (err) => {
        assert.ok(err instanceof FixtureClientError);
        assert.equal(err.status, 409);
        assert.equal(err.code, "E_CONFLICT");
        assert.equal(err.message.includes("E_CONFLICT"), true);
        return true;
      },
    );
    // Cleanup failed so the run is still active in the stub: retry succeeds.
    assert.equal(stub.runs.get("run-1").cleaned, false);
    const retry = await cleanupRun("run-1", { baseUrl: stub.baseUrl, ...creds });
    assert.equal(retry.state, "cleaned");
  } finally {
    await stub.close();
  }
});

test("withFixtures error path keeps the original error when cleanup also fails", async () => {
  const stub = await startStub();
  try {
    stub.control.failNextCleanup = true;
    await assert.rejects(
      () =>
        withFixtures(
          { name: "both-fail", accounts: [{ key: "a" }] },
          async () => {
            throw new Error("callback boom");
          },
          { baseUrl: stub.baseUrl, ...creds },
        ),
      (err) => {
        assert.ok(err instanceof FixtureClientError);
        assert.equal(err.status, 409);
        assert.match(err.message, /original error: callback boom/);
        return true;
      },
    );
  } finally {
    await stub.close();
  }
});

test("listRuns and cleanupExpired hit the admin endpoints", async () => {
  const stub = await startStub();
  try {
    const { run } = await createRun({ name: "listed", accounts: [{ key: "a" }] }, { baseUrl: stub.baseUrl, ...creds });
    const list = await listRuns({ baseUrl: stub.baseUrl, ...creds });
    assert.equal(list.total, 1);
    assert.equal(list.items[0].id, run.id);
    const sweep = await cleanupExpired({ baseUrl: stub.baseUrl, ...creds });
    assert.equal(sweep.cleaned, 1);
  } finally {
    await stub.close();
  }
});

test("security: admin endpoints are refused without a hive admin session", async () => {
  const stub = await startStub();
  try {
    // Anonymous fetch (no session at all) → 401.
    const anon = await fetch(`${stub.baseUrl}/api/admin/test-fixtures/runs`, { method: "GET" });
    assert.equal(anon.status, 401);
    // Accounts-audience cookie only → 403 (never admin).
    const accountsOnly = await fetch(`${stub.baseUrl}/api/admin/test-fixtures/runs`, {
      headers: { Cookie: "hive_session=accounts-session-token" },
    });
    assert.equal(accountsOnly.status, 403);
  } finally {
    await stub.close();
  }
});

test("missing credentials throws without printing anything", async () => {
  await assert.rejects(
    () => adminSession({ baseUrl: "http://127.0.0.1:1", adminUsername: "", adminPassword: "" }),
    /missing admin credentials/,
  );
});
