// FDE2E Hive web —— 状态语义单测（known status 全表 / 未知回退 / knownStatuses 一致性）
import { describe, expect, it } from "vitest";

import { knownStatuses, toneFor, type StatusKind, type StatusTone } from "@/lib/status";

type ExpectedEntry = { value: string; tone: StatusTone; label: string };

/** 期望表＝源码映射的人话口径逐项锁定（新增状态必须同步这里）。 */
const EXPECTED: Record<StatusKind, ExpectedEntry[]> = {
  domain: [
    { value: "active", tone: "success", label: "生效中" },
    { value: "released", tone: "neutral", label: "已释放" },
  ],
  tunnel: [
    { value: "active", tone: "success", label: "生效中" },
    { value: "revoked", tone: "danger", label: "已停用" },
    { value: "expired", tone: "warning", label: "已过期" },
  ],
  token: [
    { value: "active", tone: "success", label: "生效中" },
    { value: "expired", tone: "warning", label: "已过期" },
    { value: "revoked", tone: "danger", label: "已吊销" },
  ],
  account: [
    { value: "active", tone: "success", label: "正常" },
    { value: "banned", tone: "danger", label: "已禁用" },
    { value: "pending", tone: "warning", label: "待处理" },
    { value: "must-change-password", tone: "warning", label: "待改初始密码" },
  ],
  "invite-registration": [
    { value: "active", tone: "success", label: "有效" },
    { value: "exhausted", tone: "warning", label: "已用尽" },
    { value: "expired", tone: "warning", label: "已过期" },
    { value: "revoked", tone: "danger", label: "已吊销" },
  ],
  capability: [
    { value: "granted", tone: "success", label: "已授予" },
    { value: "active", tone: "success", label: "生效中" },
    { value: "expired", tone: "warning", label: "已过期" },
    { value: "inherited", tone: "info", label: "继承" },
    { value: "revoked", tone: "danger", label: "已回收" },
  ],
  skill: [
    { value: "published", tone: "success", label: "已发布" },
    { value: "scanned", tone: "info", label: "待发布" },
    { value: "draft", tone: "neutral", label: "草稿" },
    { value: "deprecated", tone: "warning", label: "已废弃" },
    { value: "revoked", tone: "danger", label: "已吊销" },
  ],
  mailbox: [
    { value: "pending", tone: "warning", label: "开通中" },
    { value: "active", tone: "success", label: "正常" },
    { value: "suspended", tone: "danger", label: "已停用" },
    { value: "deleted", tone: "neutral", label: "已删除" },
  ],
  "email-identity": [
    { value: "active", tone: "success", label: "可用于登录" },
    { value: "disabled", tone: "neutral", label: "已停用" },
  ],
  "points-transaction": [
    { value: "transfer", tone: "info", label: "转账" },
    { value: "payment", tone: "info", label: "支付" },
    { value: "recharge", tone: "success", label: "充值" },
  ],
  order: [
    { value: "queued", tone: "info", label: "排队中" },
    { value: "pending", tone: "warning", label: "待支付" },
    { value: "credited", tone: "success", label: "已支付" },
    { value: "cancelled", tone: "neutral", label: "已取消" },
    { value: "expired", tone: "neutral", label: "已过期" },
  ],
  "cloud-instance": [
    { value: "running", tone: "success", label: "运行中" },
    { value: "stopped", tone: "neutral", label: "已停止" },
    { value: "starting", tone: "info", label: "启动中" },
    { value: "stopping", tone: "warning", label: "停止中" },
    { value: "unknown", tone: "neutral", label: "未知状态" },
  ],
};

const KINDS = Object.keys(EXPECTED) as StatusKind[];

describe("toneFor", () => {
  it.each(KINDS.flatMap((kind) => EXPECTED[kind].map((entry) => ({ kind, ...entry }))))(
    "$kind / $value → $tone「$label」",
    ({ kind, value, tone, label }) => {
      const meta = toneFor(kind, value);
      expect(meta.tone).toBe(tone);
      expect(meta.label).toBe(label);
      expect(meta.description).toBeTruthy();
    },
  );

  it("未知状态回退 neutral「未知状态」，原始值进 description", () => {
    const meta = toneFor("domain", "recycling");
    expect(meta.tone).toBe("neutral");
    expect(meta.label).toBe("未知状态");
    expect(meta.description).toContain("recycling");
  });

  it.each([
    ["null", null],
    ["undefined", undefined],
    ["空串", ""],
  ])("%s 回退 neutral「未知状态」（不带原始值）", (_name, value) => {
    const meta = toneFor("tunnel", value);
    expect(meta.tone).toBe("neutral");
    expect(meta.label).toBe("未知状态");
    expect(meta.description).not.toContain("原始状态：");
  });

  it("各 kind 的未知值互不影响（同值不同 kind 各自成表）", () => {
    // account 没有 released（domain 有）；capability 没有 banned（account 有）。
    expect(toneFor("account", "released").label).toBe("未知状态");
    expect(toneFor("capability", "banned").label).toBe("未知状态");
  });
});

describe("knownStatuses", () => {
  it.each(KINDS)("%s 与映射表完全一致（含顺序）", (kind) => {
    expect(knownStatuses(kind)).toEqual(EXPECTED[kind].map((entry) => entry.value));
  });
});
