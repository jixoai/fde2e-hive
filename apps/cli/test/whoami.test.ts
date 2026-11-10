/**
 * hive auth whoami（spec「logout 与 whoami」「凭据存储、优先级」）：
 * 未认证 JSON authSource=none + exit 1；env 优先于存储；凭据元数据回显；401 错误块。
 */
import { mkdirSync, writeFileSync } from "node:fs";
import path from "node:path";
import { afterEach, describe, expect, test } from "vitest";
import { credentialsPath } from "../src/lib/paths.ts";
import { createSandbox, runCliCaptured, startFakeApi, type Sandbox } from "./helpers.ts";

const sandboxes: Sandbox[] = [];
function sandbox(extraEnv: Record<string, string | undefined> = {}): Sandbox {
  const box = createSandbox(extraEnv);
  sandboxes.push(box);
  return box;
}
afterEach(() => {
  for (const box of sandboxes.splice(0)) box.cleanup();
});

function seedCredentials(box: Sandbox, payload: Record<string, unknown>): void {
  const file = credentialsPath(box.env);
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, JSON.stringify({ schemaVersion: 1, createdAt: new Date().toISOString(), ...payload }, null, 2), "utf8");
}

const ME_PAYLOAD = {
  account: { id: "u1", username: "alice", kind: "personal", parentAccountId: null, banned: false },
  mustChangePassword: false,
  capabilities: [{ capability: "domains:read" }, { capability: "tunnels:read" }],
};

describe("hive auth whoami", () => {
  test("未认证：JSON 含 authSource=none 且 exit 1；stderr 指路 hive auth login", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["auth", "whoami"], { env: box.env });
    expect(result.exitCode).toBe(1);
    const payload = JSON.parse(result.stdout) as { authSource: string; user: unknown; token: unknown };
    expect(payload.authSource).toBe("none");
    expect(payload.user).toBeNull();
    expect(payload.token).toBeNull();
    expect(result.stderr).toContain("hive auth login");
  });

  test("env 令牌优先于存储凭据（authSource=env-token；Bearer 用 env 值）", async () => {
    const box = sandbox({ HIVE_API_TOKEN: "hive_EnvPriorityToken" });
    seedCredentials(box, { token: "hive_StoredLowerPriority", tokenId: "tok-stored" });
    const api = await startFakeApi((hit, reply) => {
      if (hit.path === "/api/auth/me") {
        reply.json(200, ME_PAYLOAD);
        return true;
      }
      return false;
    });
    try {
      const result = await runCliCaptured(["auth", "whoami"], { env: { ...box.env, HIVE_API_URL: api.baseUrl } });
      expect(result.exitCode).toBe(0);
      expect(api.hits[0]?.headers.authorization).toBe("Bearer hive_EnvPriorityToken");
      const payload = JSON.parse(result.stdout) as {
        authSource: string;
        user: { username: string; status: string };
        capabilities: string[];
        apiBase: string;
        token: unknown;
      };
      expect(payload.authSource).toBe("env-token");
      expect(payload.user.username).toBe("alice");
      expect(payload.user.status).toBe("active");
      expect(payload.capabilities).toEqual(["domains:read", "tunnels:read"]);
      expect(payload.token).toBeNull();
      expect(payload.apiBase).toBe(api.baseUrl);
    } finally {
      await api.close();
    }
  });

  test("存储凭据：authSource=stored-token 且回显令牌元数据（不含明文）", async () => {
    const box = sandbox();
    seedCredentials(box, {
      token: "hive_StoredTokenMeta",
      tokenId: "tok-7",
      name: "cli-host",
      scopes: ["account:read"],
      expiresAt: "2099-01-01T00:00:00.000Z",
    });
    const api = await startFakeApi((hit, reply) => {
      if (hit.path === "/api/auth/me") {
        reply.json(200, ME_PAYLOAD);
        return true;
      }
      return false;
    });
    try {
      const result = await runCliCaptured(["auth", "whoami"], { env: { ...box.env, HIVE_API_URL: api.baseUrl } });
      expect(result.exitCode).toBe(0);
      const payload = JSON.parse(result.stdout) as {
        authSource: string;
        token: { id: string; name: string; scopes: string[]; expiresAt: string };
      };
      expect(payload.authSource).toBe("stored-token");
      expect(payload.token.id).toBe("tok-7");
      expect(payload.token.name).toBe("cli-host");
      expect(payload.token.scopes).toEqual(["account:read"]);
      expect(result.stdout).not.toContain("hive_StoredTokenMeta");
      expect(result.stderr).not.toContain("hive_StoredTokenMeta");
    } finally {
      await api.close();
    }
  });

  test("强改密门（403 E_PASSWORD_CHANGE_REQUIRED）：错误块含网页改密指路", async () => {
    const box = sandbox({ HIVE_API_TOKEN: "hive_MustChangeToken" });
    const api = await startFakeApi((hit, reply) => {
      if (hit.path === "/api/auth/me") {
        reply.json(403, { code: "E_PASSWORD_CHANGE_REQUIRED", message: "请先修改初始密码" });
        return true;
      }
      return false;
    });
    try {
      const result = await runCliCaptured(["auth", "whoami"], { env: { ...box.env, HIVE_API_URL: api.baseUrl } });
      expect(result.exitCode).toBe(1);
      expect(result.stderr).toContain("[E_PASSWORD_CHANGE_REQUIRED]");
      expect(result.stderr).toContain("网页端");
      expect(result.stderr).not.toContain("hive_MustChangeToken");
    } finally {
      await api.close();
    }
  });

  test("请求经 Bearer 走目录路由（authMe path 与 openapi 一致）", async () => {
    const box = sandbox({ HIVE_API_TOKEN: "hive_PathCheck" });
    const api = await startFakeApi((hit, reply) => {
      if (hit.path === "/api/auth/me") {
        reply.json(200, ME_PAYLOAD);
        return true;
      }
      return false;
    });
    try {
      await runCliCaptured(["auth", "whoami"], { env: { ...box.env, HIVE_API_URL: api.baseUrl } });
      expect(api.hits.every((hit) => hit.path === "/api/auth/me")).toBe(true);
    } finally {
      await api.close();
    }
  });
});
