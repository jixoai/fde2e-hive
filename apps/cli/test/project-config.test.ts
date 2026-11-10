/**
 * 项目配置优先级与懒校验（spec「全局与项目配置」）：
 * 命令行 flag ＞ 环境变量 ＞ 项目配置 ＞ 全局配置 ＞ 内置默认（apiBaseUrl 键）。
 *
 * 注意：项目配置由 CLI（本进程内）动态 import 加载，fixture 里的 `process.env.xxx`
 * 读的是**真实进程环境**——测试经 process.env 注入目标端点并在 finally 还原。
 */
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { afterEach, describe, expect, test } from "vitest";
import { clearProjectConfigCache } from "../src/lib/project-config.ts";
import { createSandbox, runCliCaptured, startFakeApi, type Sandbox } from "./helpers.ts";

const FIXTURES = path.join(path.dirname(fileURLToPath(import.meta.url)), "fixtures");
const LIST_PAYLOAD = { total: 0, page: 1, pageSize: 20, items: [] };
const PROJECT_BASE_ENV = "HIVE_TEST_PROJECT_BASE_URL";

const sandboxes: Sandbox[] = [];
function sandbox(extraEnv: Record<string, string | undefined> = {}): Sandbox {
  const box = createSandbox(extraEnv);
  sandboxes.push(box);
  return box;
}
afterEach(() => {
  clearProjectConfigCache();
  delete process.env[PROJECT_BASE_ENV];
  for (const box of sandboxes.splice(0)) box.cleanup();
});

function listHandler(hit: { path: string }, reply: { json: (status: number, payload: unknown) => void }): boolean {
  if (hit.path === "/api/tunnels") {
    reply.json(200, LIST_PAYLOAD);
    return true;
  }
  return false;
}

describe("项目配置（hive.config.ts）", () => {
  test("项目 api.baseUrl 生效（无 env 覆盖时请求发往项目配置端点）", async () => {
    const box = sandbox();
    const api = await startFakeApi(listHandler);
    process.env[PROJECT_BASE_ENV] = api.baseUrl;
    try {
      const result = await runCliCaptured(["tunnels", "list"], {
        env: { ...box.env, HIVE_API_TOKEN: "hive_T" },
        cwd: path.join(FIXTURES, "project"),
      });
      expect(result.exitCode, result.stderr).toBe(0);
      expect(api.hits.some((hit) => hit.path === "/api/tunnels")).toBe(true);
    } finally {
      await api.close();
    }
  });

  test("优先级：env（HIVE_API_BASE_URL）＞ 项目配置 ＞ 全局配置", async () => {
    const box = sandbox();
    const envApi = await startFakeApi(listHandler);
    const projectApi = await startFakeApi(listHandler);
    process.env[PROJECT_BASE_ENV] = projectApi.baseUrl;
    const cwd = path.join(FIXTURES, "project");
    try {
      const withEnv = await runCliCaptured(["tunnels", "list"], {
        env: { ...box.env, HIVE_API_BASE_URL: envApi.baseUrl, HIVE_API_TOKEN: "hive_T" },
        cwd,
      });
      expect(withEnv.exitCode, withEnv.stderr).toBe(0);
      expect(envApi.hits.length).toBe(1);
      expect(projectApi.hits.length).toBe(0);

      const globalDir = mkdtempSync(path.join(tmpdir(), "hive-cli-global-"));
      try {
        const globalConfigDir = path.join(globalDir, "hive");
        mkdirSync(globalConfigDir, { recursive: true });
        writeFileSync(
          path.join(globalConfigDir, "config.json"),
          JSON.stringify({ schemaVersion: 1, apiBaseUrl: "http://127.0.0.1:9" }),
          "utf8",
        );
        const box2 = sandbox({ XDG_CONFIG_HOME: globalDir });
        clearProjectConfigCache();
        const projectWins = await runCliCaptured(["tunnels", "list"], {
          env: { ...box2.env, HIVE_API_TOKEN: "hive_T" },
          cwd,
        });
        expect(projectWins.exitCode, projectWins.stderr).toBe(0);
        expect(projectApi.hits.length).toBe(1);
        expect(envApi.hits.length).toBe(1); // 未新增
      } finally {
        rmSync(globalDir, { recursive: true, force: true });
      }
    } finally {
      await envApi.close();
      await projectApi.close();
    }
  });

  test("自 cwd 向上查找最近的 hive.config.ts（嵌套目录也可命中）", async () => {
    const box = sandbox();
    const api = await startFakeApi(listHandler);
    process.env[PROJECT_BASE_ENV] = api.baseUrl;
    const nested = path.join(FIXTURES, "project", "nested", "deep");
    try {
      mkdirSync(nested, { recursive: true });
      clearProjectConfigCache();
      const result = await runCliCaptured(["tunnels", "list"], {
        env: { ...box.env, HIVE_API_TOKEN: "hive_T" },
        cwd: nested,
      });
      expect(result.exitCode, result.stderr).toBe(0);
      expect(api.hits.length).toBe(1);
    } finally {
      rmSync(path.join(FIXTURES, "project", "nested"), { recursive: true, force: true });
      await api.close();
    }
  });

  test("懒校验：products 节非法不影响 API 命令", async () => {
    const box = sandbox();
    const api = await startFakeApi(listHandler);
    process.env[PROJECT_BASE_ENV] = api.baseUrl;
    try {
      const result = await runCliCaptured(["tunnels", "list"], {
        env: { ...box.env, HIVE_API_TOKEN: "hive_T" },
        cwd: path.join(FIXTURES, "project-lazy"),
      });
      expect(result.exitCode, result.stderr).toBe(0);
      expect(api.hits.length).toBe(1);
    } finally {
      await api.close();
    }
  });

  test("api 节非法：使用到该节的命令报错（含文件路径与字段）", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["tunnels", "list"], {
      env: { ...box.env, HIVE_API_TOKEN: "hive_T" },
      cwd: path.join(FIXTURES, "project-bad"),
    });
    expect(result.exitCode).toBe(1);
    expect(result.stderr).toContain("api.baseUrl");
    expect(result.stderr).toContain("hive.config.ts");
  });
});
