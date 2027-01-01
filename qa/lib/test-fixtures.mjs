// qa/lib/test-fixtures.mjs — Shift-Left test fixture client for ad-hoc E2E
// scripts (change feat-test-fixture-harness).
//
// Wraps the admin test-fixture API (POST/GET/DELETE /api/admin/test-fixtures/…):
//   - logs in as the internal admin (accounts login → SSO consent on the
//     accounts origin → hive session exchange on the hive origin), the same
//     browser handoff an admin does;
//   - creates a declarative run (accounts + multi-step data) transactionally;
//   - returns one-time handles (passwords/tokens) WITHOUT printing them;
//   - withFixtures(scenario, fn) ALWAYS cleans up in a finally block.
//
// Two origins (production):
//   - `baseUrl`     hive origin (default http://127.0.0.1:8804) — admin
//                   /api/admin/* calls + the anonymous sso/exchange leg;
//   - `accountsUrl` accounts origin (default derived from baseUrl: a `hive`
//                   host maps to `account`, e.g. https://hive.fde2e.com →
//                   https://account.fde2e.com; otherwise same as baseUrl) —
//                   /api/auth/login + /api/auth/sso/consent.
// Single-origin local dev (one 127.0.0.1:8804) works with accountsUrl=baseUrl.
// Cookies are host-only: each origin keeps its own jar, so the accounts cookie
// is never sent to the hive origin and vice versa (matching the browser).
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

// A lightweight cookie-carrying fetch wrapper (Node's fetch has no cookie jar).
// Cookies are HOST-ONLY (browser semantics): each origin (scheme://host:port)
// has its own jar, so an accounts-origin cookie never travels to the hive
// origin and vice versa.
class CookieJar {
  constructor() {
    this.byOrigin = new Map();
  }
  originOf(url) {
    try {
      return new URL(url).origin;
    } catch {
      return "";
    }
  }
  cookiesFor(url) {
    const origin = this.originOf(url);
    const jar = this.byOrigin.get(origin);
    if (!jar || jar.size === 0) return "";
    return [...jar.entries()].map(([k, v]) => `${k}=${v}`).join("; ");
  }
  setCookiesFor(url, setCookieLines) {
    const origin = this.originOf(url);
    let jar = this.byOrigin.get(origin);
    if (!jar) {
      jar = new Map();
      this.byOrigin.set(origin, jar);
    }
    for (const line of setCookieLines || []) {
      const first = String(line).split(";")[0];
      const eq = first.indexOf("=");
      if (eq <= 0) continue;
      const name = first.slice(0, eq).trim();
      const value = first.slice(eq + 1).trim();
      if (!value) jar.delete(name);
      else jar.set(name, value);
    }
    return jar;
  }
  clearFor(url) {
    this.byOrigin.delete(this.originOf(url));
  }
  get(url, name) {
    const jar = this.byOrigin.get(this.originOf(url));
    return jar ? jar.get(name) : undefined;
  }
}

function getSetCookies(res) {
  if (typeof res.headers.getSetCookie === "function") return res.headers.getSetCookie();
  const raw = res.headers.get("set-cookie");
  return raw ? [raw] : [];
}

function trimTrailingSlash(url) {
  return String(url || "").replace(/\/+$/, "");
}

/** Derive the accounts origin from the hive origin (hive.fde2e.com → account.fde2e.com). */
export function deriveAccountsUrl(baseUrl) {
  try {
    const u = new URL(baseUrl);
    const first = u.hostname.split(".")[0];
    let mapped = u.hostname;
    if (first === "hive") {
      mapped = ["account", ...u.hostname.split(".").slice(1)].join(".");
    } else if (first.endsWith("-hive")) {
      mapped = [first.slice(0, -"-hive".length) + "-account", ...u.hostname.split(".").slice(1)].join(".");
    }
    if (mapped !== u.hostname) {
      u.hostname = mapped;
    }
    return u.origin;
  } catch {
    return trimTrailingSlash(baseUrl);
  }
}

/** Resolve the two origins from options/env (see header comment). */
export function resolveOrigins(opts = {}) {
  const baseUrl = trimTrailingSlash(opts.baseUrl || process.env.HIVE_API_BASE_URL || DEFAULT_BASE_URL);
  let accountsUrl = opts.accountsUrl || opts.accountsBaseUrl || process.env.HIVE_ACCOUNTS_URL || "";
  if (!accountsUrl) {
    accountsUrl = deriveAccountsUrl(baseUrl);
  }
  return { apiBaseUrl: baseUrl, accountsUrl: trimTrailingSlash(accountsUrl) };
}

// The admin session wraps the two origins + host-only cookie jar. `request`
// targets the hive API origin (baseUrl); `accountsRequest` targets the
// accounts origin (used for login + SSO consent). `baseUrl` is kept as the
// hive origin for callers.
class CookieSession {
  constructor(baseUrl, accountsUrl) {
    this.baseUrl = trimTrailingSlash(baseUrl || DEFAULT_BASE_URL);
    this.accountsUrl = trimTrailingSlash(accountsUrl || deriveAccountsUrl(this.baseUrl));
    this.jar = new CookieJar();
  }

  async send(base, method, path, body, extraHeaders = {}) {
    const url = `${base}${path}`;
    const headers = { Accept: "application/json", ...extraHeaders };
    if (body !== undefined) headers["Content-Type"] = "application/json";
    const cookie = this.jar.cookiesFor(url);
    if (cookie) headers.Cookie = cookie;
    const res = await fetch(url, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    this.jar.setCookiesFor(url, getSetCookies(res));
    const text = await res.text();
    let json = null;
    try {
      json = text ? JSON.parse(text) : null;
    } catch {
      json = null;
    }
    return { status: res.status, json, text, headers: res.headers, url };
  }

  // Admin/hive-origin request (baseUrl).
  async request(method, path, body, extraHeaders = {}) {
    return this.send(this.baseUrl, method, path, body, extraHeaders);
  }

  // Accounts-origin request (login / SSO consent).
  async accountsRequest(method, path, body, extraHeaders = {}) {
    return this.send(this.accountsUrl, method, path, body, extraHeaders);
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
 * Log in as the admin and complete the browser handoff so the session can call
 * /api/admin/* on the hive origin:
 *
 *   1. accounts origin: POST /api/auth/login        (accounts session cookie)
 *   2. accounts origin: POST /api/auth/sso/consent (one-time sso_code; needs
 *      the accounts cookie — the accounts origin only sees its own cookies)
 *   3. hive origin:     POST /api/auth/sso/exchange {code} (anonymous; mints
 *      the hive host-only session cookie in the hive origin's jar)
 *
 * With a single local origin (accountsUrl == baseUrl) all three calls hit the
 * same host, exactly like the old behavior. Returns the authenticated
 * CookieSession.
 */
export async function adminSession(opts = {}) {
  const { apiBaseUrl, accountsUrl } = resolveOrigins(opts);
  const { username, password } = await resolveCredentials(opts);
  const secrets = [password];
  const session = new CookieSession(apiBaseUrl, accountsUrl);

  const login = await session.accountsRequest("POST", "/api/auth/login", {
    identifier: username,
    password,
  });
  await session.ensureOk("admin login", login, secrets);
  if (login.json?.mustChangePassword) {
    throw new Error("admin account must change its initial password before test fixtures can be used");
  }
  const consent = await session.accountsRequest("POST", "/api/auth/sso/consent", {
    redirectTo: "/",
  });
  await session.ensureOk("sso consent", consent, secrets);
  const code = consent.json?.ssoCode;
  if (!code) throw new Error("sso consent returned no ssoCode");
  // The exchange is anonymous and must run on the hive origin so the minted
  // session cookie lands in the hive host-only jar (audience=hive).
  const exchange = await session.request("POST", "/api/auth/sso/exchange", { code });
  await session.ensureOk("sso exchange", exchange, secrets);
  return session;
}

async function logoutQuietly(session) {
  // Best effort: log out the hive session (and the accounts session when a
  // separate accounts origin was used). Failures must never mask the result.
  try {
    await session.request("POST", "/api/auth/logout");
  } catch {
    // ignore
  }
  if (session.accountsUrl !== session.baseUrl) {
    try {
      await session.accountsRequest("POST", "/api/auth/logout");
    } catch {
      // ignore
    }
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
