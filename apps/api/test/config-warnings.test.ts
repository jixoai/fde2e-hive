import { describe, expect, it } from "vitest";
import { configWarnings, isLoopbackHost } from "../src/config.ts";

/**
 * 复核 N5 回归（二轮 §5.2/§6）：配置「夹逼静默」与 `TRUST_PROXY=true` 且 HOST 非回环
 * 的组合此前无任何日志——部署方无法自查。修复＝启动时显式告警（`configWarnings` 纯函数，
 * 由 index.ts 逐条 console.warn），本文件钉住告警语义。
 */

const BASE_ENV = {
  DATABASE_URL: "postgres://hive:hive@127.0.0.1:15432/hive",
  BETTER_AUTH_SECRET: "x".repeat(48),
  SERVICE_SECRET: "s".repeat(48),
  TUNNEL_SERVICE_SECRET: "y".repeat(48),
};

describe("N5：启动配置告警（夹逼/回退 + TRUST_PROXY 部署前提）", () => {
  it("isLoopbackHost：回环家族判定", () => {
    for (const host of ["127.0.0.1", "127.8.8.8", "localhost", "::1", "[::1]", " 127.0.0.1 "]) {
      expect(isLoopbackHost(host)).toBe(true);
    }
    for (const host of ["0.0.0.0", "::", "10.0.0.5", "hive.fde2e.com"]) {
      expect(isLoopbackHost(host)).toBe(false);
    }
  });

  it("默认/显式合法值 → 无告警", () => {
    expect(configWarnings({ ...BASE_ENV })).toEqual([]);
    expect(
      configWarnings({
        ...BASE_ENV,
        DB_POOL_MAX: "20",
        REGISTRATION_CONCURRENCY: "6",
        DB_INVITE_POOL_MAX: "4",
        TRUST_PROXY: "true",
        HOST: "127.0.0.1",
      }),
    ).toEqual([]);
  });

  it("夹逼/回退必须显式告警（生效值入文案）：池下界、闸上限、核销池越界、非法整数", () => {
    // DB_POOL_MAX=3 → 夹到 5
    const poolClamped = configWarnings({ ...BASE_ENV, DB_POOL_MAX: "3" });
    expect(poolClamped.some((warning) => warning.includes("DB_POOL_MAX=3") && warning.includes("生效值 5"))).toBe(true);
    // 闸 64 在池 20 下 → 夹到 8（(20-4)/2）
    const gateClamped = configWarnings({ ...BASE_ENV, REGISTRATION_CONCURRENCY: "64" });
    expect(
      gateClamped.some((warning) => warning.includes("REGISTRATION_CONCURRENCY=64") && warning.includes("生效值 8")),
    ).toBe(true);
    // 核销池 0 → 夹到 1
    const invitePoolClamped = configWarnings({ ...BASE_ENV, DB_INVITE_POOL_MAX: "0" });
    expect(invitePoolClamped.some((warning) => warning.includes("DB_INVITE_POOL_MAX=0"))).toBe(true);
    // 不可解析 → 回退默认（20）并告警
    const invalid = configWarnings({ ...BASE_ENV, DB_POOL_MAX: "abc" });
    expect(invalid.some((warning) => warning.includes("DB_POOL_MAX=abc") && warning.includes("生效值 20"))).toBe(true);
  });

  it("SERVICE_SECRET 缺失 → 明确告警（WebRTC 凭证/域名同步 503）", () => {
    const warnings = configWarnings({
      DATABASE_URL: BASE_ENV.DATABASE_URL,
      BETTER_AUTH_SECRET: BASE_ENV.BETTER_AUTH_SECRET,
    });
    expect(warnings.some((warning) => warning.includes("SERVICE_SECRET 未设置"))).toBe(true);
  });

  it("TRUST_PROXY=true 且 HOST 非回环 → 告警；回环 → 不告警", () => {    const exposed = configWarnings({ ...BASE_ENV, TRUST_PROXY: "true", HOST: "0.0.0.0" });
    expect(exposed.some((warning) => warning.includes("TRUST_PROXY=true 且 HOST=0.0.0.0 非回环"))).toBe(true);
    const loopback = configWarnings({ ...BASE_ENV, TRUST_PROXY: "true", HOST: "127.0.0.1" });
    expect(loopback.filter((warning) => warning.includes("TRUST_PROXY"))).toEqual([]);
    const untrusted = configWarnings({ ...BASE_ENV, TRUST_PROXY: "false", HOST: "0.0.0.0" });
    expect(untrusted.filter((warning) => warning.includes("TRUST_PROXY"))).toEqual([]);
  });

  it("非法配置（缺 DATABASE_URL/secret）由 loadConfig 拒绝启动，不产生告警噪音", () => {
    expect(configWarnings({ HOST: "0.0.0.0", TRUST_PROXY: "true" })).toEqual([]);
  });
});
