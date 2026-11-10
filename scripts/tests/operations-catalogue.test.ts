/**
 * 操作目录（apps/api/src/spec/operations.ts）构造期自校验测试。
 * 运行：node --test scripts/tests/
 */
import assert from "node:assert/strict";
import { test } from "node:test";
import {
  defineOperations,
  OPERATIONS,
  type OperationSpecInput,
} from "../../apps/api/src/spec/operations.ts";

function validOp(overrides: Partial<OperationSpecInput> = {}): OperationSpecInput {
  return {
    operationId: "demoGet",
    method: "GET",
    path: "/api/demo",
    summary: "演示操作",
    name: "get",
    tags: ["demo"],
    audience: "user",
    response: { description: "演示响应", fields: [{ name: "ok", type: "boolean", required: true }] },
    ...overrides,
  };
}

test("OPERATIONS 已通过构造期自校验且具备基本形状", () => {
  assert.ok(OPERATIONS.length >= 37, `目录操作数 ${OPERATIONS.length} 应 ≥ 37（现状路由登记）`);
  assert.equal(
    new Set(OPERATIONS.map((op) => op.operationId)).size,
    OPERATIONS.length,
    "operationId 必须唯一",
  );
  for (const op of OPERATIONS) {
    assert.match(op.path, /^\//, `${op.operationId} path 须以 / 开头`);
    assert.ok(op.tags.length >= 1, `${op.operationId} 须至少一个 tags`);
    assert.ok(Array.isArray(op.scopes), `${op.operationId} scopes 须为数组（资源:动作；白名单见 auth/tokenScopes.ts）`);
    if (op.audience !== "internal") {
      assert.ok(op.errors.length >= 1, `${op.operationId}（${op.audience}）须登记错误码`);
    }
    for (const field of op.pathParams) {
      assert.ok(op.path.includes(`:${field.name}`), `${op.operationId} pathParams 与 path 不一致`);
    }
  }
});

test("破坏性操作标记（CLI --force/-f 注入依据）精确登记", () => {
  const destructive = OPERATIONS.filter((op) => op.destructive)
    .map((op) => op.operationId)
    .sort();
  assert.deepEqual(destructive, [
    "adminAccountsBan",
    "adminAccountsCapabilitiesRevoke",
    "adminAccountsResetInitialPassword",
    "adminInvitesRevoke",
    "domainsRelease",
    "tokensRevoke",
    "tunnelsRevoke",
  ]);
});

test("重复 operationId → 构造即抛", () => {
  assert.throws(
    () => defineOperations([validOp(), validOp({ path: "/api/demo2" })]),
    /重复 operationId/,
  );
});

test("method+path 冲突 → 构造即抛", () => {
  assert.throws(
    () => defineOperations([validOp(), validOp({ operationId: "demoGet2" })]),
    /路径冲突/,
  );
});

test("命令路径（tags+name）冲突 → 构造即抛", () => {
  assert.throws(
    () => defineOperations([validOp(), validOp({ operationId: "demoGet2", path: "/api/demo2" })]),
    /命令路径冲突/,
  );
});

test("非法 audience / 坏形状 → 构造即抛", () => {
  assert.throws(
    () => defineOperations([validOp({ audience: "guest" as never })]),
    /形状非法/,
  );
  assert.throws(
    () =>
      defineOperations([
        validOp({ errors: [{ status: 400, code: "E_NOT_A_REAL_CODE" as never }] }),
      ]),
    /形状非法/,
  );
  assert.throws(
    () => defineOperations([validOp({ method: "TRACE" as never })]),
    /形状非法/,
  );
});

test("path 与 pathParams 不一致 → 构造即抛", () => {
  assert.throws(
    () => defineOperations([validOp({ path: "/api/demo/:id" })]),
    /未登记 pathParams/,
  );
  assert.throws(
    () =>
      defineOperations([
        validOp({
          pathParams: [{ name: "id", type: "string", required: true }],
        }),
      ]),
    /未出现在 path/,
  );
});

test("字段名重复 / GET 带 body / 错误码重复 → 构造即抛", () => {
  assert.throws(
    () =>
      defineOperations([
        validOp({
          method: "POST",
          body: [
            { name: "username", type: "string" },
            { name: "username", type: "string" },
          ],
        }),
      ]),
    /字段名重复/,
  );
  assert.throws(
    () => defineOperations([validOp({ body: [{ name: "x", type: "string" }] })]),
    /不应有 body/,
  );
  assert.throws(
    () =>
      defineOperations([
        validOp({
          errors: [
            { status: 400, code: "E_VALIDATION" },
            { status: 400, code: "E_VALIDATION" },
          ],
        }),
      ]),
    /错误码重复/,
  );
});

test("合法最小操作：默认值注入（scopes/body/errors）", () => {
  const ops = defineOperations([validOp()]);
  assert.equal(ops.length, 1);
  const op = ops[0];
  assert.ok(op);
  assert.deepEqual(op.scopes, []);
  assert.equal(op.body, null);
  assert.deepEqual(op.errors, []);
  assert.equal(op.destructive, false);
  assert.equal(op.response.status, 200);
});
