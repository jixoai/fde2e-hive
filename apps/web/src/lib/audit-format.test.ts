// FDE2E Hive web —— 审计事件展示单测（IP 人话 / 时间显示 / 操作者派生 / 语义色调）
//
// 类型中文名属文案可调项；**语义色调**（warning/danger/neutral）是扫读契约，此处锁定。
import { describe, expect, it, vi, afterEach } from "vitest";

import type { AuditEvent } from "@/lib/api";
import {
  auditActorLabel,
  auditIpLabel,
  auditSummaryFact,
  auditTypeLabel,
  auditTypeStatusTone,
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

describe("auditSummaryFact（目标对象人话：webauthn 凭据说通行密钥，其它 name 说令牌）", () => {
  it("webauthn.credential.rename → 通行密钥 名称", () => {
    const ev = event({ type: "webauthn.credential.rename", meta: { name: "办公室 YubiKey" } });
    expect(auditSummaryFact(ev)).toBe("通行密钥 办公室 YubiKey");
  });

  it("token.create 的 name 仍说令牌", () => {
    const ev = event({ type: "token.create", meta: { name: "ci-bot" } });
    expect(auditSummaryFact(ev)).toBe("令牌 ci-bot");
  });
});

describe("auditTypeStatusTone（事实流不铺满绿：常规 neutral / 限流 warning / 破坏 danger）", () => {
  it.each(["login.rate_limited", "webrtc.credential.rate_limited"])(
    "%s → warning",
    (type) => {
      expect(auditTypeStatusTone(type)).toBe("warning");
    },
  );

  it.each([
    "login.fail",
    "authz.denied",
    "account.ban",
    "domain.release",
    "invite.revoke",
    "capability.revoke",
    "tunnel.channel.revoke",
    "token.revoke",
  ])("%s → danger", (type) => {
    expect(auditTypeStatusTone(type)).toBe("danger");
  });

  it("常规事件与未知类型 → neutral（成功事件也不染绿）", () => {
    for (const type of [
      "login.ok",
      "register.open",
      "register.invite",
      "logout",
      "password.change",
      "invite.create",
      "invite.reject",
      "domain.apply",
      "domain.reject",
      "token.create",
      "settings.update",
    ]) {
      expect(auditTypeStatusTone(type)).toBe("neutral");
    }
    expect(auditTypeStatusTone("unknown.event")).toBe("neutral");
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


describe("points.transfer.* 展示映射（零存储积分转账）", () => {
  it("三条事件有中文标签且为 neutral 语义色", () => {
    expect(auditTypeLabel("points.transfer.create")).toBe("发起积分转账");
    expect(auditTypeLabel("points.transfer.confirm")).toBe("确认积分转账并结算");
    expect(auditTypeLabel("points.transfer.cancel")).toBe("取消积分转账");
    expect(auditTypeStatusTone("points.transfer.create")).toBe("neutral");
    expect(auditTypeStatusTone("points.transfer.confirm")).toBe("neutral");
    expect(auditTypeStatusTone("points.transfer.cancel")).toBe("neutral");
  });
});
