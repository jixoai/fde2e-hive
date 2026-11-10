/**
 * 服务签名与冻结向量（契约源：packages/shared/src/service-auth.ts）。
 * 期望值由 shared 实现实算冻结（2026-11-10），CLI 侧实现须逐字节一致。
 */
import { describe, expect, test } from "vitest";
import { buildServiceSigningString, hashServiceBody, signServiceRequest } from "../src/lib/service-sign.ts";
import { isReservedFlagName, isReservedForField, kebabCase } from "../src/lib/global-options.ts";

describe("service-sign（与 shared 同构）", () => {
  test("冻结向量：body hash / 签名逐字节一致", () => {
    const body = '{"cookie":"sid=inline-test"}';
    expect(hashServiceBody(body)).toBe("974335e9f208fc0816fd381f03c878be8abcf2314e3a8ea379aa89600dc42ba1");
    const signed = signServiceRequest({
      secret: "test-service-secret",
      method: "POST",
      path: "/v1/introspect",
      body,
      timestampMs: 1700000000000,
    });
    expect(signed.signature).toBe("6aa3bb6660e5a3e73b4d8ace1c2896e58aa9022e03905784c5b158c04bc1006d");
  });

  test("signing string 格式：v1\\nMETHOD\\nPATH\\nTS\\nbodyhash", () => {
    const signing = buildServiceSigningString({
      method: "post",
      path: "/v1/introspect",
      timestampMs: 1700000000000,
      body: "",
    });
    const lines = signing.split("\n");
    expect(lines[0]).toBe("v1");
    expect(lines[1]).toBe("POST");
    expect(lines[2]).toBe("/v1/introspect");
    expect(lines[3]).toBe("1700000000000");
    expect(lines[4]).toHaveLength(64);
  });
});

describe("保留名政策（生成器与运行时共享）", () => {
  test("保留名判定：保留列/注入列/单字母/experimental-* 为保留", () => {
    for (const name of ["json", "ndjson", "pretty", "remote", "cwd", "config", "profile", "mode", "dry-run", "body", "force", "file", "x", "experimental-foo"]) {
      expect(isReservedFlagName(name)).toBe(true);
    }
    for (const name of ["service-slug", "all", "page-size", "search", "scope", "username", "id"]) {
      expect(isReservedFlagName(name)).toBe(false);
    }
  });

  test("保留原因可点名（生成期报错用）", () => {
    expect(isReservedForField("json").reason).toContain("预留跨切旗标");
    expect(isReservedForField("x").reason).toContain("单字母");
    expect(isReservedForField("dry-run").reason).toContain("注入");
    expect(isReservedForField("experimental-x").reason).toContain("experimental");
  });

  test("camelCase → kebab-case（字段名映射唯一算法）", () => {
    expect(kebabCase("serviceSlug")).toBe("service-slug");
    expect(kebabCase("parentAccountId")).toBe("parent-account-id");
    expect(kebabCase("pageSize")).toBe("page-size");
    expect(kebabCase("id")).toBe("id");
    expect(kebabCase("expiresInDays")).toBe("expires-in-days");
    expect(kebabCase("HTTPSProxy")).toBe("https-proxy");
  });
});
