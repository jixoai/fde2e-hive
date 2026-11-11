// FDE2E Hive web —— 时间展示单测（lib/format）
//
// 锁定口径：本地时区、空/非法回退「—」、分钟/秒精度、跨天不串日、未来/已过期三态。
// 时区断言用**本地无偏移字符串**（`2026-01-02T03:04:05` 按规范解析为本地时间）——
// 若实现误用 UTC getter/toISOString，会在非 UTC 运行机上直接失败。
import { describe, expect, it } from "vitest";

import { formatDateTime, formatDuration, formatExpiry, formatRelative } from "@/lib/format";

describe("formatDateTime（本地时区，默认分钟精度）", () => {
  it("Date 入参按本地墙上时间渲染；seconds 开关到秒", () => {
    const local = new Date(2026, 0, 2, 3, 4, 5);
    expect(formatDateTime(local)).toBe("2026-01-02 03:04");
    expect(formatDateTime(local, { seconds: true })).toBe("2026-01-02 03:04:05");
  });

  it("本地无偏移字符串按本地时间解释（时区口径）", () => {
    // 无 Z/偏移的 ISO 字符串按规范是本地时间：任何时区运行机都应原样输出。
    expect(formatDateTime("2026-01-02T03:04:05")).toBe("2026-01-02 03:04");
    expect(formatDateTime("2026-01-02T03:04:05", { seconds: true })).toBe("2026-01-02 03:04:05");
  });

  it("跨天：23:59:59 与次日 00:00:01 不串日", () => {
    expect(formatDateTime(new Date(2026, 4, 31, 23, 59, 59), { seconds: true })).toBe(
      "2026-05-31 23:59:59",
    );
    expect(formatDateTime(new Date(2026, 5, 1, 0, 0, 1), { seconds: true })).toBe(
      "2026-06-01 00:00:01",
    );
  });

  it("毫秒时间戳可解析（0 = 1970 本地时间，不是「无值」）", () => {
    const epoch = new Date(0);
    expect(formatDateTime(0)).toBe(formatDateTime(epoch));
    expect(formatDateTime(0)).not.toBe("—");
  });

  it.each([null, undefined, "", "   ", "not-a-date", Number.NaN, Number.POSITIVE_INFINITY])(
    "空值/非法值 %s → 「—」",
    (value) => {
      expect(formatDateTime(value)).toBe("—");
    },
  );
});

describe("formatRelative（与 audit-format 同源：formatDistance + zhCN）", () => {
  const now = new Date("2026-11-11T12:00:00.000Z").getTime();

  it("过去时间给「…前」", () => {
    expect(formatRelative("2026-11-11T09:00:00.000Z", now)).toContain("3 小时前");
    expect(formatRelative("2026-11-08T12:00:00.000Z", now)).toContain("天前");
  });

  it("未来时间给「…内」（不二次改写成「即将」）", () => {
    expect(formatRelative("2026-11-11T15:00:00.000Z", now)).toContain("3 小时内");
  });

  it("跨天仍按时间距离计算（不是按日历天）", () => {
    // 本地 23:30 → 次日 00:30：跨天但只差 1 小时。
    const base = new Date(2026, 10, 10, 23, 30, 0);
    const nextDay = new Date(2026, 10, 11, 0, 30, 0);
    expect(formatRelative(nextDay, base)).toContain("1 小时");
    expect(formatRelative(nextDay, base)).toContain("内");
  });

  it("now 注入与 Date 入参都支持", () => {
    expect(formatRelative("2026-11-11T09:00:00.000Z", new Date(now))).toContain("3 小时前");
  });

  it.each([null, undefined, "", "bad-input"])("空值/非法值 %s → 「—」", (value) => {
    expect(formatRelative(value, now)).toBe("—");
  });
});

describe("formatDuration（毫秒 → 最多两个最大单位）", () => {
  it.each([
    [0, "0 秒"],
    [45_000, "45 秒"],
    [90_000, "1 分钟 30 秒"],
    [3_600_000, "1 小时"],
    [5_400_000, "1 小时 30 分钟"],
    [90_000_000, "1 天 1 小时"],
    [24 * 60 * 60 * 1000, "1 天"],
  ])("%i ms → %s", (ms, expected) => {
    expect(formatDuration(ms)).toBe(expected);
  });

  it("不足一秒按秒四舍五入（59_600ms → 1 分钟）", () => {
    expect(formatDuration(59_600)).toBe("1 分钟");
    expect(formatDuration(1_400)).toBe("1 秒");
  });

  it.each([-1, Number.NaN, Number.POSITIVE_INFINITY])("负数/非法值 %s → 「—」", (ms) => {
    expect(formatDuration(ms)).toBe("—");
  });
});

describe("formatExpiry（永久 / 有效期至 / 已过期 三态）", () => {
  const now = new Date("2026-11-11T12:00:00.000Z").getTime();

  it.each([null, undefined, ""])("无值 %s → 永久有效", (value) => {
    expect(formatExpiry(value, now)).toEqual({ label: "永久有效", expired: false });
  });

  it("非法值 → 有效期未知（不直出 Invalid Date）", () => {
    expect(formatExpiry("not-a-date", now)).toEqual({ label: "有效期未知", expired: false });
  });

  it("未来时间 → 有效期至 + 本地分钟时间", () => {
    const future = new Date(2026, 11, 1, 9, 30, 0);
    expect(formatExpiry(future, now)).toEqual({
      label: "有效期至 2026-12-01 09:30",
      expired: false,
    });
  });

  it("过去时间 → 已过期（带过期时刻）", () => {
    const past = new Date(2026, 0, 2, 3, 4, 5);
    expect(formatExpiry(past, now)).toEqual({
      label: "已过期（2026-01-02 03:04）",
      expired: true,
    });
  });

  it("边界：恰好等于 now 即视为已过期", () => {
    expect(formatExpiry(now, now).expired).toBe(true);
    expect(formatExpiry(now + 1, now).expired).toBe(false);
  });

  it("跨天过期时刻不串日", () => {
    const base = new Date(2026, 10, 11, 23, 0, 0);
    const expires = new Date(2026, 10, 12, 0, 30, 0);
    expect(formatExpiry(expires, base)).toEqual({
      label: "有效期至 2026-11-12 00:30",
      expired: false,
    });
  });
});
