/**
 * 完整性门（scripts/check-spec-coverage.mjs）正/负例测试：
 * 正例＝真实目录 ↔ 真实 createApp() 路由一致；
 * 负例＝注入假操作（目录多出）或假路由（路由多出）即红并点名差异。
 * 运行：node --test scripts/tests/
 */
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { test } from "node:test";
import { OPERATIONS, type OperationSpecInput } from "../../apps/api/src/spec/operations.ts";
import {
  collectRouteKeys,
  diffRouteSets,
  loadAppRoutes,
  REPO_ROOT,
  runCoverageCheck,
} from "../check-spec-coverage.mjs";

/** 子进程跑 CLI 时必须剥离 node:test 的 NODE_TEST_CONTEXT（否则子进程进入 test-child
 *  模式，纯净导入被拖慢数倍——实测 2s → 8s） */
function runNode(args: string[]) {
  const env = { ...process.env };
  delete env.NODE_TEST_CONTEXT;
  return spawnSync(process.execPath, args, { cwd: REPO_ROOT, encoding: "utf8", env });
}

test("正例：真实目录 ↔ 真实路由全绿，两侧计数一致", async () => {
  const result = await runCoverageCheck();
  assert.equal(result.ok, true);
  assert.ok(result.catalogueCount >= 37, `目录 ${result.catalogueCount} 应 ≥ 37（现状路由登记）`);
  assert.equal(result.routeCount, result.catalogueCount, "路由数与目录操作数必须一致");
  assert.deepEqual(result.missingFromCatalogue, []);
  assert.deepEqual(result.missingFromRoutes, []);
});

test("负例：目录多出一个假操作 → 红并点名 operationId", async () => {
  const appRoutes = await loadAppRoutes();
  const fakeOperation: OperationSpecInput = {
    operationId: "fakeGhost",
    method: "GET",
    path: "/api/ghost",
    summary: "故意注入的假操作（负例）",
    name: "ghost",
    tags: ["ghost"],
    audience: "user",
    response: { description: "不存在" },
  };
  const result = diffRouteSets([...OPERATIONS, fakeOperation], appRoutes);
  assert.equal(result.ok, false);
  assert.deepEqual(result.missingFromRoutes, [{ key: "GET /api/ghost", operationId: "fakeGhost" }]);
  assert.deepEqual(result.missingFromCatalogue, []);
});

test("负例：出现一条未登记目录的真实路由 → 红", async () => {
  const appRoutes = await loadAppRoutes();
  const result = diffRouteSets(OPERATIONS, [
    ...appRoutes,
    { method: "GET", path: "/api/ghost-route" },
  ]);
  assert.equal(result.ok, false);
  assert.deepEqual(result.missingFromCatalogue, [{ key: "GET /api/ghost-route" }]);
  assert.deepEqual(result.missingFromRoutes, []);
});

test("方法大小写无关；ALL(中间件)与重复注册不入集合", () => {
  const keys = collectRouteKeys([
    { method: "ALL", path: "/api/*" },
    { method: "GET", path: "/api/x" },
    { method: "GET", path: "/api/x" },
    { method: "post", path: "/api/x" },
  ]);
  assert.deepEqual([...keys].sort(), ["GET /api/x", "POST /api/x"]);
  const result = diffRouteSets(
    [{ method: "get", path: "/api/x" }],
    [{ method: "GET", path: "/api/x" }],
  );
  assert.equal(result.ok, true);
});

test("CLI 正例：node scripts/check-spec-coverage.mjs 退出 0", () => {
  const run = runNode(["scripts/check-spec-coverage.mjs"]);
  assert.equal(run.status, 0);
  assert.match(run.stdout, /完整性门通过/);
});
