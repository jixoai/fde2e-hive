/**
 * auth（spec「login 两条路径」「logout 与 whoami」）：回环 PKCE（state 校验/端口回退/兑换失败）、
 * 粘贴令牌（stdin/掩码路径）、logout（best-effort 撤销 + env 来源）、introspect（签名契约）。
 */
import { createHash, createHmac } from "node:crypto";
import { mkdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import net from "node:net";
import path from "node:path";
import { afterEach, describe, expect, test } from "vitest";
import { credentialsPath } from "../src/lib/paths.ts";
import { runCli } from "../src/lib/runtime/run.ts";
import {
  createSandbox,
  fakeStdin,
  memoryStream,
  parseAuthorizeUrl,
  runCliCaptured,
  startFakeApi,
  type Sandbox,
} from "./helpers.ts";

const sandboxes: Sandbox[] = [];
function sandbox(extraEnv: Record<string, string | undefined> = {}): Sandbox {
  const box = createSandbox(extraEnv);
  sandboxes.push(box);
  return box;
}
afterEach(() => {
  for (const box of sandboxes.splice(0)) box.cleanup();
});

const ME_PAYLOAD = {
  account: { id: "u1", username: "alice", kind: "personal", parentAccountId: null, banned: false },
  mustChangePassword: false,
  capabilities: [{ capability: "domains:read" }],
};

function meHandler() {
  return (hit: { method: string; path: string }, reply: { json: (s: number, p: unknown) => void }): boolean => {
    if (hit.method === "GET" && hit.path === "/api/auth/me") {
      reply.json(200, ME_PAYLOAD);
      return true;
    }
    return false;
  };
}

function seedCredentials(box: Sandbox, payload: Record<string, unknown>): string {
  const file = credentialsPath(box.env);
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(
    file,
    JSON.stringify({ schemaVersion: 1, createdAt: new Date().toISOString(), ...payload }, null, 2),
    { mode: 0o600 },
  );
  return file;
}

async function waitFor(condition: () => boolean, timeoutMs = 5000): Promise<void> {
  const start = Date.now();
  while (!condition()) {
    if (Date.now() - start > timeoutMs) throw new Error("waitFor 超时");
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
}

describe("hive auth login：粘贴令牌路径（B）", () => {
  test("--token - 从 stdin 读取 → whoami 校验 → 落盘 0600；令牌不出现在任何输出", async () => {
    const box = sandbox();
    const api = await startFakeApi(meHandler());
    try {
      const token = "hive_PastedToken_9f3a";
      const result = await runCliCaptured(["auth", "login", "--token", "-"], {
        env: { ...box.env, HIVE_API_URL: api.baseUrl },
        stdin: `${token}\n`,
      });
      expect(result.exitCode).toBe(0);
      expect(api.hits.some((hit) => hit.path === "/api/auth/me")).toBe(true);
      const whoamiHit = api.hits.find((hit) => hit.path === "/api/auth/me");
      expect(whoamiHit?.headers.authorization).toBe(`Bearer ${token}`);
      expect(result.stdout).not.toContain(token);
      expect(result.stderr).not.toContain(token);
      expect(result.stderr).toContain("登录成功");
      const file = credentialsPath(box.env);
      expect(statSync(file).mode & 0o777).toBe(0o600);
      const stored = JSON.parse(readFileSync(file, "utf8")) as { token: string };
      expect(stored.token).toBe(token);
      // stdout 为 whoami 快照（结构化输出）
      expect(JSON.parse(result.stdout).user.id).toBe("u1");
    } finally {
      await api.close();
    }
  });

  test("校验失败（whoami 401）→ 不留痕（无凭据文件）+ 错误块", async () => {
    const box = sandbox();
    const token = "hive_InvalidToken_zzz";
    const api = await startFakeApi((hit, reply) => {
      if (hit.path === "/api/auth/me") {
        reply.json(401, { code: "E_UNAUTHENTICATED", message: "请先登录" });
        return true;
      }
      return false;
    });
    try {
      const result = await runCliCaptured(["auth", "login", "--token", token], {
        env: { ...box.env, HIVE_API_URL: api.baseUrl },
      });
      expect(result.exitCode).toBe(1);
      expect(result.stderr).toContain("[E_UNAUTHENTICATED]");
      expect(result.stderr).toContain("hive auth login");
      expect(result.stderr).not.toContain(token);
      expect(result.stdout).not.toContain(token);
      expect(() => readFileSync(credentialsPath(box.env), "utf8")).toThrow();
    } finally {
      await api.close();
    }
  });

  test("非 TTY 且未给 --token → 立即 exit 1，含两条指引（--token - / HIVE_API_TOKEN）", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["auth", "login"], { env: box.env });
    expect(result.exitCode).toBe(1);
    expect(result.stdout).toBe("");
    expect(result.stderr).toContain("--token -");
    expect(result.stderr).toContain("HIVE_API_TOKEN");
  });
});

describe("hive auth login：回环 PKCE 路径（A）", () => {
  test("授权成功：URL 含 port/state/challenge；state 校验通过 → 兑换 → 落盘", async () => {
    const box = sandbox();
    const api = await startFakeApi((hit, reply) => {
      if (hit.method === "POST" && hit.path === "/api/cli/token") {
        reply.json(200, {
          token: "hive_LoopbackToken_001",
          tokenId: "tok-1",
          name: "cli-host",
          scopes: ["account:read"],
          expiresAt: "2099-01-01T00:00:00.000Z",
        });
        return true;
      }
      return meHandler()(hit, reply);
    });
    try {
      const stdout = memoryStream();
      const stderr = memoryStream();
      const runPromise = runCli({
        argv: ["auth", "login", "--no-browser", "--timeout", "5"],
        env: { ...box.env, HIVE_API_URL: api.baseUrl, HIVE_WEB_URL: api.baseUrl },
        stdin: fakeStdin(),
        stdout,
        stderr,
        interactive: true,
      });
      await waitFor(() => stderr.text().includes("/cli/authorize"));
      const authorizeUrl = parseAuthorizeUrl(stderr.text());
      expect(authorizeUrl.searchParams.get("method")).toBe("S256");
      const port = authorizeUrl.searchParams.get("port");
      const state = authorizeUrl.searchParams.get("state");
      expect(port).toBeTruthy();
      expect(state).toHaveLength(32);
      const callback = await fetch(`http://127.0.0.1:${port}/callback?code=test-code&state=${state}`);
      expect(callback.status).toBe(200);
      const exitCode = await runPromise;
      expect(exitCode).toBe(0);
      const exchangeHit = api.hits.find((hit) => hit.path === "/api/cli/token");
      expect(exchangeHit).toBeDefined();
      const exchangeBody = JSON.parse(exchangeHit?.body ?? "{}") as { code: string; codeVerifier: string };
      expect(exchangeBody.code).toBe("test-code");
      expect(exchangeBody.codeVerifier.length).toBeGreaterThanOrEqual(40);
      expect(stderr.text()).toContain("登录成功");
      expect(JSON.parse(stdout.text()).user.username).toBe("alice");
      const stored = JSON.parse(readFileSync(credentialsPath(box.env), "utf8")) as {
        token: string;
        tokenId: string;
        scopes: string[];
      };
      expect(stored.token).toBe("hive_LoopbackToken_001");
      expect(stored.tokenId).toBe("tok-1");
      expect(stored.scopes).toEqual(["account:read"]);
    } finally {
      await api.close();
    }
  });

  test("state 不符 → 拒绝且不落盘（exit 1）", async () => {
    const box = sandbox();
    const api = await startFakeApi(meHandler());
    try {
      const stderr = memoryStream();
      const runPromise = runCli({
        argv: ["auth", "login", "--no-browser", "--timeout", "5"],
        env: { ...box.env, HIVE_API_URL: api.baseUrl, HIVE_WEB_URL: api.baseUrl },
        stdin: fakeStdin(),
        stdout: memoryStream(),
        stderr,
        interactive: true,
      });
      await waitFor(() => stderr.text().includes("/cli/authorize"));
      const authorizeUrl = parseAuthorizeUrl(stderr.text());
      const port = authorizeUrl.searchParams.get("port");
      const response = await fetch(`http://127.0.0.1:${port}/callback?code=evil&state=deadbeef`);
      expect(response.status).toBe(400);
      expect(await runPromise).toBe(1);
      expect(stderr.text()).toContain("state 校验失败");
      expect(() => readFileSync(credentialsPath(box.env), "utf8")).toThrow();
      expect(api.hits.some((hit) => hit.path === "/api/cli/token")).toBe(false);
    } finally {
      await api.close();
    }
  });

  test("code 兑换失败（重放/过期，服务端 400）→ 不落盘", async () => {
    const box = sandbox();
    const api = await startFakeApi((hit, reply) => {
      if (hit.method === "POST" && hit.path === "/api/cli/token") {
        reply.json(400, { code: "E_VALIDATION", message: "code 已使用或过期" });
        return true;
      }
      return false;
    });
    try {
      const stderr = memoryStream();
      const runPromise = runCli({
        argv: ["auth", "login", "--no-browser", "--timeout", "5"],
        env: { ...box.env, HIVE_API_URL: api.baseUrl, HIVE_WEB_URL: api.baseUrl },
        stdin: fakeStdin(),
        stdout: memoryStream(),
        stderr,
        interactive: true,
      });
      await waitFor(() => stderr.text().includes("/cli/authorize"));
      const url = parseAuthorizeUrl(stderr.text());
      await fetch(`http://127.0.0.1:${url.searchParams.get("port")}/callback?code=replayed&state=${url.searchParams.get("state")}`);
      expect(await runPromise).toBe(1);
      expect(stderr.text()).toContain("[E_VALIDATION]");
      expect(() => readFileSync(credentialsPath(box.env), "utf8")).toThrow();
    } finally {
      await api.close();
    }
  });

  test("--callback-port 被占用 → 警告并回退随机口（流程仍成功）", async () => {
    const box = sandbox();
    const occupied = net.createServer();
    await new Promise<void>((resolve) => occupied.listen(0, "127.0.0.1", resolve));
    const occupiedPort = (occupied.address() as net.AddressInfo).port;
    const api = await startFakeApi((hit, reply) => {
      if (hit.method === "POST" && hit.path === "/api/cli/token") {
        reply.json(200, { token: "hive_FallbackToken" });
        return true;
      }
      return meHandler()(hit, reply);
    });
    try {
      const stderr = memoryStream();
      const runPromise = runCli({
        argv: ["auth", "login", "--no-browser", "--timeout", "5", "--callback-port", String(occupiedPort)],
        env: { ...box.env, HIVE_API_URL: api.baseUrl, HIVE_WEB_URL: api.baseUrl },
        stdin: fakeStdin(),
        stdout: memoryStream(),
        stderr,
        interactive: true,
      });
      await waitFor(() => stderr.text().includes("/cli/authorize"));
      const url = parseAuthorizeUrl(stderr.text());
      expect(Number(url.searchParams.get("port"))).not.toBe(occupiedPort);
      expect(stderr.text()).toContain("被占用");
      await fetch(`http://127.0.0.1:${url.searchParams.get("port")}/callback?code=ok&state=${url.searchParams.get("state")}`);
      expect(await runPromise).toBe(0);
    } finally {
      await api.close();
      await new Promise<void>((resolve) => occupied.close(() => resolve()));
    }
  });
});

describe("hive auth logout", () => {
  test("含 tokenId：best-effort 服务端撤销（DELETE 命中）→ 本地文件删除", async () => {
    const box = sandbox();
    const file = seedCredentials(box, { token: "hive_StoredToken", tokenId: "tok-42" });
    const api = await startFakeApi((hit, reply) => {
      if (hit.method === "DELETE" && hit.path === "/api/tokens/tok-42") {
        reply.json(200, { ok: true, revoked: true, apiKey: null });
        return true;
      }
      return false;
    });
    try {
      const result = await runCliCaptured(["auth", "logout"], { env: { ...box.env, HIVE_API_URL: api.baseUrl } });
      expect(result.exitCode).toBe(0);
      expect(api.hits.some((hit) => hit.method === "DELETE" && hit.path === "/api/tokens/tok-42")).toBe(true);
      expect(result.stderr).toContain("已退出登录");
      expect(() => readFileSync(file, "utf8")).toThrow();
    } finally {
      await api.close();
    }
  });

  test("服务端撤销失败 → 警告但本地仍删除（不阻塞）", async () => {
    const box = sandbox();
    const file = seedCredentials(box, { token: "hive_StoredToken2", tokenId: "tok-43" });
    const api = await startFakeApi((hit, reply) => {
      if (hit.method === "DELETE") {
        reply.json(500, { code: "E_INTERNAL", message: "boom" });
        return true;
      }
      return false;
    });
    try {
      const result = await runCliCaptured(["auth", "logout"], { env: { ...box.env, HIVE_API_URL: api.baseUrl } });
      expect(result.exitCode).toBe(0);
      expect(result.stderr).toContain("服务端撤销未完成");
      expect(() => readFileSync(file, "utf8")).toThrow();
    } finally {
      await api.close();
    }
  });

  test("env 来源：logout 不影响 HIVE_API_TOKEN（警告；--quiet 下仍显示）", async () => {
    const box = sandbox({ HIVE_API_TOKEN: "hive_EnvToken" });
    const result = await runCliCaptured(["auth", "logout", "--quiet"], { env: box.env });
    expect(result.exitCode).toBe(0);
    expect(result.stderr).toContain("HIVE_API_TOKEN");
    expect(result.stderr).not.toContain("✓");
  });

  test("无凭据：幂等成功", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["auth", "logout"], { env: box.env });
    expect(result.exitCode).toBe(0);
    expect(result.stderr).toContain("本地无凭据");
  });
});

describe("hive auth introspect（服务级；隐藏）", () => {
  test("缺服务密钥 → exit 1 明确报错", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["auth", "introspect"], { env: box.env, stdin: "session-cookie\n" });
    expect(result.exitCode).toBe(1);
    expect(result.stderr).toContain("未配置服务密钥");
    expect(result.stdout).toBe("");
  });

  test("签名经独立实现复算通过；凭据经 stdin（不入 argv）", async () => {
    const box = sandbox({ SERVICE_SECRET: "test-service-secret" });
    const cookie = "sid=inline-test";
    const api = await startFakeApi((hit, reply) => {
      if (hit.method === "POST" && hit.path === "/v1/introspect") {
        // 独立复算（文档格式：v1\nMETHOD\nPATH\nTS\nsha256(body)）
        const ts = String(hit.headers["x-hive-ts"] ?? "");
        const bodyHash = createHash("sha256").update(hit.body).digest("hex");
        const signing = ["v1", "POST", "/v1/introspect", ts, bodyHash].join("\n");
        const expected = createHmac("sha256", "test-service-secret").update(signing).digest("hex");
        const provided = String(hit.headers["x-hive-sign"] ?? "");
        reply.json(200, { ok: provided === expected, receivedCookie: JSON.parse(hit.body).cookie });
        return true;
      }
      return false;
    });
    try {
      const result = await runCliCaptured(["auth", "introspect"], {
        env: { ...box.env, HIVE_API_URL: api.baseUrl },
        stdin: `${cookie}\n`,
      });
      expect(result.exitCode).toBe(0);
      const payload = JSON.parse(result.stdout) as { ok: boolean; receivedCookie: string };
      expect(payload.ok).toBe(true);
      expect(payload.receivedCookie).toBe(cookie);
      expect(result.stderr).not.toContain("test-service-secret");
      expect(result.stderr).not.toContain(cookie);
    } finally {
      await api.close();
    }
  });

  test("--dry-run 零请求", async () => {
    const box = sandbox({ SERVICE_SECRET: "test-service-secret" });
    const api = await startFakeApi();
    try {
      const result = await runCliCaptured(["auth", "introspect", "--dry-run"], {
        env: { ...box.env, HIVE_API_URL: api.baseUrl },
      });
      expect(result.exitCode).toBe(0);
      expect(api.hits).toEqual([]);
      expect(JSON.parse(result.stdout).dryRun).toBe(true);
    } finally {
      await api.close();
    }
  });
});
