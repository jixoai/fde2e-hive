// FDE2E Hive web —— 审计事件展示单测（IP 人话 / 时间显示 / 操作者派生）
//
// 只依赖稳定导出（auditIpLabel / formatAuditTime / formatAuditRelative / auditActorLabel）：
// 类型中文名与徽章 tone 属展示层的可调项，不在此锁定。
import { describe, expect, it, vi, afterEach } from "vitest";

import type { AuditEvent } from "@/lib/api";
import {
  auditActorLabel,
  auditIpLabel,
  formatAuditRelative,
  formatAuditTime,
} from "@/lib/audit-format";

function event(patch: Partial<AuditEvent> = {}): AuditEvent {
  return {
    id: "1",
    type: "login.ok",
    actor: { id: "u1", username: "alice" },
    ip: null,
    meta: {},
    createdAt: "2026-11-09T08:00:00.000Z",
    ...patch,
  };
}

describe("auditIpLabel（一级视图只给「本机 / 外部网络」，原始地址留在技术信息）", () => {
  it("无值返回 null（一级视图不铺占位）", () => {
    expect(auditIpLabel(null)).toBeNull();
    expect(auditIpLabel("")).toBeNull();
    expect(auditIpLabel("   ")).toBeNull();
  });

  it.each([
    "127.0.0.1",
    "127.0.0.1/32",
    "127.8.9.10",
    "::1",
    "::1/128",
    "localhost",
    // IPv4-mapped IPv6：按映射后的 IPv4 判定，仍属本机
    "::ffff:127.0.0.1",
    "::FFFF:127.0.0.1/128",
  ])("回环地址 %s → 「本机」", (ip) => {
    expect(auditIpLabel(ip)).toBe("本机");
  });

  it.each([
    "203.0.113.9",
    "203.0.113.9/24",
    "203.0.113.9/32",
    "2001:db8::1",
    // IPv4-mapped IPv6 的非回环地址仍是外部网络（不泄漏原始地址）
    "::ffff:203.0.113.9",
  ])("非回环地址 %s → 「外部网络」（不铺原始 IP）", (ip) => {
    expect(auditIpLabel(ip)).toBe("外部网络");
  });
});

describe("auditActorLabel", () => {
  it("系统事件（actor=null）→ 「系统」", () => {
    expect(auditActorLabel(event({ actor: null }))).toBe("系统");
  });

  it("有用户名 → 用户名（去首尾空格）", () => {
    expect(auditActorLabel(event({ actor: { id: "u1", username: "alice" } }))).toBe("alice");
    expect(auditActorLabel(event({ actor: { id: "u1", username: "  alice  " } }))).toBe("alice");
  });

  it("用户名缺失 / 空白 → 「未命名账号」（不把 subject id 铺到一级视图）", () => {
    expect(auditActorLabel(event({ actor: { id: "u1", username: null } }))).toBe("未命名账号");
    expect(auditActorLabel(event({ actor: { id: "u1", username: "   " } }))).toBe("未命名账号");
  });
});

describe("formatAuditTime（本地时区，秒级）", () => {
  it("有效时间输出 yyyy-MM-dd HH:mm:ss", () => {
    // 用本地时间构造，避免测试依赖运行机器时区。
    const local = new Date(2026, 0, 2, 3, 4, 5);
    expect(formatAuditTime(local.toISOString())).toBe("2026-01-02 03:04:05");
  });

  it("非法时间返回破折号", () => {
    expect(formatAuditTime("not-a-date")).toBe("—");
  });
});

describe("formatAuditRelative（相对时间）", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("按当前时间给出中文相对描述", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-11-11T12:00:00.000Z"));
    expect(formatAuditRelative("2026-11-11T09:00:00.000Z")).toContain("小时前");
    expect(formatAuditRelative("2026-11-08T12:00:00.000Z")).toContain("天前");
  });

  it("注入基准时间后按基准计算（页面 60s 刷新的可测形态）", () => {
    const base = new Date("2026-11-11T12:00:00.000Z").getTime();
    expect(formatAuditRelative("2026-11-11T09:00:00.000Z", base)).toContain("3 小时前");
    expect(formatAuditRelative("2026-11-11T09:00:00.000Z", base + 60 * 60 * 1000)).toContain(
      "4 小时前",
    );
  });

  it("非法时间返回破折号", () => {
    expect(formatAuditRelative("bad-input")).toBe("—");
  });
});
