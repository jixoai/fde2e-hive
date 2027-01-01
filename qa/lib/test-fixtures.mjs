// qa/lib/test-fixtures.mjs — Shift-Left test fixture client for ad-hoc E2E
// scripts (change feat-test-fixture-harness).
//
// Wraps the admin test-fixture API (POST/GET/DELETE /api/admin/test-fixtures/…):
//   - logs in as the internal admin (accounts login → SSO consent → hive
//     session exchange), the same browser handoff an admin does;
//   - creates a declarative run (accounts + multi-step data) transactionally;
//   - returns one-time handles (passwords/tokens) WITHOUT printing them;
//   - withFixtures(scenario, fn) ALWAYS cleans up in a finally block.
//
// Zero new npm dependencies: only the Node 24 built-in fetch is used. Node's
// global fetch ignores HTTP_PROXY/HTTPS_PROXY by default; if your environment
// routes through a proxy for other tools, localhost/127.0.0.1 stays direct here.
//
// Credentials come from (never printed): opts.adminUsername/adminPassword, then
// env HIVE_ADMIN_USERNAME / HIVE_ADMIN_PASSWORD, then opts.envFile (a `.env`
// file whose HIVE_ADMIN_USERNAME/HIVE_ADMIN_PASSWORD (or ADMIN_*) lines are
// read without echoing values).

const DEFAULT_BASE_URL = "http://127.0.0.1:8804";

/** Parse a .env file body into a key→value map (quotes stripped; # comments skipped). */
export function parseEnvFile(text) {
  const out = {};
  for (const rawLine of String(text).split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith("#")) continue;
    const eq = line.indexOf("=");
    if (eq <= 0) continue;
    const key = line.slice(0, eq).trim();
    let value = line.slice(eq + 1).trim();
    if (
      (value.startsWith('"') && value.endsWith('"')) ||
      (value.startsWith("'") && value.endsWith("'"))
    ) {
      value = value.slice(1, -1);
    }
    out[key] = value;
  }
  return out;
}

/** Strip secret values from a string (defense in depth for error messages/logs). */
export function redactSecrets(text, secrets = []) {
  let out = String(text);
  for (const secret of secrets) {
    if (!secret || typeof secret !== "string" || secret.length < 4) continue;
    out = out.split(secret).join("****");
  }
  // Generic redaction for hive_ tokens and obvious password fields.
  out = out.replace(/hive_[A-Za-z0-9_-]{8,}/g, "hive_****");
  out = out.replace(/("(?:password|plaintext|initialPassword)"\s*:\s*")[^"]*(")/g, "$1****$2");
  return out;
}

/** Resolve admin credentials without printing them. */
export async function resolveCredentials(opts = {}) {
  let username = opts.adminUsername ?? process.env.HIVE_ADMIN_USERNAME ?? "";
  let password = opts.adminPassword ?? process.env.HIVE_ADMIN_PASSWORD ?? "";
  if ((!username || !password) && opts.envFile) {
    const { readFile } = await import("node:fs/promises");
    const text = await readFile(opts.envFile, "utf8");
    const env = parseEnvFile(text);
    username =
      username ||
      env.HIVE_ADMIN_USERNAME ||
      env.ADMIN_USERNAME ||
      "";
    password =
      password ||
      env.HIVE_ADMIN_PASSWORD ||
      env.ADMIN_PASSWORD ||
      "";
  }
  if (!username || !password) {
    throw new Error(
      "missing admin credentials: set HIVE_ADMIN_USERNAME/HIVE_ADMIN_PASSWORD, pass adminUsername/adminPassword, or provide envFile",
    );
  }
  return { username, password };
}

/** Build a Cookie header from a list of Set-Cookie header values. */
function applySetCookies(jar, setCookies) {
  for (const line of setCookies || []) {
    const first = String(line).split(";")[0];
    const eq = first.indexOf("=");
    if (eq <= 0) continue;
    const name = first.slice(0, eq).trim();
    const value = first.slice(eq + 1).trim();
    if (!value) jar.delete(name);
    else jar.set(name, value);
  }
}

function cookieHeader(jar) {
  return [...jar.entries()].map(([k, v]) => `${k}=${v}`).join("; ");
}

function getSetCookies(res) {
  if (typeof res.headers.getSetCookie === "function") return res.headers.getSetCookie();
  const raw = res.headers.get("set-cookie");
  return raw ? [raw] : [];
}

// A lightweight cookie-carrying fetch wrapper (Node's fetch has no cookie jar).
class CookieSession {
  constructor(baseUrl) {
    this.baseUrl = String(baseUrl || DEFAULT_BASE_URL).replace(/\/+$/, "");
    this.jar = new Map();
  }

  async request(method, path, body, extraHeaders = {}) {
    const headers = { Accept: "application/json", ...extraHeaders };
    if (body !== undefined) headers["Content-Type"] = "application/json";
    const cookie = cookieHeader(this.jar);
    if (cookie) headers.Cookie = cookie;
    const res = await fetch(`${this.baseUrl}${path}`, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    applySetCookies(this.jar, getSetCookies(res));
    const text = await res.text();
    let json = null;
    try {
      json = text ? JSON.parse(text) : null;
    } catch {
      json = null;
    }
    return { status: res.status, json, text, headers: res.headers };
  }

  async ensureOk(label, res, secrets = []) {
    if (res.status >= 200 && res.status < 300) return res;
    const code = res.json?.code || `HTTP_${res.status}`;
    const message = res.json?.message || res.text || res.statusText;
    const hint = res.json?.hint ? ` (${res.json.hint})` : "";
    throw new Error(`${label} failed: ${res.status} ${code}: ${redactSecrets(message + hint, secrets)}`);
  }
}

/**
 * Log in as the admin and complete the SSO consent → hive exchange handoff so
 * the session can call /api/admin/*. Returns the authenticated CookieSession.
 */
export async function adminSession(opts = {}) {
  const baseUrl = opts.baseUrl || DEFAULT_BASE_URL;
  const { username, password } = await resolveCredentials(opts);
  const secrets = [password];
  const session = new CookieSession(baseUrl);

  const login = await session.request("POST", "/api/auth/login", {
    identifier: username,
    password,
  });
  await session.ensureOk("admin login", login, secrets);
  if (login.json?.mustChangePassword) {
    throw new Error("admin account must change its initial password before test fixtures can be used");
  }
  const consent = await session.request("POST", "/api/auth/sso/consent", {
    redirectTo: "/",
  });
  await session.ensureOk("sso consent", consent, secrets);
  const code = consent.json?.ssoCode;
  if (!code) throw new Error("sso consent returned no ssoCode");
  const exchange = await session.request("POST", "/api/auth/sso/exchange", { code });
  await session.ensureOk("sso exchange", exchange, secrets);
  return session;
}

async function logoutQuietly(session) {
  try {
    await session.request("POST", "/api/auth/logout");
  } catch {
    // best effort: logout failure must never mask the real result
  }
}

function normalizeScenario(scenario) {
  if (typeof scenario === "string") return JSON.parse(scenario);
  if (scenario && typeof scenario === "object") return scenario;
  throw new Error("scenario must be a JSON string or an object");
}

export class FixtureClientError extends Error {
  constructor(message, status, code, body) {
    super(message);
    this.name = "FixtureClientError";
    this.status = status;
    this.code = code;
    this.body = body;
  }
}

/**
 * Create a fixture run. Resolves { run, handles, baseUrl }. The one-time
 * plaintext passwords/tokens live in `handles`; nothing is logged by this
 * function.
 */
export async function createRun(scenario, opts = {}) {
  const session = opts._session || (await adminSession(opts));
  const ownSession = !opts._session;
  const secrets = [opts.adminPassword].filter(Boolean);
  try {
    const res = await session.request("POST", "/api/admin/test-fixtures/runs", normalizeScenario(scenario));
    if (res.status !== 201) {
      const code = res.json?.code || `HTTP_${res.status}`;
      const message = res.json?.message || res.text || "create run failed";
      throw new FixtureClientError(
        `create test fixture run failed: ${res.status} ${code}: ${redactSecrets(message, secrets)}`,
        res.status,
        code,
        res.json,
      );
    }
    return { run: res.json.run, handles: res.json.handles, baseUrl: session.baseUrl };
  } finally {
    if (ownSession) await logoutQuietly(session);
  }
}

/** Clean up a run (two-phase, idempotent). Resolves the cleanup result. */
export async function cleanupRun(runId, opts = {}) {
  const session = opts._session || (await adminSession(opts));
  const ownSession = !opts._session;
  const secrets = [opts.adminPassword].filter(Boolean);
  try {
    const res = await session.request("DELETE", `/api/admin/test-fixtures/runs/${encodeURIComponent(runId)}`);
    if (res.status !== 200) {
      const code = res.json?.code || `HTTP_${res.status}`;
      const message = res.json?.message || res.text || "cleanup run failed";
      const hint = res.json?.hint ? ` — ${res.json.hint}` : "";
      throw new FixtureClientError(
        `cleanup test fixture run ${runId} failed: ${res.status} ${code}: ${redactSecrets(message + hint, secrets)}`,
        res.status,
        code,
        res.json,
      );
    }
    return res.json;
  } finally {
    if (ownSession) await logoutQuietly(session);
  }
}

/** List the latest fixture runs (non-secret metadata only). */
export async function listRuns(opts = {}) {
  const session = opts._session || (await adminSession(opts));
  const ownSession = !opts._session;
  try {
    const res = await session.request("GET", "/api/admin/test-fixtures/runs");
    await session.ensureOk("list test fixture runs", res, [opts.adminPassword].filter(Boolean));
    return res.json;
  } finally {
    if (ownSession) await logoutQuietly(session);
  }
}

/** Manually sweep expired auto-cleanup runs (same logic as the TTL janitor). */
export async function cleanupExpired(opts = {}) {
  const session = opts._session || (await adminSession(opts));
  const ownSession = !opts._session;
  try {
    const res = await session.request("POST", "/api/admin/test-fixtures/cleanup-expired");
    await session.ensureOk("cleanup expired fixtures", res, [opts.adminPassword].filter(Boolean));
    return res.json;
  } finally {
    if (ownSession) await logoutQuietly(session);
  }
}

/**
 * The Shift-Left wrapper for E2E scripts:
 *
 *   await withFixtures(scenario, async ({ handles, run }) => {
 *     // use handles.accounts.a.password / handles.tokens.t.plaintext here
 *   }, { baseUrl, adminUsername, adminPassword, envFile });
 *
 * Creates the run, calls fn({ handles, run }), then ALWAYS cleans the run in a
 * finally block. If fn throws, the original error is rethrown after cleanup; if
 * cleanup itself fails, the cleanup error is thrown (never silently leaked).
 * The admin session is shared across create/cleanup/logout.
 */
export async function withFixtures(scenario, fn, opts = {}) {
  if (typeof fn !== "function") throw new Error("withFixtures requires a callback");
  const session = await adminSession(opts);
  const shared = { ...opts, _session: session };
  try {
    const { run, handles, baseUrl } = await createRun(scenario, shared);
    let fnError = null;
    try {
      await fn({ run, handles, baseUrl });
    } catch (err) {
      fnError = err;
    }
    let cleanupError = null;
    try {
      await cleanupRun(run.id, shared);
    } catch (err) {
      cleanupError = err;
    }
    if (fnError && cleanupError) {
      // Both failed: surface the cleanup failure (data may remain) and keep
      // the original message attached for diagnosis.
      const combined = new FixtureClientError(
        `${cleanupError.message} (original error: ${redactSecrets(fnError.message || String(fnError))})`,
        cleanupError.status ?? 0,
        cleanupError.code ?? "",
        cleanupError.body,
      );
      combined.cause = fnError;
      throw combined;
    }
    if (cleanupError) throw cleanupError;
    if (fnError) throw fnError;
    return run;
  } finally {
    await logoutQuietly(session);
  }
}

/** Pretty JSON with secrets masked unless revealSecrets is explicitly true. */
export function formatHandles(handles, { revealSecrets = false } = {}) {
  if (revealSecrets) return JSON.stringify(handles, null, 2);
  const clone = JSON.parse(JSON.stringify(handles ?? {}));
  for (const acc of Object.values(clone.accounts || {})) {
    if (acc.password) acc.password = "****";
  }
  for (const tok of Object.values(clone.tokens || {})) {
    if (tok.plaintext) tok.plaintext = "****";
  }
  for (const att of Object.values(clone.attachments || {})) {
    if (att.token?.plaintext) att.token.plaintext = "****";
  }
  return JSON.stringify(clone, null, 2);
}
