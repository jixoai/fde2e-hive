// FDE2E Hive web —— 令牌 scope 适配层单测（白名单映射 / 往返不变形 / 预设白名单内）
import { describe, expect, it } from "vitest";

import {
  DEFAULT_TOKEN_SCOPES,
  TOKEN_SCOPE_GROUP_NAMES,
  TOKEN_SCOPE_ITEMS,
  TOKEN_SCOPE_PRESETS,
  TOKEN_SCOPE_SLUGS,
  TOKEN_WRITE_SCOPES,
  isTokenScopeSlug,
  selectedWriteScopes,
  toTokenScopesPayload,
} from "@/lib/token-scopes";

/** 后端白名单（server/internal/httpapi/security.go::tokenScopeOrder）——手写一份防漂移。 */
const BACKEND_WHITELIST = [
  "account:read",
  "dive:read",
  "dive:write",
  "models:read",
  "models:write",
  "tokenapi:read",
  "tokenapi:write",
  "tokenapi:reveal",
  "audit:read",
  "mail:read",
  "mail:write",
  "mail:send",
  "mail:admin",
  "sms:read",
  "sms:send",
  "sms:write",
  "domains:read",
  "domains:write",
  "pay:read",
  "pay:operate",
  "pay:secrets",
  "pay:reconcile",
  "pay:admin",
  "tunnels:read",
  "tunnels:write",
  "turn:read",
  "tokens:read",
  "tokens:write",
];

describe("令牌 scope 适配层", () => {
  it("映射完整白名单，slug 与后端一一对应", () => {
    expect(TOKEN_SCOPE_ITEMS).toHaveLength(BACKEND_WHITELIST.length);
    expect(new Set(TOKEN_SCOPE_SLUGS)).toEqual(new Set(BACKEND_WHITELIST));
    expect(TOKEN_SCOPE_SLUGS.every(isTokenScopeSlug)).toBe(true);
    expect(isTokenScopeSlug("webrtc:issue")).toBe(false);
    expect(isTokenScopeSlug("sms:read")).toBe(true);
    expect(isTokenScopeSlug("sms:send")).toBe(true);
    expect(isTokenScopeSlug("sms:write")).toBe(true);
    expect(isTokenScopeSlug("domains:read")).toBe(true);
    expect(isTokenScopeSlug("domains:write")).toBe(true);
    expect(isTokenScopeSlug("tunnels:release")).toBe(false);
  });

  it("risk 只取 read|write：写权限项与 `:write`/`:admin`/`:send` 后缀严格一致", () => {
    for (const item of TOKEN_SCOPE_ITEMS) {
      /* `mail:send` 外发邮件属于敏感写权限，但没有 `:write` 后缀；后缀集合是
         唯一的判据，避免 UI 与后端对同一 scope 给出不同风险等级。 */
      const write =
        item.slug.endsWith(":write") ||
        item.slug.endsWith(":admin") ||
        item.slug.endsWith(":send") ||
        item.slug.endsWith(":reveal") ||
        /* 交易写/危险动作（pay:operate/reconcile/secrets）没有 :write 后缀，按显式清单判定。 */
        item.slug === "pay:operate" ||
        item.slug === "pay:reconcile" ||
        item.slug === "pay:secrets";
      expect(item.risk).toBe(write ? "write" : "read");
    }
    expect(new Set(TOKEN_WRITE_SCOPES)).toEqual(
      new Set([
        "dive:write",
        "models:write",
        "tokenapi:write",
        "tokenapi:reveal",
        "mail:write",
        "mail:send",
        "mail:admin",
        "sms:send",
        "sms:write",
        "domains:write",
        "pay:operate",
        "pay:reconcile",
        "pay:secrets",
        "pay:admin",
        "tunnels:write",
        "tokens:write",
      ]),
    );
    expect(new Set(DEFAULT_TOKEN_SCOPES)).toEqual(
      new Set(
        BACKEND_WHITELIST.filter(
          (scope) =>
            !scope.endsWith(":write") &&
            !scope.endsWith(":admin") &&
            !scope.endsWith(":send") &&
            !scope.endsWith(":reveal") &&
            scope !== "pay:operate" &&
            scope !== "pay:reconcile" &&
            scope !== "pay:secrets",
        ),
      ),
    );
  });

  it("每项都有人话名与可解析的资源组", () => {
    for (const item of TOKEN_SCOPE_ITEMS) {
      expect(item.name).not.toBe(item.slug);
      expect(item.description?.length ?? 0).toBeGreaterThan(0);
      expect(TOKEN_SCOPE_GROUP_NAMES[item.group]).toBeTruthy();
    }
  });

  it("value 往返不变形：原样提交、不改顺序、不补隐含读写关系", () => {
    const selection = ["tokens:read", "tunnels:write", "account:read"];
    const payload = toTokenScopesPayload(selection);
    expect(payload).toEqual(selection);
    expect(payload).not.toBe(selection);

    /* 写权限不会自动带出同名资源的读权限。 */
    expect(toTokenScopesPayload(["tunnels:write"])).toEqual(["tunnels:write"]);
    expect(toTokenScopesPayload([])).toEqual([]);
  });

  it("预设成员全部落在白名单内，CI 只读不含写权限", () => {
    expect(TOKEN_SCOPE_PRESETS.map((preset) => preset.id)).toEqual(["ci-read", "deploy", "full"]);
    for (const preset of TOKEN_SCOPE_PRESETS) {
      for (const slug of preset.slugs) expect(isTokenScopeSlug(slug)).toBe(true);
    }
    const ciRead = TOKEN_SCOPE_PRESETS.find((preset) => preset.id === "ci-read");
    expect(
      ciRead?.slugs.every(
        (slug) =>
          !slug.endsWith(":write") &&
          !slug.endsWith(":admin") &&
          !slug.endsWith(":send") &&
          !slug.endsWith(":reveal") &&
          slug !== "pay:operate" &&
          slug !== "pay:reconcile" &&
          slug !== "pay:secrets",
      ),
    ).toBe(true);
    const full = TOKEN_SCOPE_PRESETS.find((preset) => preset.id === "full");
    expect(new Set(full?.slugs)).toEqual(new Set(BACKEND_WHITELIST));
  });

  it("selectedWriteScopes 只挑出管理类", () => {
    expect(
      selectedWriteScopes([
        "account:read",
        "mail:send",
        "mail:admin",
        "sms:send",
        "sms:write",
        "tunnels:write",
        "dive:write",
        "tokens:write",
        "tokenapi:reveal",
        "turn:read",
      ]),
    ).toEqual([
      "mail:send",
      "mail:admin",
      "sms:send",
      "sms:write",
      "tunnels:write",
      "dive:write",
      "tokens:write",
      "tokenapi:reveal",
    ]);
    expect(selectedWriteScopes(["account:read"])).toEqual([]);
  });
});
