import { describe, expect, it } from "vitest";

import { audienceMismatch, isMismatchedSession, requiredAudience, type SessionAudience } from "@/lib/session-audience";

describe("session-audience", () => {
  it("入口要求的受众", () => {
    expect(requiredAudience("hive")).toBe("hive");
    expect(requiredAudience("accounts")).toBe("accounts");
  });

  it.each<[entry: "hive" | "accounts", actual: SessionAudience | null | undefined, want: boolean]>([
    ["hive", "accounts", true],
    ["hive", "hive", false],
    ["accounts", "hive", true],
    ["accounts", "accounts", false],
    ["hive", null, false],
    ["hive", undefined, false],
    ["accounts", null, false],
    ["accounts", undefined, false],
  ])("audienceMismatch(%s, %s) = %s", (entry, actual, want) => {
    expect(audienceMismatch(entry, { sessionAudience: actual })).toBe(want);
  });

  it("me 缺失时为 false", () => {
    expect(audienceMismatch("hive", null)).toBe(false);
    expect(audienceMismatch("hive", undefined)).toBe(false);
    expect(isMismatchedSession(null, "hive")).toBe(false);
    expect(isMismatchedSession(undefined, "accounts")).toBe(false);
  });

  it("isMismatchedSession 透传受众判定", () => {
    const fake = (audience: SessionAudience | null | undefined) =>
      ({ sessionAudience: audience }) as Parameters<typeof isMismatchedSession>[0];
    expect(isMismatchedSession(fake("accounts"), "hive")).toBe(true);
    expect(isMismatchedSession(fake("hive"), "hive")).toBe(false);
    expect(isMismatchedSession(fake(null), "hive")).toBe(false);
  });
});
