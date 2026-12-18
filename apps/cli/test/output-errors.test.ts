/**
 * 输出与错误契约（spec「结构化输出契约」「人读输出、颜色与 stdout/stderr 纪律」「错误文案、退出码」）：
 * stdout 只放命令输出（空结果为空）、成功行/警告全走 stderr、颜色降级字节等价、
 * --quiet 边界、--dry-run 零网络、保留名/未知选项严格拒绝、错误映射与脱敏。
 */
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterEach, describe, expect, test } from "vitest";
import { runCli } from "../src/lib/runtime/run.ts";
import { stripAnsi } from "../src/lib/ui/theme.ts";
import { createSandbox, memoryStream, runCliCaptured, startFakeApi, type Sandbox } from "./helpers.ts";

const sandboxes: Sandbox[] = [];
function sandbox(extraEnv: Record<string, string | undefined> = {}): Sandbox {
  const box = createSandbox(extraEnv);
  sandboxes.push(box);
  return box;
}
afterEach(() => {
  for (const box of sandboxes.splice(0)) box.cleanup();
});

const TOKEN_SENTINEL = "hive_SentinelToken_a1b2c3";

describe("stdout/stderr 纪律", () => {
  test("变更命令：stdout 只有 JSON，成功行在 stderr（--quiet 隐藏成功行）", async () => {
    const box = sandbox();
    const payload = { token: TOKEN_SENTINEL, apiKey: { id: "tok-1", name: "demo" } };
    const api = await startFakeApi((hit, reply) => {
      if (hit.method === "POST" && hit.path === "/api/tokens") {
        reply.json(201, payload);
        return true;
      }
      return false;
    });
    try {
      const env = { ...box.env, HIVE_API_URL: api.baseUrl };
      const loud = await runCliCaptured(["tokens", "create", "--name", "demo"], { env });
      expect(loud.exitCode).toBe(0);
      expect(loud.stdout).toBe(`${JSON.stringify(payload)}\n`); // 非 TTY → 单行压缩
      expect(loud.stdout).not.toContain("✓");
      expect(loud.stderr).toContain("✓");
      // 一次性明文：stdout 恰出现一次；stderr 绝不出现
      expect(loud.stdout.split(TOKEN_SENTINEL).length - 1).toBe(1);
      expect(loud.stderr).not.toContain(TOKEN_SENTINEL);

      const silent = await runCliCaptured(["tokens", "create", "--name", "demo", "--quiet"], { env });
      expect(silent.exitCode).toBe(0);
      expect(silent.stderr).toBe("");
      expect(silent.stdout).toBe(`${JSON.stringify(payload)}\n`);
    } finally {
      await api.close();
    }
  });

  test("null 结果：stdout 完全为空，退出码 0，成功行走 stderr", async () => {
    const box = sandbox({ HIVE_API_TOKEN: "hive_AnyToken" });
    const api = await startFakeApi((hit, reply) => {
      if (hit.method === "DELETE" && hit.path === "/api/tunnels/t-1") {
        reply.text(200, "null");
        return true;
      }
      return false;
    });
    try {
      const result = await runCliCaptured(["tunnels", "revoke", "t-1", "--force"], {
        env: { ...box.env, HIVE_API_URL: api.baseUrl },
      });
      expect(result.exitCode).toBe(0);
      expect(result.stdout).toBe("");
      expect(result.stderr).toContain("✓");
    } finally {
      await api.close();
    }
  });

  test("TTY 美化 vs NO_COLOR：着色不改写数据（stripAnsi 后字节等价）", async () => {
    const box = sandbox();
    const payload = { items: [{ fqdn: "demo.site.fde2e.com", port: 443 }], total: 1 };
    const api = await startFakeApi((hit, reply) => {
      if (hit.method === "GET" && hit.path === "/api/tunnels") {
        reply.json(200, payload);
        return true;
      }
      return false;
    });
    try {
      // 沙箱环境可能带 TERM=dumb（CI 常驻）：显式给可着色终端语义
      const env: Record<string, string | undefined> = { ...box.env, HIVE_API_URL: api.baseUrl, HIVE_API_TOKEN: "hive_T", TERM: "xterm-256color" };
      // This assertion checks the default TTY color path, so isolate the host's
      // opt-out even when the developer/CI shell exports NO_COLOR globally.
      delete env.NO_COLOR;
      const coloredStdout = memoryStream({ isTTY: true });
      await runCli({
        argv: ["tunnels", "list"],
        env,
        stdin: undefined,
        stdout: coloredStdout,
        stderr: memoryStream({ isTTY: true }),
        interactive: false,
      });
      const pretty = `${JSON.stringify(payload, null, 2)}\n`;
      expect(stripAnsi(coloredStdout.text())).toBe(pretty);
      expect(coloredStdout.text()).not.toBe(pretty); // TTY 默认有色（美化高亮生效）

      const plainStdout = memoryStream({ isTTY: true });
      await runCli({
        argv: ["tunnels", "list"],
        env: { ...env, NO_COLOR: "1" },
        stdout: plainStdout,
        stderr: memoryStream({ isTTY: true }),
        interactive: false,
      });
      expect(plainStdout.text()).toBe(pretty); // 无颜色时与 JSON 原文等价
    } finally {
      await api.close();
    }
  });

  test("--dry-run 零网络（读/写都接受，读无害）", async () => {
    const box = sandbox({ HIVE_API_TOKEN: "hive_T" });
    const api = await startFakeApi();
    try {
      const env = { ...box.env, HIVE_API_URL: api.baseUrl };
      const write = await runCliCaptured(
        ["tunnels", "create", "--service-slug", "app", "--dry-run"],
        { env },
      );
      expect(write.exitCode).toBe(0);
      const plan = JSON.parse(write.stdout) as { dryRun: boolean; method: string; path: string; body: { serviceSlug: string } };
      expect(plan.dryRun).toBe(true);
      expect(plan.method).toBe("POST");
      expect(plan.path).toBe("/api/tunnels");
      expect(plan.body.serviceSlug).toBe("app");

      const read = await runCliCaptured(["tunnels", "list", "--page", "2", "--dry-run"], { env });
      expect(read.exitCode).toBe(0);
      expect(JSON.parse(read.stdout).query).toEqual({ page: "2" });

      const destructive = await runCliCaptured(["tunnels", "revoke", "t-1", "--dry-run"], { env });
      expect(destructive.exitCode).toBe(0);
      expect(JSON.parse(destructive.stdout).path).toBe("/api/tunnels/t-1");
      expect(api.hits).toEqual([]);
    } finally {
      await api.close();
    }
  });

  test("--body @file 与字段旗标合并（字段优先）", async () => {
    const box = sandbox({ HIVE_API_TOKEN: "hive_T" });
    const api = await startFakeApi((hit, reply) => {
      if (hit.method === "POST" && hit.path === "/api/tunnels") {
        reply.json(201, { ok: true });
        return true;
      }
      return false;
    });
    const dir = mkdtempSync(path.join(tmpdir(), "hive-cli-body-"));
    try {
      const file = path.join(dir, "body.json");
      writeFileSync(file, JSON.stringify({ serviceSlug: "web", targetHost: "127.0.0.1" }), "utf8");
      const result = await runCliCaptured(
        ["tunnels", "create", "--service-slug", "app", "--body", `@${file}`],
        { env: { ...box.env, HIVE_API_URL: api.baseUrl }, cwd: dir },
      );
      expect(result.exitCode).toBe(0);
      const sent = JSON.parse(api.hits[0]?.body ?? "{}") as { serviceSlug: string; targetHost: string };
      expect(sent.serviceSlug).toBe("app"); // 字段旗标优先
      expect(sent.targetHost).toBe("127.0.0.1"); // --body 其余字段保留
    } finally {
      rmSync(dir, { recursive: true, force: true });
      await api.close();
    }
  });
});

describe("严格解析与保留名", () => {
  test("--json 未注册被拒（exit 2，stdout 空）", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["tunnels", "list", "--json"], { env: box.env });
    expect(result.exitCode).toBe(2);
    expect(result.stdout).toBe("");
    expect(result.stderr).toContain("--json");
  });

  test("--yes/-y/--skip-confirmation 一律未知选项（不提供确认绕过变体）", async () => {
    const box = sandbox();
    for (const flag of ["--yes", "-y", "--skip-confirmation"]) {
      const result = await runCliCaptured(["tunnels", "revoke", "t1", flag], { env: box.env });
      expect(result.exitCode).toBe(2);
    }
  });

  test("未知首词按产品派发 → 127（stdout 空）；未知选项/多余位置参数 → exit 2", async () => {
    const box = sandbox();
    const unknownCommand = await runCliCaptured(["not-a-command"], { env: box.env });
    expect(unknownCommand.exitCode).toBe(127);
    expect(unknownCommand.stdout).toBe("");
    expect(unknownCommand.stderr).toContain("products list");
    const unknownOption = await runCliCaptured(["tunnels", "list", "--nope"], { env: box.env });
    expect(unknownOption.exitCode).toBe(2);
    const extra = await runCliCaptured(["tunnels", "list", "surplus"], { env: box.env });
    expect(extra.exitCode).toBe(2);
    expect(extra.stderr).toContain("多余的参数");
  });

  test("非法枚举值 → exit 2 并列出合法值", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["tunnels", "create", "--service-slug", "nope"], { env: box.env });
    expect(result.exitCode).toBe(2);
    expect(result.stderr).toContain("app|web");
  });

  test("缺必填旗标（非 TTY）→ 统一 `--<flag> is required`（枚举附 choices）exit 2", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["tunnels", "create"], { env: box.env });
    expect(result.exitCode).toBe(2);
    expect(result.stderr).toContain("--service-slug is required");
    expect(result.stderr).toContain("可选值");
  });
});

describe("破坏性确认", () => {
  test("非交互未给 --force → 精确文案 + exit 1；给 --force 才执行", async () => {
    const box = sandbox({ HIVE_API_TOKEN: "hive_T" });
    const api = await startFakeApi((hit, reply) => {
      if (hit.method === "DELETE") {
        reply.json(200, { ok: true, revoked: true, apiKey: null });
        return true;
      }
      return false;
    });
    try {
      const env = { ...box.env, HIVE_API_URL: api.baseUrl };
      const blocked = await runCliCaptured(["tunnels", "revoke", "t-1"], { env });
      expect(blocked.exitCode).toBe(1);
      expect(blocked.stderr).toContain("non-interactive; pass --force to confirm");
      expect(api.hits).toEqual([]);

      const forced = await runCliCaptured(["tunnels", "revoke", "t-1", "--force"], { env });
      expect(forced.exitCode).toBe(0);
      expect(api.hits.length).toBe(1);
    } finally {
      await api.close();
    }
  });

  test("交互拒绝确认 → `└ Aborted.` + exit 1（零请求）", async () => {
    const box = sandbox({ HIVE_API_TOKEN: "hive_T" });
    const api = await startFakeApi();
    try {
      const result = await runCliCaptured(["tunnels", "revoke", "t-1"], {
        env: { ...box.env, HIVE_API_URL: api.baseUrl },
        interactive: true,
        ask: {
          text: async () => "",
          masked: async () => "",
          select: async () => "",
          confirm: async () => false,
        },
      });
      expect(result.exitCode).toBe(1);
      expect(result.stderr).toContain("└ Aborted.");
      expect(api.hits).toEqual([]);
    } finally {
      await api.close();
    }
  });
});

describe("错误文案与脱敏", () => {
  test("401 → [code] + HTTP 401 + hive auth login 指路；stdout 空；令牌明文不泄漏", async () => {
    const box = sandbox({ HIVE_API_TOKEN: TOKEN_SENTINEL });
    const api = await startFakeApi((_hit, reply) => {
      reply.json(401, { code: "E_UNAUTHENTICATED", message: "请先登录" });
      return true;
    });
    try {
      const result = await runCliCaptured(["domains", "list"], { env: { ...box.env, HIVE_API_URL: api.baseUrl } });
      expect(result.exitCode).toBe(1);
      expect(result.stdout).toBe("");
      expect(result.stderr).toContain("[E_UNAUTHENTICATED]");
      expect(result.stderr).toContain("HTTP 401 Unauthorized");
      expect(result.stderr).toContain("hive auth login");
      expect(result.stderr).not.toContain(TOKEN_SENTINEL);
      expect(result.stdout).not.toContain(TOKEN_SENTINEL);
    } finally {
      await api.close();
    }
  });

  test("403 E_TOKEN_SCOPE → 指引补 scope", async () => {
    const box = sandbox({ HIVE_API_TOKEN: "hive_ScopeLimited" });
    const api = await startFakeApi((_hit, reply) => {
      reply.json(403, { code: "E_TOKEN_SCOPE", message: "令牌 scope 不足" });
      return true;
    });
    try {
      const result = await runCliCaptured(["tunnels", "create", "--service-slug", "app"], {
        env: { ...box.env, HIVE_API_URL: api.baseUrl },
      });
      expect(result.exitCode).toBe(1);
      expect(result.stderr).toContain("[E_TOKEN_SCOPE]");
      expect(result.stderr).toContain("tokens create");
    } finally {
      await api.close();
    }
  });

  test("429 → Retry-After 秒数提示", async () => {
    const box = sandbox({ HIVE_API_TOKEN: "hive_RateLimited" });
    const api = await startFakeApi((_hit, reply) => {
      reply.json(429, { code: "E_RATE_LIMITED", message: "请求过于频繁" }, { "retry-after": "17" });
      return true;
    });
    try {
      const result = await runCliCaptured(["domains", "list"], { env: { ...box.env, HIVE_API_URL: api.baseUrl } });
      expect(result.exitCode).toBe(1);
      expect(result.stderr).toContain("[E_RATE_LIMITED]");
      expect(result.stderr).toContain("17 秒");
    } finally {
      await api.close();
    }
  });

  test("5xx → 服务端错误提示；网络不可达 → 连接失败文案（exit 1）", async () => {
    const box = sandbox({ HIVE_API_TOKEN: "hive_T" });
    const api = await startFakeApi((_hit, reply) => {
      reply.json(500, { code: "E_INTERNAL", message: "boom" });
      return true;
    });
    const doomed = await startFakeApi();
    const deadUrl = doomed.baseUrl;
    await doomed.close();
    try {
      const server = await runCliCaptured(["domains", "list"], { env: { ...box.env, HIVE_API_URL: api.baseUrl } });
      expect(server.exitCode).toBe(1);
      expect(server.stderr).toContain("服务端错误");
      const network = await runCliCaptured(["domains", "list"], { env: { ...box.env, HIVE_API_URL: deadUrl } });
      expect(network.exitCode).toBe(1);
      expect(network.stderr).toContain("无法连接 hive API");
    } finally {
      await api.close();
    }
  });
});
