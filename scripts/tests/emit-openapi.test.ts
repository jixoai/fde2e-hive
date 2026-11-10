/**
 * emit-openapi 产出测试：幂等（字节级）、committed 无漂移、扩展键契约、audience 过滤、
 * --check 模式（漂移/缺失退出 1，无漂移退出 0）。
 * 运行：node --test scripts/tests/
 */
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { test } from "node:test";
import { OPERATIONS, type Audience } from "../../apps/api/src/spec/operations.ts";
import {
  buildOpenApiDocument,
  DEFAULT_OUT_PATH,
  DEFAULT_SERVER_URL,
  readApiVersion,
  REPO_ROOT,
  serializeOpenApiDocument,
} from "../emit-openapi.ts";

type OpenApiOperation = {
  operationId: string;
  "x-hive-audience": string;
  "x-hive-name": string;
  "x-hive-scopes": string[];
  "x-hive-destructive"?: boolean;
  responses: Record<string, { "x-hive-error-codes"?: string[] }>;
};
type OpenApiDocument = {
  openapi: string;
  info: { version: string };
  servers: Array<{ url: string }>;
  paths: Record<string, Record<string, OpenApiOperation>>;
  "x-hive-audience-filter"?: string[];
  "x-hive-source": string;
};

const build = (): OpenApiDocument =>
  buildOpenApiDocument(OPERATIONS, { apiVersion: readApiVersion() }) as unknown as OpenApiDocument;

const flatten = (doc: OpenApiDocument): OpenApiOperation[] =>
  Object.values(doc.paths).flatMap((methods) => Object.values(methods));

/** 子进程跑 CLI 时必须剥离 node:test 的 NODE_TEST_CONTEXT（否则子进程进入 test-child
 *  模式，纯净导入被拖慢数倍——实测 2s → 8s） */
function runNode(args: string[]) {
  const env = { ...process.env };
  delete env.NODE_TEST_CONTEXT;
  return spawnSync(process.execPath, args, { cwd: REPO_ROOT, encoding: "utf8", env });
}

test("emit 幂等：连跑两次字节一致", () => {
  assert.equal(serializeOpenApiDocument(build()), serializeOpenApiDocument(build()));
});

test("committed 产物与目录一致（即 --check 无漂移）", () => {
  const committed = readFileSync(path.join(REPO_ROOT, DEFAULT_OUT_PATH), "utf8");
  assert.equal(committed, serializeOpenApiDocument(build()));
});

test("文档形状：OpenAPI 3.1 + servers + 全操作扩展键", () => {
  const doc = build();
  assert.equal(doc.openapi, "3.1.0");
  assert.equal(doc.servers[0]?.url, DEFAULT_SERVER_URL);
  assert.equal(doc["x-hive-source"], "apps/api/src/spec/operations.ts");
  const operations = flatten(doc);
  assert.equal(operations.length, OPERATIONS.length);
  const audiences = new Set(["public", "user", "admin", "internal"]);
  for (const op of operations) {
    assert.ok(audiences.has(op["x-hive-audience"]), `${op.operationId} 缺 x-hive-audience`);
    assert.equal(typeof op["x-hive-name"], "string");
    assert.ok(Array.isArray(op["x-hive-scopes"]));
  }
  // Hono `:id` → OpenAPI `{id}`
  assert.ok(doc.paths["/api/domains/{id}/release"]);
  assert.ok(doc.paths["/api/tunnels/{id}"]);
  // 破坏性标记（仅真时出现）
  assert.equal(doc.paths["/api/domains/{id}/release"]?.post["x-hive-destructive"], true);
  assert.equal(doc.paths["/api/tunnels/{id}"]?.delete["x-hive-destructive"], true);
  assert.equal(doc.paths["/api/domains"]?.get["x-hive-destructive"], undefined);
});

test("错误响应按状态合并并携 x-hive-error-codes", () => {
  const doc = build();
  const create = doc.paths["/api/domains"]?.post;
  assert.ok(create);
  assert.deepEqual(create.responses["409"]?.["x-hive-error-codes"], [
    "E_DOMAIN_CONFLICT",
    "E_DOMAIN_COOLDOWN",
  ]);
  const introspect = doc.paths["/v1/introspect"]?.post;
  assert.deepEqual(introspect?.responses["401"]?.["x-hive-error-codes"], [
    "E_SERVICE_AUTH",
    "E_INVALID_SESSION",
  ]);
});

test("audience 过滤：internal 不下发，并标注过滤参数", () => {
  const audiences = new Set<Audience>(["public", "user"]);
  const filtered = buildOpenApiDocument(OPERATIONS, {
    apiVersion: readApiVersion(),
    audiences,
  }) as unknown as OpenApiDocument;
  assert.deepEqual(filtered["x-hive-audience-filter"], ["public", "user"]);
  assert.equal(filtered.paths["/v1/introspect"], undefined);
  const expected = OPERATIONS.filter((op) => audiences.has(op.audience)).length;
  assert.equal(flatten(filtered).length, expected);
});

test("--check 模式：有漂移退出 1、缺文件退出 1、无漂移退出 0", () => {
  const dir = mkdtempSync(path.join(tmpdir(), "hive-spec-check-"));
  const drifted = path.join(dir, "drifted.json");
  writeFileSync(drifted, "{}\n");
  const driftedRun = runNode(["scripts/emit-openapi.ts", "--check", "--out", drifted]);
  assert.equal(driftedRun.status, 1);
  assert.match(driftedRun.stderr, /漂移门失败/);

  const missingRun = runNode([
    "scripts/emit-openapi.ts",
    "--check",
    "--out",
    path.join(dir, "missing.json"),
  ]);
  assert.equal(missingRun.status, 1);
  assert.match(missingRun.stderr, /不存在/);

  const cleanRun = runNode(["scripts/emit-openapi.ts", "--check", "--out", DEFAULT_OUT_PATH]);
  assert.equal(cleanRun.status, 0);
  assert.match(cleanRun.stdout, /无漂移/);
});
