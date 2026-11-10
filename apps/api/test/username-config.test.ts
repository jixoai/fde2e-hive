import { describe, expect, it } from "vitest";
import {
  isReservedUsername,
  normalizeUsername,
  RESERVED_USERNAMES,
  USERNAME_PATTERN,
  usernameValidator,
  validateUsernameFormat,
} from "../src/auth/username.ts";
import { PASSWORD_MAX_LENGTH, PASSWORD_MIN_LENGTH } from "../src/auth/password.ts";
import { createTestApp, testConfig } from "./helpers.ts";

describe("T2.1 username 规则（design §1.1）", () => {
  it("合法用户名：3-30 位小写字母数字", () => {
    for (const name of ["abc", "a1b2c3", "gaubee", "hive2026", "x".repeat(30)]) {
      expect(USERNAME_PATTERN.test(name)).toBe(true);
      expect(validateUsernameFormat(name)).toEqual({ ok: true, username: name });
    }
  });

  it("非法用户名：特殊符号/中文/过短/过长/空", () => {
    for (const name of ["ab", "a".repeat(31), "user_name", "user-name", "user.name", "用户名", "User", " user!", ""]) {
      const result = validateUsernameFormat(name);
      if (name === "User") continue; // 大写归一小写后合法
      expect(result.ok).toBe(false);
    }
    expect(validateUsernameFormat("ab")).toMatchObject({ ok: false, reason: "format" });
    expect(validateUsernameFormat("a".repeat(31))).toMatchObject({ ok: false, reason: "format" });
  });

  it("大小写归一：大写输入归一小写并通过校验", () => {
    expect(normalizeUsername("  UserABC  ")).toBe("userabc");
    expect(validateUsernameFormat("UserABC")).toEqual({ ok: true, username: "userabc" });
  });

  it("保留字黑名单：design §1.1 基础清单全覆盖", () => {
    const designList = [
      "auth", "site", "tunnel", "webrtc", "report", "worker", "www", "api",
      "admin", "root", "system", "hive", "support", "mail", "smtp", "ns", "dns", "cdn", "static",
    ];
    for (const reserved of designList) {
      expect(RESERVED_USERNAMES.has(reserved)).toBe(true);
      expect(isReservedUsername(reserved)).toBe(true);
      expect(validateUsernameFormat(reserved).ok).toBe(false);
      // 短保留字（ns/dns 两字符）先被形态规则拦下，其余命中保留字分支
      if (reserved.length >= 3) {
        expect(validateUsernameFormat(reserved)).toMatchObject({ ok: false, reason: "reserved" });
      }
    }
    expect(isReservedUsername("API")).toBe(true); // 大小写归一后命中保留字
    expect(isReservedUsername("gaubee")).toBe(false);
  });

  it("引擎 usernameValidator 与本地校验一致", async () => {
    await expect(usernameValidator("gaubee")).resolves.toBe(true);
    await expect(usernameValidator("admin")).resolves.toBe(false);
    await expect(usernameValidator("Bad_Name")).resolves.toBe(false);
  });

  it("密码基线：10-128（design §8-5）", () => {
    expect(PASSWORD_MIN_LENGTH).toBe(10);
    expect(PASSWORD_MAX_LENGTH).toBe(128);
  });
});

describe("T2.2/§3.5 引擎装配断言", () => {
  it("会话：绝对 30 天 + 滑动 7 天 + 禁 cookieCache", async () => {
    const t = await createTestApp();
    try {
      const options = t.deps.auth.options;
      expect(options.session?.expiresIn).toBe(30 * 24 * 60 * 60);
      expect(options.session?.updateAge).toBe(7 * 24 * 60 * 60);
      expect(options.session?.cookieCache?.enabled).not.toBe(true);
      expect(options.emailAndPassword?.minPasswordLength).toBe(10);
      expect(options.emailAndPassword?.maxPasswordLength).toBe(128);
      expect(options.advanced?.cookiePrefix).toBe("hive");
      const pluginIds = (options.plugins ?? []).map((plugin) => plugin.id);
      expect(pluginIds).toContain("username");
      expect(pluginIds).toContain("admin");
    } finally {
      await t.close();
    }
  });

  it("配置：默认限流档与设计一致（登录 10/15min/IP + 5/15min/用户名；注册 5/h/IP；我的 WebRTC 20/min/用户）", () => {
    const config = testConfig();
    expect(config.rateLimits.loginPerIp).toEqual({ limit: 10, windowMs: 15 * 60_000 });
    expect(config.rateLimits.loginPerUsername).toEqual({ limit: 5, windowMs: 15 * 60_000 });
    expect(config.rateLimits.registerPerIp).toEqual({ limit: 5, windowMs: 60 * 60_000 });
    // change fix-webrtc-ice-hardening：按会话用户独立桶
    expect(config.rateLimits.webrtcIcePerUser).toEqual({ limit: 20, windowMs: 60_000 });
  });
});
