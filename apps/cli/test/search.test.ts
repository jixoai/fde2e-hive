/**
 * cli search（spec「命令搜索与 schema 直出」）：命中/排序/隐藏排除/top5/空查询。
 * 输出契约：stdout 只有 JSON 数组（每项恰 {command, summary}）。
 */
import { afterEach, describe, expect, test } from "vitest";
import { scoreCommand, searchCommands, SEARCH_LIMIT } from "../src/commands/search.ts";
import { catalogueCommands } from "../src/lib/catalog.ts";
import { createSandbox, runCliCaptured, type Sandbox } from "./helpers.ts";

const sandboxes: Sandbox[] = [];
function sandbox(): Sandbox {
  const box = createSandbox();
  sandboxes.push(box);
  return box;
}
afterEach(() => {
  for (const box of sandboxes.splice(0)) box.cleanup();
});

describe("cli search", () => {
  test("中文自然语言查询命中 tunnels create（top5 内，排在通道族前列）", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["cli", "search", "开一条穿透通道"], { env: box.env });
    expect(result.exitCode).toBe(0);
    expect(result.stderr).toBe("");
    const hits = JSON.parse(result.stdout) as Array<{ command: string; summary: string }>;
    expect(hits.length).toBeGreaterThan(0);
    expect(hits.length).toBeLessThanOrEqual(SEARCH_LIMIT);
    expect(hits[0]?.command).toBe("hive tunnels create");
    expect(Object.keys(hits[0] ?? {}).sort()).toEqual(["command", "summary"]);
  });

  test("英文命令词查询：tunnels create 排第一", () => {
    const box = sandbox();
    const hits = searchCommands("tunnel create", box.env);
    expect(hits[0]?.command).toBe("hive tunnels create");
  });

  test("隐藏命令与隐藏别名不出现在结果中", () => {
    const box = sandbox();
    const hits = searchCommands("introspect", box.env);
    expect(hits.some((hit) => hit.command.includes("introspect"))).toBe(false);
    const all = searchCommands("hive login introspect auth", box.env);
    expect(all.every((hit) => !hit.command.includes("introspect"))).toBe(true);
    // 顶层隐藏别名 hive login 不出现（auth login 本体可见）
    expect(all.every((hit) => hit.command !== "hive login")).toBe(true);
  });

  test("空查询与无结果：空数组 + exit 0（JSON 结构仍输出）", async () => {
    const box = sandbox();
    const empty = await runCliCaptured(["cli", "search"], { env: box.env });
    expect(empty.exitCode).toBe(0);
    expect(empty.stdout.trim()).toBe("[]");
    const noHit = await runCliCaptured(["cli", "search", "zzzzz-qqqqq-xxxxx"], { env: box.env });
    expect(JSON.parse(noHit.stdout)).toEqual([]);
  });

  test("top5 上限", () => {
    const box = sandbox();
    const hits = searchCommands("list", box.env);
    expect(hits.length).toBeLessThanOrEqual(5);
  });

  test("评分函数：命令名权重高于摘要（命令命中优先）", () => {
    const entries = catalogueCommands();
    const target = entries.find((entry) => entry.usage === "hive tunnels create");
    const other = entries.find((entry) => entry.usage === "hive admin accounts create");
    expect(target).toBeDefined();
    expect(other).toBeDefined();
    const scoreTarget = target === undefined ? 0 : scoreCommand(target, "tunnels create");
    const scoreOther = other === undefined ? 0 : scoreCommand(other, "tunnels create");
    expect(scoreTarget).toBeGreaterThan(scoreOther);
  });
});
